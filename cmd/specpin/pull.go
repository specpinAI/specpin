package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// pullResult is what pull --json prints.
type pullResult struct {
	Project      wire.ProjectRef `json:"project"`
	Repo         wire.RepoRef    `json:"repo"`
	From         int64           `json:"from_version"` // 0 on the first pull
	Version      int64           `json:"version"`
	Changed      bool            `json:"changed"`
	DryRun       bool            `json:"dry_run"`
	Filter       wire.Filter     `json:"filter"`
	New          []remote.Change `json:"new"`
	ChangedRules []remote.Change `json:"changed_rules"`
	Retired      []remote.Change `json:"retired"`
	Saved        int             `json:"saved"`
	LinksToCheck int             `json:"links_to_check"`
	Approvals    int             `json:"approvals"`
}

// cmdPull replaces the local copy of this repo's approved rules with the
// latest. There is no separate fetch: nothing is edited locally, so there is
// nothing to merge.
func cmdPull(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	dry := fs.Bool("dry-run", false, "show what would change without writing anything")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("pull takes no positional arguments")
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	pf, warnings, err := projectfile.Read(root)
	if errors.Is(err, projectfile.ErrNotConnected) {
		return exitWith(api.ExitOther, "This repo isn't connected. Run specpin connect.")
	}
	if err != nil {
		return exitWith(api.ExitOther, "%v", err)
	}
	printWarnings(errOut, warnings)

	old, err := remote.Load(root)
	if err != nil && !errors.Is(err, store.ErrNoRules) {
		printWarnings(errOut, []string{"the copy of the rules here is damaged, so this pull replaces it."})
	}
	if old != nil && old.Repo.ID != pf.Repo {
		old = nil // specpin.yaml names another repo now: start over
	}
	projectName, since := pf.ProjectName, int64(0)
	if old != nil {
		projectName, since = old.Project.Name, old.Version
	}

	s, err := newSession()
	if err != nil {
		return err
	}
	ctx, cancel := callCtx()
	defer cancel()
	res, err := s.client.Rules(ctx, pf.Repo, since)
	if err != nil {
		return s.pullError(ctx, err, projectName, old)
	}
	if !res.Changed && (old == nil || res.Version != old.Version) {
		return exitWith(api.ExitOther, "%s gave an answer that doesn't fit the question. Try specpin pull again.", s.host())
	}

	st := store.At(root)
	nu := old
	if res.Changed {
		nu = remote.FromResponse(res, s.email, now())
	}
	ch := remote.Diff(old, nu)
	links, err := remote.LoadLinks(st, nu)
	if err != nil {
		return err
	}
	approved, err := approvedNow(root, nu, links.All)
	if err != nil {
		return err
	}
	remote.Mark(links.All, nu, approved)
	if res.Changed {
		remote.CarryPrevious(old, nu, func(key string, v int) bool {
			for _, l := range links.All {
				if l.RuleKey == key && l.RuleVersion == v && l.State == store.LinkNeedsRecheck {
					return true
				}
			}
			return false
		})
	}
	toCheck := 0
	for _, l := range links.All {
		if l.State != store.LinkCurrent {
			toCheck++
		}
	}
	var saved linkfile.Saved
	if !*dry {
		// .specpin/ must be out of git before the first file is in it.
		if _, err := gitx.EnsureSpecpinExcluded(root); err != nil {
			return err
		}
		nu.CheckedAt = now().UTC()
		if err := remote.Save(root, nu); err != nil {
			return err
		}
		if err := remote.Sync(st, nu); err != nil {
			return err
		}
		if saved, err = links.Save(st, nu); err != nil {
			return err
		}
	}

	if *asJSON {
		return printJSON(out, pullResult{
			Project: nu.Project, Repo: nu.Repo, From: since, Version: nu.Version, Changed: res.Changed, DryRun: *dry, Filter: nu.Filter,
			New: ch.New, ChangedRules: ch.Changed, Retired: ch.Retired, Saved: len(nu.Rules), LinksToCheck: toCheck, Approvals: len(nu.Approvals),
		})
	}
	if !res.Changed {
		fmt.Fprintf(out, "Rules v%d, already current.\n", nu.Version)
		printNotes(out, saved.Notes)
		return nil
	}
	warnIfNoRemoteMatches(root, nu.Repo, errOut)
	total := fmt.Sprintf("%s saved.", count(len(nu.Rules), "rule"))
	if *dry {
		total = fmt.Sprintf("%s would be saved. This was a dry run, so nothing was written.", count(len(nu.Rules), "rule"))
	}
	if old == nil {
		fmt.Fprintf(out, "Project %s - repo %s\n", nu.Project.Name, nu.Repo.DisplayName)
		fmt.Fprintf(out, "Rules v%d (new copy). %s\n", nu.Version, describeFilter(nu.Filter))
		fmt.Fprintf(out, "  %s\n", total)
	} else {
		fmt.Fprintf(out, "Rules v%d -> v%d.\n", old.Version, nu.Version)
		printPullChanges(out, ch)
		if !reflect.DeepEqual(old.Filter, nu.Filter) {
			fmt.Fprintln(out, describeFilter(nu.Filter))
		}
		fmt.Fprintln(out, total)
	}
	if nu.Filter.Untagged {
		fmt.Fprintln(out, "This repo isn't tied to modules yet, so it gets every module's rules. The project owner can tag it on the dashboard (Repos).")
	}
	if n := len(nu.Approvals); n > 0 {
		fmt.Fprintf(out, "%s from the dashboard.\n", count(n, "approval"))
	}
	if toCheck > 0 {
		verb := "point"
		if toCheck == 1 {
			verb = "points"
		}
		fmt.Fprintf(out, "%d of your links %s at changed or retired rules. Run specpin verify.\n", toCheck, verb)
	}
	printNotes(out, saved.Notes)
	if old == nil {
		fmt.Fprintln(out, "Next: specpin verify")
	}
	return nil
}

