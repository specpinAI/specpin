package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/wire"
)

// maxRemotes is how many remotes the server looks up in one call.
const maxRemotes = 10

// connectResult is what connect --json prints.
type connectResult struct {
	Connected bool       `json:"connected"`
	Changed   bool       `json:"changed"`
	Match     wire.Match `json:"match"`
}

// cmdConnect ties this repo to its specpin project: it reads the remotes,
// asks the server which project the repo is in (as this person sees it),
// writes specpin.yaml and keeps .specpin/ out of git, apart from the links. It never adds the repo
// to a project: an owner does that on the dashboard.
func cmdConnect(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	only := fs.String("remote", "", "use only this remote (when two remotes belong to different projects)")
	force := fs.Bool("force", false, "replace a specpin.yaml that is broken or points to another repo")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("connect takes no positional arguments")
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	remotes, err := gitx.Remotes(root)
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return exitWith(api.ExitOther, "This repo has no remote. Push it to GitHub or add a remote first.")
	}
	if *only != "" {
		var keep []gitx.Remote
		for _, r := range remotes {
			if r.Name == *only {
				keep = append(keep, r)
			}
		}
		if len(keep) == 0 {
			return usageError(fmt.Sprintf("there's no remote called %q here", *only))
		}
		remotes = keep
	}

	existing, warnings, err := projectfile.Read(root)
	if err != nil && !errors.Is(err, projectfile.ErrNotConnected) && !*force {
		return exitWith(api.ExitOther, "%v", err)
	}
	printWarnings(errOut, warnings)

	s, err := newSession()
	if err != nil {
		return err
	}
	req := wire.ResolveRequest{}
	for _, r := range remotes {
		if r.Key == "" || len(req.Remotes) == maxRemotes {
			continue // a local path: nothing the server could know
		}
		req.Remotes = append(req.Remotes, wire.Remote{Name: r.Name, URL: r.Key})
		if !*asJSON {
			fmt.Fprintf(out, "Looking up %s -> %s\n", r.Name, r.Key)
		}
	}
	if len(req.Remotes) == 0 {
		return exitWith(api.ExitOther, "None of this repo's remotes has an address specpin can look up. A folder on this computer doesn't count.")
	}
	if req.RootCommit, err = gitx.RootCommit(root); err != nil {
		return err
	}

	ctx, cancel := callCtx()
	defer cancel()
	res, err := s.client.Resolve(ctx, req)
	if err != nil {
		return s.serverError(ctx, err)
	}
	m, err := s.oneMatch(res)
	if err != nil {
		return err
	}
	if m == nil {
		for _, u := range res.Unmatched {
			if u.Reason == wire.ReasonNotMember {
				return s.notAMember(ctx)
			}
		}
		return s.notConnected()
	}

	changed := existing == nil || existing.Repo != strings.ToLower(m.Repo.ID)
	if changed {
		if existing != nil && !*force {
			return exitWith(api.ExitUsage, "specpin.yaml points to another repo. Use --force to replace it.")
		}
		if err := projectfile.Write(root, projectfile.File{
			Project:      m.Project.ID,
			ProjectName:  m.Project.Name,
			Repo:         m.Repo.ID,
			GitHubRepoID: m.Repo.GitHubRepoID,
		}); err != nil {
			return err
		}
	}
	if _, err := gitx.EnsureSpecpinExcluded(root); err != nil {
		return err
	}
	attribute, err := gitx.EnsureAttribute(root, linkfile.Attribute)
	if err != nil {
		return err
	}
	if m.Warning == wire.WarningDifferentRoot {
		printWarnings(errOut, []string{fmt.Sprintf("this looks like a different repository from the one first connected as %s: its first commit isn't the same. Check with the project's owner.", m.Repo.DisplayName)})
	}
	if *asJSON {
		return printJSON(out, connectResult{Connected: true, Changed: changed, Match: *m})
	}
	if !changed {
		if attribute {
			fmt.Fprintf(out, "Already connected to %s. Added a line to .gitattributes, so GitHub folds link changes in pull requests. Commit it:\n", m.Project.Name)
			fmt.Fprintln(out, `  git add .gitattributes && git commit -m "Fold specpin links"`)
			return nil
		}
		fmt.Fprintf(out, "Already connected to %s. Nothing to do.\n", m.Project.Name)
		return nil
	}
	fmt.Fprintf(out, "Connected: project %s, repo %s.\n", m.Project.Name, m.Repo.DisplayName)
	fmt.Fprintf(out, "You are: %s.\n", m.Role)
	if attribute {
		fmt.Fprintln(out, "Wrote specpin.yaml, and a line in .gitattributes so GitHub folds link changes in pull requests. Commit both so teammates and CI find the project:")
	} else {
		fmt.Fprintln(out, "Wrote specpin.yaml. Commit it so teammates and CI find the project:")
	}
	fmt.Fprintln(out, `  git add specpin.yaml .gitattributes && git commit -m "Connect specpin"`)
	fmt.Fprintln(out, "Next: specpin pull")
	return nil
}

// oneMatch picks the repo to connect to: nil when nothing matched, and an
// error only when two remotes belong to different specpin repos. Two remotes
// for one repo are one match.
func (s *session) oneMatch(res *wire.ResolveResponse) (*wire.Match, error) {
	byRepo := map[string]wire.Match{}
	for _, m := range res.Matches {
		if _, seen := byRepo[m.Repo.ID]; !seen {
			byRepo[m.Repo.ID] = m
		}
	}
	var names []string
	for _, m := range byRepo {
		names = append(names, m.Remote)
	}
	if len(names) > 1 {
		sort.Strings(names)
		return nil, exitWith(api.ExitUsage, "%s belong to different specpin repos. Run specpin connect --remote <name>.", strings.Join(names, " and "))
	}
	for _, m := range byRepo {
		return &m, nil
	}
	return nil, nil
}

func printWarnings(errOut io.Writer, warnings []string) {
	for _, w := range warnings {
		fmt.Fprintln(errOut, "Warning:", w)
	}
}
