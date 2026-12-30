package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// releaseResult is what release check --json prints.
type releaseResult struct {
	Release   string              `json:"release"`
	CutCommit string              `json:"cut_commit"`
	CutAt     time.Time           `json:"cut_at"`
	Newer     int                 `json:"newer"` // rules approved since then
	Answers   []wire.RuleDecision `json:"answers"`
}

// cmdRelease is `specpin release check`: on a release branch, it finds the
// rules approved after the release was cut that this branch doesn't carry,
// and asks the project's owner about each one once: backport it or skip it.
func cmdRelease(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "check" {
		return usageError("release requires a subcommand: check")
	}
	fs := flag.NewFlagSet("release check", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the result as JSON")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("release check takes no positional arguments")
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	pf, _, err := projectfile.Read(root)
	if errors.Is(err, projectfile.ErrNotConnected) {
		return exitWith(api.ExitOther, "This repo isn't connected. Run specpin connect.")
	}
	if err != nil {
		return exitWith(api.ExitOther, "%v", err)
	}
	st, err := open()
	if err != nil {
		return err
	}
	c, err := remote.Load(root)
	if err != nil {
		return err
	}

	branch, err := gitx.CurrentBranch(root)
	if err != nil {
		return err
	}
	if c.ReleaseBranch(branch) == "" {
		on := "You're on " + branch + "."
		if branch == "" {
			on = "No branch is checked out."
		}
		return exitWith(api.ExitUsage, "release check runs on a release branch (%s). %s", c.ReleasePattern(), on)
	}
	base := c.Repo.DefaultBranch
	if base == "" {
		base = gitx.DefaultBranch(root)
	}
	if base == "" {
		return exitWith(api.ExitOther, "Couldn't tell this repo's default branch. Run git remote set-head origin --auto, then try again.")
	}
	cut, cutAt, err := gitx.CutPoint(root, branch, base)
	if err != nil {
		if shallow, serr := gitx.IsShallow(root); serr == nil && shallow {
			return exitWith(api.ExitOther, "This is a shallow clone, so it doesn't show where %s left %s. Run git fetch --unshallow, then try again.", branch, base)
		}
		return exitWith(api.ExitOther, "Couldn't find where %s left %s. Run git fetch origin, then try again.", branch, base)
	}
	newer := c.NewerSince(cutAt)
	missing, err := missingOnBranch(st, newer)
	if err != nil {
		return err
	}
	res := releaseResult{Release: branch, CutCommit: cut, CutAt: cutAt, Newer: len(newer), Answers: []wire.RuleDecision{}}
	if !*asJSON {
		fmt.Fprintf(out, "%s was cut on %s (merge-base %s).\n", branch, cutAt.Local().Format("2 Jan 2006"), cut[:min(7, len(cut))])
	}
	if len(missing) == 0 {
		switch {
		case *asJSON:
			return printJSON(out, res)
		case len(newer) == 0:
			fmt.Fprintln(out, "Nothing to ask: no rule was approved since then.")
		default:
			fmt.Fprintf(out, "Nothing to ask: this branch has every rule approved since then (%d).\n", len(newer))
		}
		return nil
	}

	s, err := newSession()
	if err != nil {
		return err
	}
	ctx, cancel := callCtx()
	defer cancel()
	ans, err := s.client.ReleaseMissing(ctx, pf.Repo, branch, wire.ReleaseMissingRequest{CutCommit: cut, CutAt: cutAt, RuleKeys: missing})
	if err != nil {
		return s.pullError(ctx, err, c.Project.Name, c)
	}
	res.Answers = append(res.Answers, ans.Answers...)
	remote.SortByKey(res.Answers, func(a wire.RuleDecision) string { return a.RuleKey })
	if *asJSON {
		return printJSON(out, res)
	}
	if len(missing) == 1 {
		fmt.Fprintln(out, "1 rule approved since then is missing on this branch:")
	} else {
		fmt.Fprintf(out, "%d rules approved since then are missing on this branch:\n", len(missing))
	}
	for _, a := range res.Answers {
		rule, _ := c.Rule(a.RuleKey)
		status := "asked the owner now"
		switch {
		case a.Decision == wire.DecisionSkip, a.Decision == wire.DecisionBackport:
			status = "already answered: " + a.Decision
		case c.Decision(branch, a.RuleKey) == wire.DecisionPending:
			status = "waiting on the owner"
		}
		fmt.Fprintf(out, "  %-6s %-40s %s\n", a.RuleKey, short(rule.Text, 40), status)
	}
	fmt.Fprintln(out, "Run specpin pull later to get the answers.")
	return nil
}

// missingOnBranch returns the keys of those rules that the code checked out
// now doesn't carry, as verify sees it: nothing is linked to them, or what is
// linked is missing, changed or incomplete here.
func missingOnBranch(st *store.Store, rules []wire.Rule) ([]string, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	rep, err := drift.Verify(st, st.Root)
	if err != nil {
		return nil, err
	}
	state := map[string]drift.ReqState{}
	for _, d := range rep.Docs {
		for _, r := range d.Requirements {
			state[r.ID] = r.State
		}
	}
	var keys []string
	for _, r := range rules {
		switch state[r.Key] {
		case drift.ReqOK, drift.ReqMoved, drift.ReqNeedsRecheck, drift.ReqNotApplicable:
		default:
			keys = append(keys, r.Key)
		}
	}
	return keys, nil
}
