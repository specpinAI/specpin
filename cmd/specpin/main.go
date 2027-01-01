// Command specpin keeps agreed docs and the code that implements them in step.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"specpin.dev/specpin/internal/agent"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
)

// version is a var, not a const: -ldflags "-X main.version=..." (see R2 in
// docs/plan/v0.1.md) can only patch a package-level variable's initial
// value at link time, never a constant.
var version = "0.1.0-dev"

const usage = `SpecPin keeps what your team agreed and what your code does in step.

Usage:
  specpin init [--agent claude|codex]     set up .specpin/ in this repo (never committed)
  specpin import <file> [--doc name]      bring in a doc (Markdown, or a Notion export)
  specpin tag <doc> [--print-prompt]      have your agent number its requirements
  specpin tag <doc> --from <reply.json>   use a reply you got from an agent yourself
  specpin show <doc> [--v N]              list a version's requirements
  specpin approve <doc> [--commit sha|--pick-commit]  make the tagged version the baseline
  specpin history <doc>                   one line per version, with change counts
  specpin diff <doc> [vA] [vB]             change list between two versions (default: the last two)
  specpin docs                            list every doc and its versions
  specpin doc set-parent <doc> <parent|none>  set a doc's parent, for the future doc map
  specpin link <doc> [--path dir] [--only changed] [--allow-secrets] [--commit sha|--pick-commit]  map requirements to code
  specpin link <doc> --print-prompt       print the link prompt instead of running the agent
  specpin link <doc> --from <reply.json>  use a reply you got from an agent yourself
  specpin link --from-pr <number> | --from-scan  add the links that CI suggests
  specpin links <doc> [--k N]              show a link set's requirements, how, and symbols
  specpin approve <doc> --links           approve the latest proposed link set
  specpin export <doc> [--format md|json] [--out file]  a readable implementation spec
  specpin verify [--doc name] [--json] [--quiet] [--explain] [--parallel N]  check linked code against what was agreed
  specpin ack <doc> <ID> [--note msg] [--dirty]  say a requirement's drift is fine as-is
  specpin relink <doc> <ID> [--allow-secrets] [--commit sha|--pick-commit]  relink one requirement, carrying the rest over
  specpin fix <doc> <ID> [--note msg]     flag a requirement's drift as something to fix in the code
  specpin hook install [--block] [--force]  run verify before every push (warns by default)
  specpin hook uninstall                  remove the pre-push hook SpecPin installed
  specpin ui [--port N] [--no-open]       open the local dashboard
  specpin login [--no-browser] [--name name]  log in to the SpecPin server, by approving it in the browser
  specpin logout                          end that login
  specpin whoami                          show who is logged in
  specpin connect [--remote name] [--force] [--json]  tie this repo to its SpecPin project, and write specpin.yaml
  specpin pull [--dry-run] [--json]       get the project's approved rules for this repo
  specpin release check --target <branch|commit> [--yes] [--json] [--remote name]  check what differs from it, like a pull request does
  specpin ci [--full-scan]                the PR check in GitHub Actions; see docs/ci.md
  specpin recheck <ID> [--yes|--unlink]   after a rule changed: confirm its links still match, or remove them
  specpin version
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		var u usageError
		if errors.As(err, &u) {
			fmt.Fprintln(os.Stderr, err)
			fmt.Fprint(os.Stderr, "\n"+usage)
			os.Exit(2)
		}
		if errors.Is(err, errNeedsAttention) {
			os.Exit(3)
		}
		var x *exitError
		if errors.As(err, &x) {
			fmt.Fprintln(os.Stderr, x.msg)
			os.Exit(x.code)
		}
		fmt.Fprintln(os.Stderr, "specpin:", err)
		os.Exit(1)
	}
}

type usageError string

func (u usageError) Error() string { return string(u) }

// errNeedsAttention signals that `verify` found something worth exit
// code 3, not a real error -- its human-readable report has already
// been printed to out, so main must not also print "specpin: <err>".
var errNeedsAttention = errors.New("drift found")

// now is a variable so tests can fix the clock.
var now = time.Now

func run(args []string, out, errOut io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "init":
		return cmdInit(rest, out)
	case "import":
		return cmdImport(rest, out)
	case "tag":
		return cmdTag(rest, out, errOut)
	case "show":
		return cmdShow(rest, out)
	case "approve":
		return cmdApprove(rest, out)
	case "history":
		return cmdHistory(rest, out)
	case "diff":
		return cmdDiff(rest, out)
	case "docs":
		return cmdDocs(out)
	case "doc":
		return cmdDoc(rest, out)
	case "link":
		return cmdLink(rest, out, errOut)
	case "links":
		return cmdLinks(rest, out)
	case "export":
		return cmdExport(rest, out)
	case "verify":
		return cmdVerify(rest, out, errOut)
	case "ack":
		return cmdAck(rest, out)
	case "relink":
		return cmdRelink(rest, out, errOut)
	case "fix":
		return cmdFix(rest, out)
	case "hook":
		return cmdHook(rest, out)
	case "ui":
		return cmdUI(rest, out)
	case "login":
		return cmdLogin(rest, out)
	case "logout":
		return cmdLogout(rest, out)
	case "whoami":
		return cmdWhoami(rest, out)
	case "connect":
		return cmdConnect(rest, out, errOut)
	case "pull":
		return cmdPull(rest, out, errOut)
	case "release":
		return cmdRelease(rest, os.Stdin, out, errOut)
	case "ci":
		return cmdCI(rest, out)
	case "recheck":
		return cmdRecheck(rest, os.Stdin, out)
	case "version", "--version":
		fmt.Fprintln(out, "specpin", version)
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	return usageError(fmt.Sprintf("unknown command %q", cmd))
}

// parse lets flags appear before or after positional arguments, which the
// standard flag package does not: `specpin import doc.md --doc x` should work.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, usageError(err.Error())
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func cmdInit(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	name := fs.String("agent", "claude", "claude or codex")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	command, ok := agent.Presets[*name]
	if !ok {
		return usageError(fmt.Sprintf("--agent must be claude or codex, not %q (other agents: edit .specpin/config.json)", *name))
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := gitx.Root(cwd)
	if err != nil {
		return errors.New("run this inside a git repository: SpecPin ties every doc version to a commit")
	}
	st, created, err := store.Init(root, store.AgentConfig{Name: *name, Command: command})
	if err != nil {
		return err
	}
	excluded, err := gitx.EnsureSpecpinExcluded(root)
	if err != nil {
		return err
	}
	if !created {
		fmt.Fprintf(out, "SpecPin is already set up in %s\n", st.Dir)
		return nil
	}
	fmt.Fprintf(out, "Set up %s\n", st.Dir)
	if excluded {
		if st.Connected() {
			fmt.Fprintln(out, "Added it to .git/info/exclude, so only the links in "+linkfile.Dir+" are committed.")
		} else {
			fmt.Fprintln(out, "Added it to .git/info/exclude, so it is never committed. No tracked file was changed.")
		}
	}
	fmt.Fprintf(out, "Agent: %s (%s)\n\n", *name, strings.Join(command, " "))
	if st.Connected() {
		if _, err := remote.Load(root); err != nil {
			fmt.Fprintln(out, "Next: specpin pull")
		} else {
			fmt.Fprintln(out, "Next: specpin link")
		}
		return nil
	}
	fmt.Fprintln(out, "Next: specpin import <file>")
	if remotes, err := gitx.Remotes(root); err == nil && len(remotes) > 0 {
		fmt.Fprintln(out, "To get your team's approved rules, run specpin connect.")
	}
	return nil
}

// open finds the store. In a connected repo it also makes sure there are
// pulled rules to work from. It never asks the server.
func open() (*store.Store, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(cwd)
	if err != nil {
		return nil, err
	}
	if st.Connected() {
		c, err := remote.Current(st)
		if err != nil {
			return nil, err
		}
		moved, err := remote.MoveOld(st, c)
		if err != nil {
			return nil, err
		}
		if moved.Changed {
			fmt.Fprintln(os.Stderr, "Moved this repo's links into "+linkfile.Dir+", where they are committed with the code.")
			printNotes(os.Stderr, moved.Notes)
		}
	}
	return st, nil
}

// printNotes prints what linkfile.Save has to say, a line each.
func printNotes(out io.Writer, notes []string) {
	for _, n := range notes {
		fmt.Fprintln(out, n)
	}
}

// errOnDashboard is a usage error's exit code without the usage text: the
// command was typed right, it just isn't how this repo gets its rules.
var errOnDashboard = &exitError{code: 2, msg: store.ErrApprovedOnDashboard.Error()}

// withPulledDoc fills in the doc's name in a connected repo, where there is
// only one: `specpin ack FR-3` is enough there. want is how many arguments
// the command takes with a doc's name.
func withPulledDoc(pos []string, want int) []string {
	if len(pos) != want-1 {
		return pos
	}
	cwd, err := os.Getwd()
	if err != nil {
		return pos
	}
	st, err := store.Open(cwd)
	if errors.Is(err, store.ErrNoRules) || (err == nil && st.Connected()) {
		return append([]string{store.PulledDoc}, pos...)
	}
	return pos
}

func cmdImport(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	slug := fs.String("doc", "", "doc name (default: from the file name, or matched by title)")
	title := fs.String("title", "", "doc title (default: first heading)")
	kind := fs.String("kind", "functional", "what the doc is: roadmap, functional, design, limits, other")
	isNew := fs.Bool("new", false, "create a new doc even if the title matches an existing one")
	parent := fs.String("parent", "", "set this doc's parent, for the future doc map (new docs only)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("import takes one file")
	}
	st, err := open()
	if err != nil {
		return err
	}
	if st.Connected() {
		return errOnDashboard
	}
	data, err := os.ReadFile(pos[0])
	if err != nil {
		return err
	}
	if *title == "" {
		*title = firstHeading(string(data), store.Slugify(filepath.Base(pos[0])))
	}
	if *slug == "" {
		*slug = store.Slugify(filepath.Base(pos[0]))
		if !*isNew {
			if m, err := matchByTitle(st, *title); err != nil {
				return err
			} else if m != "" && m != *slug {
				fmt.Fprintf(out, "Matched the existing doc %q by title.\n", *title)
				*slug = m
			}
		}
	}
	abs, _ := filepath.Abs(pos[0])
	res, err := st.Import(data, *slug, *title, *kind, abs, now())
	if err != nil {
		return err
	}
	if res.New && *parent != "" {
		if err := st.SetParent(res.Doc.Slug, *parent); err != nil {
			return err
		}
	}
	v := res.Version
	switch {
	case res.DroppedDraft > 0:
		fmt.Fprintf(out, "Same as the approved v%d. Removed the unapproved draft v%d.\n", v.N, res.DroppedDraft)
		return nil
	case res.Unchanged:
		fmt.Fprintf(out, "%s is unchanged since v%d. Nothing to do.\n", *slug, v.N)
		return nil
	case res.New:
		fmt.Fprintf(out, "Imported %q as %s, v%d.\n", res.Doc.Title, *slug, v.N)
	case res.Replaced:
		fmt.Fprintf(out, "Replaced the unapproved v%d of %s with this file.\n", v.N, *slug)
	default:
		fmt.Fprintf(out, "Imported a new version of %s: v%d. The baseline stays v%d until you approve.\n", *slug, v.N, res.Doc.Baseline().N)
	}
	fmt.Fprintf(out, "\nNext: specpin tag %s\n", *slug)
	return nil
}

// matchByTitle returns the slug of an existing doc whose title matches,
// case-insensitively and with whitespace collapsed, or "" if none does.
// This is how a re-exported Notion page (new file name, same title) lands
// back on the same doc instead of creating a new one.
func matchByTitle(st *store.Store, title string) (string, error) {
	docs, err := st.Docs()
	if err != nil {
		return "", err
	}
	want := normalizeTitle(title)
	for _, d := range docs {
		if normalizeTitle(d.Title) == want {
			return d.Slug, nil
		}
	}
	return "", nil
}

func normalizeTitle(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func firstHeading(text, fallback string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "#") {
			if h := strings.TrimSpace(strings.TrimLeft(t, "#")); h != "" {
				return h
			}
		}
	}
	return fallback
}

func cmdTag(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("tag", flag.ContinueOnError)
	printPrompt := fs.Bool("print-prompt", false, "print the prompt instead of running the agent")
	from := fs.String("from", "", "read the agent's reply from this file (- for stdin)")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for the agent")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("tag takes one doc name")
	}
	slug := pos[0]
	st, err := open()
	if err != nil {
		return err
	}
	if st.Connected() {
		return errOnDashboard
	}

	if *printPrompt {
		p, err := promptFor(st, slug)
		if err != nil {
			return err
		}
		fmt.Fprint(out, p)
		return nil
	}

	var res *tag.Result
	if *from != "" {
		var data []byte
		if *from == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(*from)
		}
		if err != nil {
			return err
		}
		res, err = tag.Accept(st, slug, string(data), "you", now())
		return report(out, slug, "The reply", res, err)
	}

	cfg, err := st.Config()
	if err != nil {
		return err
	}
	who := displayName(cfg.Agent.Name)
	fmt.Fprintf(errOut, "Asking %s to read %s. This usually takes under a minute.\n", who, slug)
	res, err = tag.Tag(st, slug, func(prompt string) (string, error) {
		return agent.Run(context.Background(), cfg.Agent.Command, prompt, *timeout)
	}, cfg.Agent.Name, now())
	return report(out, slug, who, res, err)
}

func promptFor(st *store.Store, slug string) (string, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return "", err
	}
	v := d.Latest()
	if v == nil {
		return "", fmt.Errorf("%s has no versions", slug)
	}
	src, err := st.Source(v.Source)
	if err != nil {
		return "", err
	}
	var prev []store.Requirement
	if b := d.Baseline(); b != nil && b.N != v.N {
		if prev, err = st.Requirements(slug, b.N); err != nil {
			return "", err
		}
	}
	return tag.Prompt(d.Title, d.Kind, string(src), prev, st.IDsEverUsed(d, v.N)), nil
}

// warnUntracked prints a non-blocking note listing any untracked files
// in root, other than .specpin/. It prints nothing on a clean tree.
func warnUntracked(root string, out io.Writer) {
	paths, err := gitx.Untracked(root)
	if err != nil || len(paths) == 0 {
		return
	}
	shown := paths
	if len(shown) > 6 {
		shown = shown[:6]
	}
	fmt.Fprintf(out, "Note: %d untracked file(s) aren't part of any commit yet: %s", len(paths), strings.Join(shown, ", "))
	if len(paths) > len(shown) {
		fmt.Fprintf(out, ", and %d more", len(paths)-len(shown))
	}
	fmt.Fprintln(out, ".")
	fmt.Fprintln(out, "If any of these belong to this change, commit them first so the commit it's pinned to actually matches your code.")
	fmt.Fprintln(out)
}

// pickCommit resolves which commit a new baseline or proposed link set
// should be pinned to. An explicit ref always wins. Otherwise, it warns
// about any untracked files, then -- only when interactive is set,
// which happens only for an explicit --pick-commit flag, never by
// guessing from the environment -- offers a short list of recent
// commits to choose from, read from in. HEAD is the default either way,
// so a plain `approve` or `link` with neither flag never reads from in
// and behaves exactly as before.
func pickCommit(root, explicit string, interactive bool, in io.Reader, out io.Writer) (string, error) {
	if explicit != "" {
		return gitx.ResolveCommit(root, explicit)
	}
	warnUntracked(root, out)
	head := gitx.Head(root)
	if !interactive {
		return head, nil
	}
	commits, err := gitx.RecentCommits(root, 8)
	if err != nil || len(commits) == 0 {
		return head, nil
	}
	fmt.Fprintln(out, "Which commit should this be pinned to?")
	for i, c := range commits {
		marker := "  "
		if c.SHA == head {
			marker = "->"
		}
		fmt.Fprintf(out, "%s %d) %s  %s  %s\n", marker, i+1, c.Short(), c.Date, c.Subject)
	}
	fmt.Fprintf(out, "Pick a number, or press Enter for HEAD (%s): ", head[:min(7, len(head))])
	line, _ := bufio.NewReader(in).ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return head, nil
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 1 || n > len(commits) {
		return "", fmt.Errorf("%q is not one of the numbers shown", line)
	}
	return commits[n-1].SHA, nil
}

func displayName(n string) string {
	switch n {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	}
	return n
}

func report(out io.Writer, slug, who string, res *tag.Result, err error) error {
	if errors.Is(err, tag.ErrRejected) {
		fmt.Fprintf(out, "Nothing was saved. %s did not pass these checks", who)
		if res.Attempts > 1 {
			fmt.Fprintf(out, " after %d tries", res.Attempts)
		}
		fmt.Fprintln(out, ":")
		for _, p := range res.Problems {
			fmt.Fprintln(out, "  -", p)
		}
		return errors.New("tagging failed")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s found %d requirements in %s v%d.\n\n", who, len(res.Reqs), slug, res.Version)
	if res.Changes == nil {
		printReqs(out, res.Reqs, false)
	} else {
		printChanges(out, res.Changes, "the baseline", false)
	}
	if len(res.Suspects) > 0 {
		fmt.Fprintln(out, "\nCheck these:")
		for _, s := range res.Suspects {
			fmt.Fprintf(out, "  %s and %s look like the same requirement, renumbered.\n", s.Old, s.New)
		}
	}
	fmt.Fprintf(out, "\nCheck them with `specpin show %s --quotes`, then run `specpin approve %s`.\n", slug, slug)
	return nil
}

func printChanges(out io.Writer, cs []tag.Change, label string, quotes bool) {
	count := map[string]int{}
	for _, c := range cs {
		count[c.Kind]++
	}
	fmt.Fprintf(out, "Compared with %s: %d changed, %d added, %d removed, %d the same.\n\n",
		label, count["changed"], count["added"], count["removed"], count["same"])
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	quote := func(q string) {
		if quotes {
			fmt.Fprintf(w, "  \t\tfrom the doc: %q\n", q)
		}
	}
	for _, c := range cs {
		switch c.Kind {
		case "changed":
			fmt.Fprintf(w, "  changed\t%s\t%s\n", c.New.ID, c.New.Text)
			fmt.Fprintf(w, "  \t\twas: %s\n", c.Old.Text)
			quote(c.New.Quote)
		case "added":
			fmt.Fprintf(w, "  added\t%s\t%s\n", c.New.ID, c.New.Text)
			quote(c.New.Quote)
		case "removed":
			fmt.Fprintf(w, "  removed\t%s\t%s\n", c.Old.ID, c.Old.Text)
			quote(c.Old.Quote)
		}
	}
	w.Flush()
}

func printReqs(out io.Writer, reqs []store.Requirement, quotes bool) {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, r := range reqs {
		fmt.Fprintf(w, "  %s\t%s\n", r.ID, r.Text)
		if quotes {
			fmt.Fprintf(w, "  \tfrom the doc: %q\n", r.Quote)
		}
	}
	w.Flush()
}

func cmdShow(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	n := fs.Int("v", 0, "version (default: latest)")
	quotes := fs.Bool("quotes", false, "show the words each requirement came from")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) != 1 {
		return usageError("show takes one doc name")
	}
	st, err := open()
	if err != nil {
		return err
	}
	d, err := st.Doc(pos[0])
	if err != nil {
		return err
	}
	v := d.Version(*n)
	if *n == 0 {
		v = d.Latest()
	}
	if v == nil {
		return fmt.Errorf("%s has no v%d", d.Slug, *n)
	}
	fmt.Fprintf(out, "%s, v%d: %s\n", d.Title, v.N, describe(v))
	if v.Status == store.Imported {
		fmt.Fprintf(out, "\nNo requirements yet. Run `specpin tag %s`.\n", d.Slug)
		return nil
	}
	reqs, err := st.Requirements(d.Slug, v.N)
	if err != nil {
		return err
	}
	fmt.Fprintln(out)
	printReqs(out, reqs, *quotes)
	return nil
}

func describe(v *store.Version) string {
	switch v.Status {
	case store.Approved:
		if v.RulesVersion > 0 {
			return fmt.Sprintf("rules v%d, pulled on %s", v.RulesVersion, v.ApprovedAt.Local().Format("2 Jan 2006"))
		}
		s := "approved"
		if v.ApprovedBy != "" {
			s += " by " + v.ApprovedBy
		}
		s += " on " + v.ApprovedAt.Local().Format("2 Jan 2006")
		if v.BaselineCommit != "" {
			s += " at commit " + v.BaselineCommit[:min(7, len(v.BaselineCommit))]
		}
		if v.Dirty {
			s += " (uncommitted changes)"
		}
		return s
	case store.Tagged:
		return "tagged by " + displayName(v.TaggedBy) + ", waiting for approval"
	}
	return "imported " + v.ImportedAt.Local().Format("2 Jan 2006") + ", not tagged yet"
}

func cmdApprove(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("approve", flag.ContinueOnError)
	acceptRenumbers := fs.Bool("accept-renumbers", false, "approve even though a requirement looks renumbered rather than kept stable")
	dirty := fs.Bool("dirty", false, "approve even though the work tree has uncommitted changes")
	links := fs.Bool("links", false, "approve the latest proposed link set instead of a doc version")
	commitFlag := fs.String("commit", "", "pin the baseline to this commit instead of HEAD")
	pickCommitFlag := fs.Bool("pick-commit", false, "show recent commits and choose one instead of using HEAD")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) != 1 {
		return usageError("approve takes one doc name")
	}
	st, err := open()
	if err != nil {
		return err
	}
	if st.Connected() && !*links {
		return errOnDashboard
	}

	if *links {
		if *commitFlag != "" || *pickCommitFlag {
			return usageError("--commit and --pick-commit only apply to approving a doc version; a link set is already pinned to the commit it was proposed against")
		}
		warnUntracked(st.Root, out)
		ls, err := link.ApproveLinks(st, pos[0], *dirty, now())
		if err != nil {
			return err
		}
		if st.Connected() {
			fmt.Fprintln(out, "The links are approved.")
			printNotes(out, ls.Notes)
			return nil
		}
		fmt.Fprintf(out, "%s's link set l%d is now approved.\n", pos[0], ls.K)
		return nil
	}

	commit, err := pickCommit(st.Root, *commitFlag, *pickCommitFlag, os.Stdin, out)
	if err != nil {
		return err
	}
	v, err := tag.Approve(st, pos[0], commit, *acceptRenumbers, *dirty, now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s v%d is now the baseline.", pos[0], v.N)
	switch {
	case commit == "":
		fmt.Fprint(out, " The repo has no commits yet, so it is not tied to one.")
	case v.Dirty:
		fmt.Fprintf(out, " The code was at commit %s (uncommitted changes).", commit[:7])
	default:
		fmt.Fprintf(out, " The code was at commit %s.", commit[:7])
	}
	fmt.Fprintln(out)

	needs, err := link.StaleRequirements(st, pos[0])
	if err != nil {
		return err
	}
	if len(needs) > 0 {
		sort.Slice(needs, func(i, j int) bool { return needs[i].ID < needs[j].ID })
		var parts []string
		for _, n := range needs {
			label := n.Kind
			if label == "added" {
				label = "new"
			}
			parts = append(parts, fmt.Sprintf("%s (%s)", n.ID, label))
		}
		noun := "requirement needs"
		if len(needs) > 1 {
			noun = "requirements need"
		}
		fmt.Fprintf(out, "%d %s linking again: %s. Run `specpin link %s --only changed`.\n", len(needs), noun, strings.Join(parts, ", "), pos[0])
	}
	return nil
}

// historyEntry and historyOutput are the documented JSON shape of
// `specpin history --json`.
type historyEntry struct {
	V       int    `json:"v"`
	Status  string `json:"status"`
	Date    string `json:"date,omitempty"`
	By      string `json:"by,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Changed int    `json:"changed"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

