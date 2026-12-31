package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"specpin.dev/specpin/internal/agent"
	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/prcheck"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// releaseResult is what release check --json prints.
type releaseResult struct {
	Head         string         `json:"head"`
	Target       string         `json:"target"`
	TargetKind   string         `json:"target_kind"` // branch or commit
	Added        int            `json:"added"`
	Changed      int            `json:"changed"`
	OnlyOnTarget int            `json:"only_on_target"`
	CodeChanged  int            `json:"code_changed"` // the same link on both sides, but not the same code
	RulesChecked int            `json:"rules_checked"`
	Findings     []wire.Finding `json:"findings"`
	Notes        []wire.Note    `json:"notes"`
}

// inTerminal reports whether a person can answer a question. A variable so
// tests can be either.
var inTerminal = func() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// errCouldntAsk is a release check without --yes where nobody can answer.
var errCouldntAsk = &exitError{code: api.ExitUsage, msg: "release check asks before it runs. Add --yes to run it without asking, for example in CI."}

// cmdRelease is `specpin release check`: it compares HEAD with a branch or a
// commit, the way a pull request does, and checks the rules where the links or
// the linked code differ. It never asks the server and sends nothing.
func cmdRelease(args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] != "check" {
		return usageError("release requires a subcommand: check")
	}
	fs := flag.NewFlagSet("release check", flag.ContinueOnError)
	target := fs.String("target", "", "the branch or commit to compare with")
	yes := fs.Bool("yes", false, "run without asking")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	remoteName := fs.String("remote", "origin", "the remote the target branch is on")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for the agent, per change")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("release check takes no positional arguments; name the target with --target")
	}
	if *target == "" {
		return usageError("release check needs a target: --target <branch or commit>")
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	if _, _, err := projectfile.Read(root); errors.Is(err, projectfile.ErrNotConnected) {
		return exitWith(api.ExitOther, "This repo isn't connected. Run specpin connect.")
	} else if err != nil {
		return exitWith(api.ExitOther, "%v", err)
	}
	st, err := open()
	if err != nil {
		return err
	}
	rules, err := remote.Load(root)
	if err != nil {
		return err
	}
	head, err := gitx.HeadCommit(root)
	if err != nil {
		return err
	}

	// With --json the words go to stderr, so stdout is only JSON.
	say := out
	if *asJSON {
		say = errOut
	}
	if dirty, err := gitx.IsDirty(root); err != nil {
		return err
	} else if dirty {
		fmt.Fprintln(say, "You have uncommitted changes. They aren't checked; commit them to include them.")
	}
	fetched := false
	t, err := gitx.ResolveTarget(root, *remoteName, *target, func() {
		fetched = true
		fmt.Fprintf(say, "Fetching %s ... ", *target)
	})
	if fetched {
		if err == nil {
			fmt.Fprintln(say, "done")
		} else {
			fmt.Fprintln(say)
		}
	}
	switch {
	case errors.Is(err, gitx.ErrTargetNotFound):
		return exitWith(api.ExitNoCheck, "Couldn't find %s: it isn't a branch on %s or a commit git knows.", *target, *remoteName)
	case errors.Is(err, gitx.ErrTargetNotFetched):
		return exitWith(api.ExitNoCheck, "Couldn't fetch %s from %s. Check your connection and access, then try again.", *target, *remoteName)
	case err != nil:
		return err
	}
	res := releaseResult{Head: head, Target: t.Commit, TargetKind: t.Kind, Findings: []wire.Finding{}, Notes: []wire.Note{}}

	branch, err := gitx.CurrentBranch(root)
	if err != nil {
		return err
	}
	if t.Commit == head {
		if *asJSON {
			return printJSON(out, res)
		}
		if branch == "" {
			branch = "HEAD"
		}
		fmt.Fprintf(out, "%s is at the same commit as %s. Nothing to check.\n", branch, *target)
		return nil
	}
	if !*yes {
		if ok, err := confirmCheck(in, say, branch, head, t); err != nil {
			return err
		} else if !ok {
			fmt.Fprintln(say, "Not run.")
			return nil
		}
	}

	c, err := prcheck.Compare(st, head, t.Commit, t.Name)
	if err != nil {
		return exitWith(api.ExitNoCheck, "%v", err)
	}
	res.Added, res.Changed, res.OnlyOnTarget = c.Count(linkfile.Added), c.Count(linkfile.Changed), c.Count(linkfile.OnlyOnTarget)
	res.CodeChanged, res.RulesChecked = len(c.CodeChanged), c.Rules()
	if res.RulesChecked == 0 {
		fmt.Fprintf(say, "The links and the linked code are the same as on %s.\n", *target)
	} else {
		fmt.Fprintf(say, "Links: %d added, %d changed, %d only on %s\n", res.Added, res.Changed, res.OnlyOnTarget, *target)
		if res.CodeChanged > 0 {
			fmt.Fprintf(say, "Linked code changed: %s\n", count(res.CodeChanged, "link"))
		}
		fmt.Fprintf(say, "Checking %s ...\n", count(res.RulesChecked, "rule"))
	}

	judgeFailed := false
	found, err := c.Check(rules, agentJudge(st, *timeout), func(err error) {
		if !judgeFailed {
			fmt.Fprintf(errOut, "Your agent couldn't judge a change, so it is listed as it is: %v\n", err)
		}
		judgeFailed = true
	})
	if err != nil {
		return err
	}
	res.Findings, res.Notes = found.Findings, found.Notes
	if *asJSON {
		if err := printJSON(out, res); err != nil {
			return err
		}
	} else {
		n := printFindings(out, found)
		printGaps(out, found)
		if n == 0 {
			fmt.Fprintln(out, "No problems. Nothing was sent.")
		} else {
			fmt.Fprintf(out, "%s. Nothing was sent; your PR's check will report the same.\n", count(n, "problem"))
		}
	}
	for _, f := range res.Findings {
		if !prcheck.Warning(f) {
			return errNeedsAttention
		}
	}
	return nil
}

