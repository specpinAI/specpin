package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/auth"
	"specpin.dev/specpin/internal/ci"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/prcheck"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// noModelKey is said once, whatever the model was wanted for.
const noModelKey = "specpin couldn't judge these changes. A project owner can add the model key in Settings > Model on the dashboard."

// cmdCI is `specpin ci`, the PR check in GitHub Actions: it signs in with the
// job's own token, pulls the rules, runs the release check against the branch
// the PR goes to, and sends one run. It ends with 0 once that is sent, whatever
// it found: the specpin check on the PR shows the result.
func cmdCI(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ci", flag.ContinueOnError)
	fullScan := fs.Bool("full-scan", false, "suggest links for every function in the repo, once, from a workflow_dispatch workflow")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("ci takes no positional arguments")
	}
	event := "pull_request"
	if *fullScan {
		event = "workflow_dispatch"
	}
	env, err := ci.ReadEnv(event)
	if errors.Is(err, ci.ErrNotHere) && *fullScan {
		return exitWith(api.ExitUsage, "specpin ci --full-scan runs in GitHub Actions, in a workflow that someone starts by hand (workflow_dispatch).")
	}
	if errors.Is(err, ci.ErrNotHere) {
		return exitWith(api.ExitUsage, "%v", err)
	}
	if err != nil {
		return exitWith(api.ExitNoCheck, "%v", err)
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	server, err := auth.Server()
	if err != nil {
		return err
	}
	ctx := context.Background()
	s, err := ci.SignIn(ctx, env, server, version)
	if err != nil {
		return ciError(server, err)
	}
	c, err := s.Client(ctx)
	if err != nil {
		return ciError(server, err)
	}
	res, err := c.Rules(ctx, s.RepoID, 0)
	if err != nil {
		return ciError(server, err)
	}
	rules := remote.FromResponse(res, "", now())
	fmt.Fprintf(out, "Rules v%d of %s, for %s.\n", rules.Version, rules.Project.Name, rules.Repo.DisplayName)
	// The caches go to .specpin/, which git must not see.
	if _, err := gitx.EnsureSpecpinExcluded(root); err != nil {
		return err
	}

	run := wire.CheckRun{
		PRNumber: env.Number, HeadSHA: env.Head, TargetBranch: env.Base, RunID: env.RunID, FullScan: *fullScan,
		Outcome: wire.OutcomeChecked, Findings: []wire.Finding{}, Notes: []wire.Note{}, SuggestedLinks: []wire.SuggestedLink{},
	}
	var reason error
	if *fullScan {
		reason = scan(out, root, s, rules, &run)
	} else {
		reason = checkPR(out, root, s, rules, &run)
	}
	if reason != nil {
		run.Outcome, run.Reason = wire.OutcomeCouldntCheck, reason.Error()
		run.Findings, run.Notes, run.SuggestedLinks = []wire.Finding{}, []wire.Note{}, []wire.SuggestedLink{}
	}
	if err := fit(&run); err != nil {
		return err
	}

	c, err = s.Client(ctx)
	if err != nil {
		return ciError(server, err)
	}
	sendCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ans, err := c.SendRun(sendCtx, s.RepoID, run)
	switch {
	case err != nil:
		return ciError(server, err)
	case reason != nil:
		return exitWith(api.ExitNoCheck, "%v", reason)
	case ans.Ignored == wire.IgnoredStaleHead:
		fmt.Fprintln(out, "This PR has a newer commit by now, so specpin uses that one's run instead.")
	case *fullScan:
		fmt.Fprintf(out, "Sent to specpin: %s. A developer adds them with specpin link --from-scan.\n", count(len(run.SuggestedLinks), "suggested link"))
	default:
		fmt.Fprintf(out, "Sent to specpin: %s, %s. See the specpin check on this PR.\n", count(len(run.Findings), "finding"), count(len(run.Notes), "note"))
	}
	return nil
}

// checkPR fills in run. An error means that nothing could be checked, and says
// why.
func checkPR(out io.Writer, root string, s *ci.Session, rules *remote.Copy, run *wire.CheckRun) error {
	if !gitx.CommitReachable(root, run.HeadSHA) {
		return fmt.Errorf("The PR's commit %s isn't in this checkout. Use actions/checkout with fetch-depth: 0.", shortSHA(run.HeadSHA))
	}
	fmt.Fprintf(out, "Fetching %s ... ", run.TargetBranch)
	t, err := gitx.ResolveTarget(root, "origin", run.TargetBranch, nil)
	if err != nil {
		fmt.Fprintln(out)
		return targetError(err, run.TargetBranch, "origin")
	}
	fmt.Fprintln(out, "done")
	run.TargetSHA = t.Commit
	c, err := prcheck.Compare(store.At(root), run.HeadSHA, t.Commit, t.Name)
	if err != nil {
		return err
	}
	c.Watch(rules)
	printCompared(out, c)

	server := ci.NewServer(s, c.Index())
	c.Workers = 4
	failures := map[string]int{}
	found, err := c.Check(rules, server.Judge, func(err error) { failures[err.Error()]++ })
	if err != nil {
		return err
	}
	if !server.NoKey() {
		for _, why := range sortedKeys(failures) {
			fmt.Fprintf(out, "specpin couldn't judge %s: %s.\n", count(failures[why], "change"), why)
		}
	}
	fns, err := c.Unlinked(rules, false)
	if err != nil {
		return err
	}
	links := suggest(out, server, rules, fns)
	found.Suggest(links)
	if server.NoKey() {
		fmt.Fprintln(out, noModelKey)
	}
	printFindings(out, found)
	printGaps(out, found)
	if len(links) > 0 {
		fmt.Fprintf(out, "CI suggests %s: %s. See the specpin comment on this PR.\n", count(len(links), "link"), someLinks(links))
	}
	run.Findings, run.Notes = found.Findings, found.Notes
	run.SuggestedLinks = append(run.SuggestedLinks, links...)
	return nil
}