type historyOutput struct {
	Doc      string         `json:"doc"`
	Versions []historyEntry `json:"versions"`
}

func cmdHistory(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print as JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) != 1 {
		return usageError("history takes one doc name")
	}
	st, err := open()
	if err != nil {
		return err
	}
	d, err := st.Doc(pos[0])
	if err != nil {
		return err
	}

	ho := historyOutput{Doc: d.Slug}
	var lastApprovedReqs []store.Requirement
	for i := range d.Versions {
		v := &d.Versions[i]
		e := historyEntry{V: v.N, Status: string(v.Status)}
		switch v.Status {
		case store.Approved:
			e.Date = v.ApprovedAt.Local().Format("2 Jan 2006")
			e.By = v.ApprovedBy
			if v.BaselineCommit != "" {
				e.Commit = v.BaselineCommit[:min(7, len(v.BaselineCommit))]
			}
		case store.Tagged:
			if v.TaggedAt != nil {
				e.Date = v.TaggedAt.Local().Format("2 Jan 2006")
			}
			e.By = displayName(v.TaggedBy)
		default:
			e.Date = v.ImportedAt.Local().Format("2 Jan 2006")
		}
		if v.Status != store.Imported {
			if reqs, err := st.Requirements(d.Slug, v.N); err == nil {
				for _, c := range tag.Diff(lastApprovedReqs, reqs) {
					switch c.Kind {
					case "changed":
						e.Changed++
					case "added":
						e.Added++
					case "removed":
						e.Removed++
					}
				}
				if v.Status == store.Approved {
					lastApprovedReqs = reqs
				}
			}
		}
		ho.Versions = append(ho.Versions, e)
	}

	if *asJSON {
		b, err := json.MarshalIndent(ho, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(b))
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "V\tSTATUS\tDATE\tBY\tCOMMIT\tCHANGES")
	for _, e := range ho.Versions {
		by, commit := e.By, e.Commit
		if by == "" {
			by = "-"
		}
		if commit == "" {
			commit = "-"
		}
		changes := "-"
		if parts := changeParts(e.Changed, e.Added, e.Removed); len(parts) > 0 {
			changes = strings.Join(parts, ", ")
		}
		fmt.Fprintf(w, "v%d\t%s\t%s\t%s\t%s\t%s\n", e.V, e.Status, e.Date, by, commit, changes)
	}
	return w.Flush()
}

