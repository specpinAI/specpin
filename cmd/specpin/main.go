// Command specpin keeps agreed docs and the code that implements them in step.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"specpin.dev/specpin/internal/agent"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
)

const version = "0.1.0-dev"

const usage = `SpecPin keeps what your team agreed and what your code does in step.

Usage:
  specpin init [--agent claude|codex]     set up .specpin/ in this repo (never committed)
  specpin import <file> [--doc name]      bring in a doc (Markdown, or a Notion export)
  specpin tag <doc> [--print-prompt]      have your agent number its requirements
  specpin tag <doc> --from <reply.json>   use a reply you got from an agent yourself
  specpin show <doc> [--v N]              list a version's requirements
  specpin approve <doc>                   make the tagged version the baseline
  specpin docs                            list every doc and its versions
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
		fmt.Fprintln(os.Stderr, "specpin:", err)
		os.Exit(1)
	}
}

type usageError string

func (u usageError) Error() string { return string(u) }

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
	case "docs":
		return cmdDocs(out)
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
	excluded, err := gitx.Exclude(root, "/"+store.DirName+"/")
	if err != nil {
		return err
	}
	if !created {
		fmt.Fprintf(out, "SpecPin is already set up in %s\n", st.Dir)
		return nil
	}
	fmt.Fprintf(out, "Set up %s\n", st.Dir)
	if excluded {
		fmt.Fprintln(out, "Added it to .git/info/exclude, so it is never committed. No tracked file was changed.")
	}
	fmt.Fprintf(out, "Agent: %s (%s)\n\nNext: specpin import <file>\n", *name, strings.Join(command, " "))
	return nil
}

func open() (*store.Store, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return store.Open(cwd)
}

func cmdImport(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	slug := fs.String("doc", "", "doc name (default: from the file name, or matched by title)")
	title := fs.String("title", "", "doc title (default: first heading)")
	kind := fs.String("kind", "functional", "what the doc is: roadmap, functional, design, limits, other")
	isNew := fs.Bool("new", false, "create a new doc even if the title matches an existing one")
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
		printChanges(out, res.Changes)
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

func printChanges(out io.Writer, cs []tag.Change) {
	count := map[string]int{}
	for _, c := range cs {
		count[c.Kind]++
	}
	fmt.Fprintf(out, "Compared with the baseline: %d changed, %d added, %d removed, %d the same.\n\n",
		count["changed"], count["added"], count["removed"], count["same"])
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, c := range cs {
		switch c.Kind {
		case "changed":
			fmt.Fprintf(w, "  changed\t%s\t%s\n", c.New.ID, c.New.Text)
			fmt.Fprintf(w, "  \t\twas: %s\n", c.Old.Text)
		case "added":
			fmt.Fprintf(w, "  added\t%s\t%s\n", c.New.ID, c.New.Text)
		case "removed":
			fmt.Fprintf(w, "  removed\t%s\t%s\n", c.Old.ID, c.Old.Text)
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
	var v *store.Version
	for i := range d.Versions {
		if *n == 0 || d.Versions[i].N == *n {
			v = &d.Versions[i]
		}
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
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("approve takes one doc name")
	}
	st, err := open()
	if err != nil {
		return err
	}
	commit := gitx.Head(st.Root)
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