// confirmCheck asks, with both commits. An empty answer from something that
// isn't a person counts as nobody there.
func confirmCheck(in io.Reader, out io.Writer, branch, head string, t gitx.Target) (bool, error) {
	if !inTerminal() {
		return false, errCouldntAsk
	}
	ours := "HEAD " + shortSHA(head)
	if branch != "" {
		ours = fmt.Sprintf("%s (HEAD %s)", branch, shortSHA(head))
	}
	theirs := fmt.Sprintf("%s (%s)", t.Name, shortSHA(t.Commit))
	if t.Kind == gitx.TargetCommit {
		theirs = "commit " + shortSHA(t.Commit)
	}
	fmt.Fprintf(out, "Run the release check of %s against %s? [y/N] ", ours, theirs)
	line, err := bufio.NewReader(in).ReadString('\n')
	if errors.Is(err, io.EOF) && line == "" {
		fmt.Fprintln(out)
		return false, errCouldntAsk
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// agentJudge is the developer's own agent, or nil when none is set up.
func agentJudge(st *store.Store, timeout time.Duration) drift.Judge {
	cfg, err := st.Config()
	if err != nil || len(cfg.Agent.Command) == 0 {
		return nil
	}
	return drift.AgentJudge(func(prompt string) (string, error) {
		return agent.Run(context.Background(), cfg.Agent.Command, prompt, timeout)
	}, cfg.Agent.Name, now())
}

// printGaps prints what is only a warning, a line for each kind.
func printGaps(out io.Writer, r *prcheck.Result) {
	var gaps, rules []string
	for _, f := range r.Findings {
		switch f.Kind {
		case wire.KindNotCovered:
			gaps = append(gaps, shortSymbolID(f.Symbol))
		case wire.KindNotBuilt:
			rules = append(rules, f.RuleKey)
		}
	}
	if n := len(gaps); n == 1 {
		fmt.Fprintf(out, "1 function changed with no rule linked (warning): %s\n", gaps[0])
	} else if n > 1 {
		fmt.Fprintf(out, "%d functions changed with no rule linked (warnings): %s\n", n, some(gaps))
	}
	if n := len(rules); n == 1 {
		fmt.Fprintf(out, "1 rule has no code (warning): %s\n", rules[0])
	} else if n > 1 {
		fmt.Fprintf(out, "%d rules have no code (warnings): %s\n", n, some(rules))
	}
}

// some lists the first ten, and says how many more there are.
func some(names []string) string {
	if n := len(names) - 10; n > 0 {
		return strings.Join(names[:10], ", ") + fmt.Sprintf(" and %d more", n)
	}
	return strings.Join(names, ", ")
}

// printFindings prints a line for each note and finding, and one for those
// that say the same about a rule. It returns how many lines are
// findings.
func printFindings(out io.Writer, r *prcheck.Result) int {
	type line struct{ key, text string }
	var notes, problems []line
	for _, n := range r.Notes {
		notes = append(notes, line{n.RuleKey, n.Text})
	}
	for _, f := range r.Findings {
		if prcheck.Warning(f) {
			continue
		}
		text := f.Text
		if f.Kind == wire.KindDrift {
			text = "drift: " + text
		}
		problems = append(problems, line{f.RuleKey, text})
	}
	width := 0
	for _, l := range append(append([]line{}, notes...), problems...) {
		width = max(width, len(l.key))
	}
	print := func(ls []line) int {
		seen := map[line]bool{}
		for _, l := range ls {
			if !seen[l] {
				seen[l] = true
				fmt.Fprintf(out, "  %-*s  %s\n", width, l.key, l.text)
			}
		}
		return len(seen)
	}
	print(notes)
	return print(problems)
}

func shortSHA(sha string) string { return sha[:min(7, len(sha))] }