func changeParts(changed, added, removed int) []string {
	var parts []string
	if changed > 0 {
		parts = append(parts, fmt.Sprintf("%d changed", changed))
	}
	if added > 0 {
		parts = append(parts, fmt.Sprintf("%d added", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("%d removed", removed))
	}
	return parts
}

func cmdDiff(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	quotes := fs.Bool("quotes", false, "show the words each changed requirement came from")
	asJSON := fs.Bool("json", false, "print as JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) < 1 || len(pos) > 3 {
		return usageError("diff takes one doc name and up to two version numbers")
	}
	st, err := open()
	if err != nil {
		return err
	}
	d, err := st.Doc(pos[0])
	if err != nil {
		return err
	}

	version := func(s string) (*store.Version, error) {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, usageError(fmt.Sprintf("%q is not a version number", s))
		}
		if v := d.Version(n); v != nil {
			return v, nil
		}
		return nil, fmt.Errorf("%s has no v%d (check with `specpin history %s`)", d.Slug, n, d.Slug)
	}

	var vA, vB *store.Version
	switch len(pos) {
	case 1:
		// Default to the most recent change (the last two versions),
		// not baseline vs latest: once every version is approved,
		// baseline and latest are the same version, and that diff is
		// always empty. "What changed most recently" stays meaningful
		// no matter how many versions are approved.
		if len(d.Versions) < 2 {
			return fmt.Errorf("%s has only one version; nothing to diff yet (check with `specpin history %s`)", d.Slug, d.Slug)
		}
		vA = &d.Versions[len(d.Versions)-2]
		vB = d.Latest()
	case 2:
		vA = d.Baseline()
		if vA == nil {
			return fmt.Errorf("%s has no approved baseline yet", d.Slug)
		}
		if vB, err = version(pos[1]); err != nil {
			return err
		}
	case 3:
		if vA, err = version(pos[1]); err != nil {
			return err
		}
		if vB, err = version(pos[2]); err != nil {
			return err
		}
	}
	if vA == nil || vB == nil {
		return fmt.Errorf("%s does not have both versions to compare (check with `specpin history %s`)", d.Slug, d.Slug)
	}

	reqsA, _ := st.Requirements(d.Slug, vA.N)
	reqsB, _ := st.Requirements(d.Slug, vB.N)
	changes := tag.Diff(reqsA, reqsB)

	if *asJSON {
		b, err := json.MarshalIndent(changes, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(b))
		return nil
	}
	printChanges(out, changes, fmt.Sprintf("v%d", vA.N), *quotes)
	return nil
}