// approvedNow tells which links an owner approved with the code as it is. The
// code is only read when there is an approval.
func approvedNow(root string, c *remote.Copy, links []remote.Link) (func(remote.Link) bool, error) {
	if len(c.Approvals) == 0 {
		return nil, nil
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		return nil, err
	}
	return drift.ApprovedLinks(ix, c, links), nil
}

// printPullChanges prints one line per rule: its key and the start of its
// text.
func printPullChanges(out io.Writer, ch remote.Changes) {
	width := 0
	for _, cs := range [][]remote.Change{ch.New, ch.Changed, ch.Retired} {
		for _, c := range cs {
			width = max(width, len(c.Key))
		}
	}
	for _, c := range ch.New {
		fmt.Fprintf(out, "  new      %-*s  %s\n", width, c.Key, short(c.Text, 60))
	}
	for _, c := range ch.Changed {
		fmt.Fprintf(out, "  changed  %-*s  %s\n", width, c.Key, short(c.Text, 60))
	}
	for _, c := range ch.Retired {
		fmt.Fprintf(out, "  retired  %s\n", c.Key)
	}
	if ch.Moved > 0 {
		fmt.Fprintf(out, "  %s changed module, roles or contract flag, not wording.\n", count(ch.Moved, "rule"))
	}
}

// pullError is serverError for a repo that is already connected, where the
// project's name and the rules already here change what is worth saying.
func (s *session) pullError(ctx context.Context, err error, projectName string, local *remote.Copy) error {
	var ne *api.NetworkError
	switch {
	case errors.As(err, &ne) && local != nil:
		return exitWith(api.ExitOther, "Can't reach %s. Your rules are v%d from %s; verify will use them.", s.host(), local.Version, ago(local.PulledAt))
	case api.HasCode(err, api.CodeNotAMember) && local != nil:
		return exitWith(api.ExitNoCheck, "You're no longer a member of %s. Ask its owner if this is a mistake.", projectName)
	case api.HasCode(err, api.CodeRepoNotConnected) && projectName != "":
		return exitWith(api.ExitNoCheck, "This repo was removed from %s on the dashboard. Ask the owner, or delete specpin.yaml.", projectName)
	}
	return s.serverError(ctx, err)
}

// describeFilter says which rules the server picked for this repo.
func describeFilter(f wire.Filter) string {
	if f.Mode == wire.FilterAll {
		return "All rules: the project has no modules yet."
	}
	as := ""
	if f.Role != "" {
		as = " as " + f.Role
	}
	switch {
	case f.AllModules || f.Untagged:
		return fmt.Sprintf("Strict: all modules%s, plus contract rules.", as)
	case len(f.Modules) == 0:
		return "Strict: project-wide rules only, because this repo serves no active module."
	case f.ContractRules == 0:
		return fmt.Sprintf("Strict: %s%s.", strings.Join(f.Modules, ", "), as)
	}
	return fmt.Sprintf("Strict: %s%s, plus %s.", strings.Join(f.Modules, ", "), as, count(f.ContractRules, "contract rule"))
}

// warnIfNoRemoteMatches says so when no remote here is the repo the server
// names: a copied folder, say. It never blocks, because membership is the
// gate, and pull has to work in a member's fork.
func warnIfNoRemoteMatches(root string, repo wire.RepoRef, errOut io.Writer) {
	remotes, err := gitx.Remotes(root)
	if err != nil {
		return
	}
	for _, r := range remotes {
		if r.Key == strings.ToLower(repo.Host+"/"+repo.DisplayName) {
			return
		}
	}
	printWarnings(errOut, []string{fmt.Sprintf("specpin.yaml points to %s but no remote here does. Is this a copy?", repo.DisplayName)})
}

func ago(t time.Time) string {
	switch d := now().Sub(t); {
	case d < 2*time.Minute:
		return "just now"
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// short cuts text to n characters for a one-line listing.
func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-3])) + "..."
}