// scan fills in run for a full scan: suggestions for every function that has
// no link.
func scan(out io.Writer, root string, s *ci.Session, rules *remote.Copy, run *wire.CheckRun) error {
	head, err := gitx.HeadCommit(root)
	if err != nil {
		return err
	}
	run.HeadSHA, run.TargetSHA = head, head
	c, err := prcheck.Compare(store.At(root), head, head, "HEAD")
	if err != nil {
		return err
	}
	fns, err := c.Unlinked(rules, true)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Scanning %s ...\n", count(len(fns), "function"))
	server := ci.NewServer(s, c.Index())
	links := suggest(out, server, rules, fns)
	if server.NoKey() {
		return errors.New("specpin couldn't suggest links. A project owner can add the model key in Settings > Model on the dashboard.")
	}
	fmt.Fprintf(out, "CI suggests %s.\n", count(len(links), "link"))
	run.SuggestedLinks = append(run.SuggestedLinks, links...)
	return nil
}

// suggest asks for links. One that fails is worth a line, not the check.
func suggest(out io.Writer, server *ci.Server, rules *remote.Copy, fns []prcheck.Function) []wire.SuggestedLink {
	modules := prcheck.ByModule(rules, fns)
	if len(modules) == 0 {
		return nil
	}
	links, err := server.Suggest(modules)
	if err != nil && !server.NoKey() {
		fmt.Fprintf(out, "specpin couldn't suggest links: %v.\n", err)
	}
	for i := range links {
		if r, ok := rules.Rule(links[i].RuleKey); ok {
			links[i].RuleVersion, links[i].Module = r.Version, r.Module
		}
	}
	return links
}

// fit keeps a run within what the server takes. Rules that nobody has built
// don't come from the PR, so they give way first, and a note says how many.
func fit(run *wire.CheckRun) error {
	over := len(run.Findings) - wire.MaxFindings
	if over <= 0 {
		return nil
	}
	total, dropped := len(run.Findings), 0
	for i := len(run.Findings) - 1; i >= 0 && dropped < over; i-- {
		if f := run.Findings[i]; f.Kind == wire.KindNotBuilt && !f.LostCode {
			run.Findings = append(run.Findings[:i], run.Findings[i+1:]...)
			dropped++
		}
	}
	if len(run.Findings) > wire.MaxFindings {
		return exitWith(api.ExitNoCheck, "This PR has %d findings; specpin takes %d at most. Split the PR.", total, wire.MaxFindings)
	}
	run.Notes = append(run.Notes, wire.Note{Text: fmt.Sprintf("%s without code aren't listed here", count(dropped, "more rule"))})
	return nil
}

// ciError says what stopped a run before it could be sent. It names no token.
// Nothing was checked then, so it always ends with 4, also when the server just
// can't be reached: 1 would look like a fault of the job.
func ciError(server string, err error) error {
	var ne *api.NetworkError
	switch {
	case errors.Is(err, ci.ErrNoIDToken), errors.Is(err, ci.ErrFork):
		return exitWith(api.ExitNoCheck, "%v", err)
	case errors.As(err, &ne):
		return exitWith(api.ExitNoCheck, "Can't reach %s, so nothing was checked. Run the job again.", server)
	case api.HasCode(err, api.CodeRepoNotConnected):
		return exitWith(api.ExitNoCheck, "This repo isn't in a specpin project yet. The project owner adds it at %s/projects (Repos > Add repo).", server)
	case api.HasCode(err, wire.CodeTooManyFindings):
		return exitWith(api.ExitNoCheck, "This PR has more findings than specpin takes. Split the PR.")
	case api.HasStatus(err, 401):
		return exitWith(api.ExitNoCheck, "%s didn't accept this job's GitHub token.", server)
	}
	return exitWith(api.ExitNoCheck, "%v", err)
}

func someLinks(links []wire.SuggestedLink) string {
	var out []string
	for _, l := range links {
		out = append(out, shortSymbolID(l.Symbol)+" → "+l.RuleKey)
	}
	return some(out)
}

// printCompared prints what the two commits differ in.
func printCompared(out io.Writer, c *prcheck.Comparison) {
	if c.Rules() == 0 {
		fmt.Fprintf(out, "The links and the linked code are the same as on %s.\n", c.TargetName)
		return
	}
	fmt.Fprintf(out, "Links: %d added, %d changed, %d only on %s\n", c.Count(linkfile.Added), c.Count(linkfile.Changed), c.Count(linkfile.OnlyOnTarget), c.TargetName)
	if n := len(c.CodeChanged); n > 0 {
		fmt.Fprintf(out, "Linked code changed: %s\n", count(n, "link"))
	}
	fmt.Fprintf(out, "Checking %s ...\n", count(c.Rules(), "rule"))
}

// targetError says why there is no target to compare with.
func targetError(err error, target, remoteName string) error {
	switch {
	case errors.Is(err, gitx.ErrTargetNotFound):
		return exitWith(api.ExitNoCheck, "Couldn't find %s: it isn't a branch on %s or a commit git knows.", target, remoteName)
	case errors.Is(err, gitx.ErrTargetNotFetched):
		return exitWith(api.ExitNoCheck, "Couldn't fetch %s from %s. Check your connection and access, then try again.", target, remoteName)
	}
	return err
}