func cmdDocs(out io.Writer) error {
	st, err := open()
	if err != nil {
		return err
	}
	docs, err := st.Docs()
	if err != nil {
		return err
	}
	if st.Connected() {
		local, err := st.LocalDocs()
		if err != nil {
			return err
		}
		if len(local) > 0 {
			defer fmt.Fprintf(out, "\nNot used while this repo is connected, because its rules come from the dashboard: %s imported here.\n", count(len(local), "doc"))
		}
	}
	if len(docs) == 0 {
		fmt.Fprintln(out, "No docs yet. Bring one in with `specpin import <file>`.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "DOC\tTITLE\tBASELINE\tLATEST")
	for _, d := range docs {
		base := "none yet"
		if b := d.Baseline(); b != nil {
			base = fmt.Sprintf("v%d", b.N)
			if b.Dirty {
				base += " (uncommitted changes)"
			}
		}
		latest := "-"
		if l := d.Latest(); l != nil && l.Status != store.Approved {
			latest = fmt.Sprintf("v%d %s", l.N, l.Status)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", d.Slug, d.Title, base, latest)
	}
	return w.Flush()
}

func cmdDoc(args []string, out io.Writer) error {
	if len(args) == 0 {
		return usageError("doc requires a subcommand: set-parent")
	}
	switch args[0] {
	case "set-parent":
		return cmdDocSetParent(args[1:], out)
	}
	return usageError(fmt.Sprintf("unknown doc subcommand %q", args[0]))
}

func cmdDocSetParent(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("doc set-parent", flag.ContinueOnError)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageError(`doc set-parent takes a doc name and a parent name (or "none")`)
	}
	st, err := open()
	if err != nil {
		return err
	}
	parent := pos[1]
	if parent == "none" {
		parent = ""
	}
	if err := st.SetParent(pos[0], parent); err != nil {
		return err
	}
	if parent == "" {
		fmt.Fprintf(out, "%s no longer has a parent.\n", pos[0])
	} else {
		fmt.Fprintf(out, "%s's parent is now %s.\n", pos[0], parent)
	}
	return nil
}

// repeatedFlag collects every occurrence of a flag into a slice, for
// flags the standard library's flag package does not support repeating
// on its own (--path a --path b).
type repeatedFlag []string

func (r *repeatedFlag) String() string { return strings.Join(*r, ",") }
func (r *repeatedFlag) Set(v string) error {
	*r = append(*r, v)
	return nil
}

func cmdLink(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	var paths repeatedFlag
	fs.Var(&paths, "path", "limit the outline and index to this directory (repeatable)")
	printPrompt := fs.Bool("print-prompt", false, "print the prompt instead of running the agent")
	stats := fs.Bool("stats", false, "print each batch's requirement count, character count and omissions, instead of running the agent")
	from := fs.String("from", "", "read the agent's reply from this file (- for stdin)")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for the agent")
	only := fs.String("only", "", `relink only what changed since the approved link set (pass "changed"), or these specific requirement IDs, comma-separated (e.g. "O-1,O-2") -- the exact form a failed batch's retry command (M7) uses`)
	allowSecrets := fs.Bool("allow-secrets", false, "send the prompt even if it looks like it contains a secret")
	commitFlag := fs.String("commit", "", "pin the proposed link set to this commit instead of HEAD")
	pickCommitFlag := fs.Bool("pick-commit", false, "show recent commits and choose one instead of using HEAD")
	fromPR := fs.Int("from-pr", 0, "add the links CI suggests on this pull request")
	fromScan := fs.Bool("from-scan", false, "add the links the last full scan suggests")
	yes := fs.Bool("yes", false, "with --from-pr or --from-scan: add them without asking")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *fromPR != 0 || *fromScan {
		if *fromPR < 0 || (*fromPR != 0 && *fromScan) || len(pos) != 0 {
			return usageError("use link --from-pr <number> or link --from-scan, without anything else")
		}
		st, err := open()
		if err != nil {
			return err
		}
		return linkSuggested(st, *fromPR, *yes, os.Stdin, out)
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) != 1 {
		return usageError("link takes one doc name")
	}
	var onlyReqs []string
	if *only != "" && *only != "changed" {
		onlyReqs = strings.Split(*only, ",")
	}
	slug := pos[0]
	st, err := open()
	if err != nil {
		return err
	}
	opts := link.Options{Paths: []string(paths), OnlyChanged: *only == "changed", OnlyReqs: onlyReqs}

	if *stats {
		return printLinkStats(out, st, slug, opts)
	}

	// Code from the repo goes into this prompt, so it is scanned for
	// likely secrets before it is ever sent or printed -- but not for
	// --from, which sends nothing anywhere; the reply is already in hand.
	if *from == "" {
		promptText, err := link.PromptFor(st, slug, opts)
		if err != nil {
			return err
		}
		if !*allowSecrets {
			if found := link.ScanSecrets(promptText); len(found) > 0 {
				fmt.Fprintln(out, "This looks like it has a secret in it, so nothing was sent:")
				for _, s := range found {
					fmt.Fprintf(out, "  line %d: %s\n", s.Line, s.Kind)
				}
				fmt.Fprintln(out, "\nIf this is a false alarm, run again with --allow-secrets.")
				return errors.New("possible secret in the prompt")
			}
		}
		if *printPrompt {
			fmt.Fprint(out, promptText)
			return nil
		}
	}

	commit, err := pickCommit(st.Root, *commitFlag, *pickCommitFlag, os.Stdin, out)
	if err != nil {
		return err
	}

	var res *link.Result
	if *from != "" {
		var data []byte
		if *from == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(*from)
		}
		if err != nil {
			return err
		}
		res, err = link.Accept(st, slug, string(data), "you", commit, opts, now())
		return reportLink(out, slug, "The reply", res, err)
	}

	cfg, err := st.Config()
	if err != nil {
		return err
	}
	who := displayName(cfg.Agent.Name)
	fmt.Fprintf(errOut, "Asking %s to map %s to code. This usually takes under a minute.\n", who, slug)
	// Only printed when there's more than one batch (a repository
	// large enough to need M7's batching): the single-batch case,
	// every repo this project tested before gin, keeps today's exact
	// stderr output with no added noise.
	opts.Progress = func(i, n int, ids []string) {
		if n > 1 {
			fmt.Fprintf(errOut, "  Batch %d of %d: %s\n", i, n, strings.Join(ids, ", "))
		}
	}
	res, err = link.Link(st, slug, func(prompt string) (string, error) {
		return agent.Run(context.Background(), cfg.Agent.Command, prompt, *timeout)
	}, cfg.Agent.Name, commit, opts, now())
	return reportLink(out, slug, who, res, err)
}

func reportLink(out io.Writer, slug, who string, res *link.Result, err error) error {
	if errors.Is(err, link.ErrRejected) {
		fmt.Fprintf(out, "Nothing was saved. %s did not pass these checks", who)
		if res.Attempts > 1 {
			fmt.Fprintf(out, " after %d tries", res.Attempts)
		}
		fmt.Fprintln(out, ":")
		for _, p := range res.Problems {
			fmt.Fprintln(out, "  -", p)
		}
		return errors.New("linking failed")
	}
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	counts := map[store.LinkStatus]int{}
	for _, it := range res.Items {
		counts[it.Status]++
		fmt.Fprintf(w, "  %s\t%s\t%s\n", it.Req, it.Status, shortSymbolIDs(it.Symbols))
	}
	w.Flush()
	fmt.Fprintf(out, "\n%d implemented, %d partial, %d not implemented, %d not applicable\n",
		counts[store.Implemented], counts[store.Partial], counts[store.NotImplemented], counts[store.NotApplicable])
	for _, n := range res.Notes {
		fmt.Fprintln(out, "  Note:", n)
	}
	if len(res.FailedReqs) > 0 {
		fmt.Fprintf(out, "\n%d requirement(s) could not be linked this run: %s\n", len(res.FailedReqs), strings.Join(res.FailedReqs, ", "))
		fmt.Fprintf(out, "Retry with `specpin link %s --only %s`.\n", slug, strings.Join(res.FailedReqs, ","))
	}
	fmt.Fprintf(out, "\nCheck them with `specpin links %s`, then run `specpin approve %s --links`.\n", slug, slug)
	return nil
}

// printLinkStats prints one line per batch `specpin link` would ask
// about, with no agent call -- the same batches --print-prompt would
// show. Exists so a later fix (M7's own scale work) has a real number
// to check itself against instead of re-deriving one by hand.
func printLinkStats(out io.Writer, st *store.Store, slug string, opts link.Options) error {
	stats, err := link.Stats(st, slug, opts)
	if err != nil {
		return err
	}
	if len(stats) == 0 {
		fmt.Fprintln(out, "Nothing to link -- every requirement is carried over unchanged.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "Batch\tRequirements\tPackages\tChars\tOmitted\n")
	totalChars := 0
	for i, s := range stats {
		pkgs := "unscoped"
		if len(s.Packages) > 0 {
			pkgs = strings.Join(s.Packages, ", ")
		}
		omitted := fmt.Sprintf("%d pkg, %d lines, %d bodies", s.OmittedPkgs, s.OmittedLines, s.OmittedBodies)
		fmt.Fprintf(w, "%d/%d\t%s\t%s\t%d\t%s\n", i+1, len(stats), strings.Join(s.ReqIDs, ","), pkgs, s.PromptChars, omitted)
		totalChars += s.PromptChars
	}
	w.Flush()
	fmt.Fprintf(out, "\n%d batch(es), %d characters total.\n", len(stats), totalChars)
	return nil
}

// symbolRefLines returns the lines worth showing for s: its own
// sub-range's lines (already resolved and stored by Fill, same as
// Lines is) when it named one, otherwise its whole Lines.
func symbolRefLines(s store.SymbolRef) [2]int {
	if s.SubLines == nil {
		return s.Lines
	}
	return *s.SubLines
}

func shortSymbolIDs(syms []store.SymbolRef) string {
	parts := make([]string, len(syms))
	for i, s := range syms {
		parts[i] = shortSymbolID(s.ID)
	}
	return strings.Join(parts, ", ")
}

// shortSymbolID shortens an import-path-qualified symbol ID to
// pkg.Name, e.g. example.com/app/otp.codeTTL -> otp.codeTTL.
func shortSymbolID(id string) string {
	dot := strings.LastIndexByte(id, '.')
	if dot < 0 {
		return id
	}
	pkgPath, name := id[:dot], id[dot:]
	if slash := strings.LastIndexByte(pkgPath, '/'); slash >= 0 {
		pkgPath = pkgPath[slash+1:]
	}
	return pkgPath + name
}

func cmdLinks(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("links", flag.ContinueOnError)
	k := fs.Int("k", 0, "link set number (default: latest)")
	asJSON := fs.Bool("json", false, "print as JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 1)
	if len(pos) != 1 {
		return usageError("links takes one doc name")
	}
	st, err := open()
	if err != nil {
		return err
	}
	d, err := st.Doc(pos[0])
	if err != nil {
		return err
	}

	var ls *store.LinkSetMeta
	var items []store.LinkItem
	committed := false
	if *k == 0 {
		ls = d.LatestLinkSet()
		if ls == nil && st.Connected() {
			if ls, items, err = linkfile.Approved(st, d); err != nil {
				return err
			}
			committed = true
		}
	} else {
		for i := range d.LinkSets {
			if d.LinkSets[i].K == *k {
				ls = &d.LinkSets[i]
			}
		}
	}
	if ls == nil {
		if *k == 0 {
			return fmt.Errorf("%s has no link set yet; run `specpin link %s` first", pos[0], pos[0])
		}
		return fmt.Errorf("%s has no link set l%d", pos[0], *k)
	}
	if !committed {
		if items, err = st.LinkItems(pos[0], ls.K); err != nil {
			return err
		}
	}

	if *asJSON {
		b, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(b))
		return nil
	}

	status := "proposed"
	if ls.Status == store.LinkApproved {
		status = "approved"
	}
	if committed {
		fmt.Fprintf(out, "%s, approved links (%s):\n\n", d.Title, linkfile.Dir)
	} else {
		fmt.Fprintf(out, "%s, link set l%d (%s, doc v%d):\n\n", d.Title, ls.K, status, ls.DocVersion)
	}
	for _, it := range items {
		fmt.Fprintf(out, "  %s  %s  %s\n", it.Req, it.Status, it.How)
		for _, s := range it.Symbols {
			lines := symbolRefLines(s)
			fmt.Fprintf(out, "      %s:%d-%d %s (%s)\n", s.File, lines[0], lines[1], shortSymbolID(s.ID), s.Role)
		}
	}
	return nil
}
