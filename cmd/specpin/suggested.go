package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// linkSuggested is `specpin link --from-pr` and `--from-scan`: it shows the
// links CI suggests and, after a yes, writes them into the committed files. CI
// itself never writes to the repo. pr is 0 for the last full scan.
func linkSuggested(st *store.Store, pr int, yes bool, in io.Reader, out io.Writer) error {
	if !st.Connected() {
		return exitWith(api.ExitUsage, "CI's links are for a repo that is connected to a project. Run specpin connect.")
	}
	pf, _, err := projectfile.Read(st.Root)
	if err != nil {
		return err
	}
	s, err := newSession()
	if err != nil {
		return err
	}
	ctx, cancel := callCtx()
	defer cancel()
	var res *wire.SuggestedLinks
	if pr > 0 {
		res, err = s.client.SuggestedLinks(ctx, pf.Repo, pr)
	} else {
		res, err = s.client.ScanSuggestions(ctx, pf.Repo)
	}
	from := fmt.Sprintf("PR #%d", pr)
	if pr == 0 {
		from = "the full scan"
	}
	if api.HasStatus(err, 404) && !api.HasCode(err, api.CodeRepoNotConnected) {
		return exitWith(api.ExitNoCheck, "specpin has no run of %s yet.", from)
	}
	if err != nil {
		return s.serverError(ctx, err)
	}
	found, err := link.NewSuggestions(st, res.Links)
	if err != nil {
		return err
	}
	for _, why := range found.Skipped {
		fmt.Fprintln(out, "Left out:", why)
	}
	if len(found.New) == 0 {
		fmt.Fprintf(out, "No links to add from %s.\n", from)
		return nil
	}
	fmt.Fprintf(out, "CI suggests, from %s:\n", from)
	for _, l := range found.New {
		fmt.Fprintf(out, "  %-8s %s (%s)\n", l.RuleKey, shortSymbolID(l.Symbol), l.File)
		if l.Why != "" {
			fmt.Fprintf(out, "           %s\n", l.Why)
		}
	}
	if !yes {
		fmt.Fprintf(out, "Add %s from CI to .specpin/links? [y/N] ", count(len(found.New), "link"))
		line, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(out, "Nothing was added.")
			return nil
		}
	}
	saved, err := found.Add()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Added %s.\n", count(len(found.New), "link"))
	printNotes(out, saved.Notes)
	return nil
}
