package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"specpin.dev/specpin/internal/agent"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

func cmdVerify(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	var wantDocs repeatedFlag
	fs.Var(&wantDocs, "doc", "only check this doc (repeatable)")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	quiet := fs.Bool("quiet", false, "print only the summary line")
	explain := fs.Bool("explain", false, "ask the agent whether each change still matches, one at a time")
	parallel := fs.Int("parallel", 1, fmt.Sprintf("with --explain, ask about this many requirements at once (max %d)", drift.MaxExplainParallel))
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for the agent, per requirement")
	failOn := fs.String("fail-on", "attention", `when to exit non-zero: "attention" (any partial, not-implemented, changed, moved, missing, stale or omitted finding -- the default) or "changed" (only actual drift since linking: changed, moved, missing, stale or omitted, ignoring a baseline's own pre-existing partial/not-implemented requirements)`)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("verify takes no positional arguments; use --doc to filter")
	}
	if *failOn != "attention" && *failOn != "changed" {
		return usageError(fmt.Sprintf(`--fail-on must be "attention" or "changed", got %q`, *failOn))
	}
	st, err := open()
	if err != nil {
		return err
	}
	if len(wantDocs) > 0 && st.Connected() {
		return usageError("this repo checks the rules it pulled from the dashboard, so there is no --doc to pick")
	}
	for _, name := range wantDocs {
		if _, err := st.Doc(name); err != nil {
			return err
		}
	}

	rep, err := drift.Verify(st, st.Root)
	if err != nil {
		return err
	}
	rep.GeneratedAt = now().UTC()
	rep.Commit = gitx.Head(st.Root)
	if rep.Dirty, err = gitx.Dirty(st.Root); err != nil {
		return err
	}
	if len(wantDocs) > 0 {
		rep.Docs = filterDocs(rep.Docs, wantDocs)
		rep.Summary = drift.Summarize(rep.Docs)
	}

	if *explain {
		cfg, err := st.Config()
		if err != nil {
			return err
		}
		respond := func(prompt string) (string, error) {
			return agent.Run(context.Background(), cfg.Agent.Command, prompt, *timeout)
		}
		// A cached explanation never calls the agent at all, so this
		// can't promise a live call is about to happen -- only that
		// this requirement's explanation is being checked, one way or
		// another. Guarded by a mutex: with --parallel > 1, several
		// requirements can reach this at once, and errOut (os.Stderr,
		// or a buffer in a test) is not safe for concurrent writes on
		// its own.
		var progressMu sync.Mutex
		progress := func(doc, reqID string) {
			progressMu.Lock()
			defer progressMu.Unlock()
			fmt.Fprintf(errOut, "Checking %s %s...\n", doc, reqID)
		}
		if err := drift.ExplainReport(st, st.Root, rep, respond, cfg.Agent.Name, now(), *parallel, progress); err != nil {
			return err
		}
	}

	if err := st.WriteCache("last-verify.json", rep); err != nil {
		return err
	}

	switch {
	case *asJSON:
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(b))
	case *quiet:
		fmt.Fprintln(out, summaryLine(rep.Summary))
	case rep.Rules != nil:
		printVerifyPulled(out, rep)
	default:
		printVerifyHuman(out, rep)
	}

	needsAttention := rep.NeedsAttention()
	if *failOn == "changed" {
		needsAttention = rep.DriftOnly()
	}
	if needsAttention {
		return errNeedsAttention
	}
	return nil
}

func cmdAck(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ack", flag.ContinueOnError)
	note := fs.String("note", "", "say why this change is fine; required when the last explanation said it drifted")
	dirty := fs.Bool("dirty", false, "ack even though the work tree has uncommitted changes")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 2)
	if len(pos) != 2 {
		return usageError("ack takes a doc name and a requirement ID")
	}
	st, err := open()
	if err != nil {
		return err
	}
	ls, err := drift.Ack(st, pos[0], pos[1], *note, *dirty, now())
	if err != nil {
		return err
	}
	if st.Connected() {
		fmt.Fprintf(out, "%s is acked.\n", pos[1])
		printNotes(out, ls.Notes)
		return nil
	}
	fmt.Fprintf(out, "%s's %s is acked. Link set l%d is now approved.\n", pos[0], pos[1], ls.K)
	return nil
}

func cmdFix(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("fix", flag.ContinueOnError)
	note := fs.String("note", "", "say what needs to change")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 2)
	if len(pos) != 2 {
		return usageError("fix takes a doc name and a requirement ID")
	}
	st, err := open()
	if err != nil {
		return err
	}
	if err := drift.Fix(st, pos[0], pos[1], *note, now()); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s's %s is flagged to fix in the code. It will show in `specpin verify` until it's acked or the code reverts.\n", pos[0], pos[1])
	return nil
}

func cmdHook(args []string, out io.Writer) error {
	if len(args) == 0 {
		return usageError("hook requires a subcommand: install, uninstall")
	}
	st, err := open()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("hook install", flag.ContinueOnError)
		block := fs.Bool("block", false, "fail the push when verify finds something changed, moved, missing or stale")
		force := fs.Bool("force", false, "overwrite a pre-push hook SpecPin did not write")
		if _, err := parse(fs, args[1:]); err != nil {
			return err
		}
		if err := gitx.InstallHook(st.Root, *block, *force); err != nil {
			return err
		}
		mode := "warn-only"
		if *block {
			mode = "blocking"
		}
		fmt.Fprintf(out, "Pre-push hook installed (%s): runs `specpin verify --quiet` before every push.\n", mode)
		return nil
	case "uninstall":
		fs := flag.NewFlagSet("hook uninstall", flag.ContinueOnError)
		if _, err := parse(fs, args[1:]); err != nil {
			return err
		}
		if err := gitx.UninstallHook(st.Root); err != nil {
			return err
		}
		fmt.Fprintln(out, "Pre-push hook removed.")
		return nil
	}
	return usageError(fmt.Sprintf("unknown hook subcommand %q", args[0]))
}

func filterDocs(docs []drift.DocReport, want []string) []drift.DocReport {
	wantSet := map[string]bool{}
	for _, w := range want {
		wantSet[w] = true
	}
	var out []drift.DocReport
	for _, d := range docs {
		if wantSet[d.Doc] {
			out = append(out, d)
		}
	}
	return out
}

// docEntry is one doc worth mentioning in the human report: either it
// has never been linked at all, or at least one requirement needs
// attention (anything but ok or not_applicable).
type docEntry struct {
	doc         drift.DocReport
	neverLinked bool
	worst       int
}

func printVerifyHuman(out io.Writer, rep *drift.Report) {
	var entries []docEntry
	for _, d := range rep.Docs {
		if d.LinkSet == 0 {
			if len(d.Requirements) > 0 {
				entries = append(entries, docEntry{doc: d, neverLinked: true, worst: drift.ReqRank[drift.ReqUnlinked]})
			}
			continue
		}
		worst := -1
		for _, r := range d.Requirements {
			if r.State == drift.ReqOK || r.State == drift.ReqNotApplicable {
				continue
			}
			if rank := drift.ReqRank[r.State]; rank > worst {
				worst = rank
			}
		}
		if len(d.Omitted) > 0 {
			// Omitted findings aren't a requirement state at all (new
			// code nothing describes, not a requirement drifting from
			// what it once linked), so there's no drift.ReqRank entry
			// for them -- ranked alongside ReqChanged, a real,
			// actionable signal, not a cosmetic one.
			if rank := drift.ReqRank[drift.ReqChanged]; rank > worst {
				worst = rank
			}
		}
		if worst >= 0 {
			entries = append(entries, docEntry{doc: d, worst: worst})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].worst > entries[j].worst })

	for _, e := range entries {
		fmt.Fprintf(out, "%s (v%d)\n", e.doc.Title, e.doc.Baseline)
		if e.neverLinked {
			fmt.Fprintf(out, "  Not linked yet. Run `specpin link %s` to map %s to code.\n", e.doc.Doc, reqCountPhrase(len(e.doc.Requirements)))
			fmt.Fprintln(out)
			continue
		}
		if e.doc.BlameUnavailable != "" {
			fmt.Fprintf(out, "  %s\n", e.doc.BlameUnavailable)
		}
		printDocRequirements(out, e.doc)
		printOmitted(out, e.doc.Omitted)
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out, summaryLine(rep.Summary))
}

// omittedGroupThreshold is the most individual symbols from one file
// printOmitted will list before collapsing the rest of that file's
// own into one summary line. Chosen small and deliberately: a
// handful of new symbols in one file is almost always a meaningful
// finding worth seeing in full, while dozens (a generated file, or
// one added wholesale) is noise that buried whatever smaller, more
// likely load-bearing findings sat alongside it in the same list -- a
// real field-testing find.
const omittedGroupThreshold = 3

// printOmitted lists new exported code that nothing in the whole
// spec acknowledges -- a different kind of finding than a
// requirement drifting, so printed as its own block, not mixed into
// printDocRequirements' per-requirement lines.
//
// Grouped by file once a single file contributes more than
// omittedGroupThreshold of them, one collapsed line instead of one
// per symbol; a file with few stays listed in full, same as before.
func printOmitted(out io.Writer, omitted []drift.OmittedSymbol) {
	if len(omitted) == 0 {
		return
	}
	noun := "symbol is"
	if len(omitted) > 1 {
		noun = "symbols are"
	}
	fmt.Fprintf(out, "  %d %s new since this doc's baseline and not covered by any approved link:\n", len(omitted), noun)

	byFile := map[string][]drift.OmittedSymbol{}
	var files []string
	for _, o := range omitted {
		if _, ok := byFile[o.File]; !ok {
			files = append(files, o.File)
		}
		byFile[o.File] = append(byFile[o.File], o)
	}
	for _, f := range files {
		group := byFile[f]
		if len(group) <= omittedGroupThreshold {
			for _, o := range group {
				if o.PossibleNonGoal != "" {
					fmt.Fprintf(out, "      %s:%d-%d %s (may violate non-goal %s)\n", o.File, o.Lines[0], o.Lines[1], o.ID, o.PossibleNonGoal)
					continue
				}
				fmt.Fprintf(out, "      %s:%d-%d %s\n", o.File, o.Lines[0], o.Lines[1], o.ID)
			}
			continue
		}
		lo, hi := group[0].Lines[0], group[0].Lines[1]
		for _, o := range group[1:] {
			if o.Lines[0] < lo {
				lo = o.Lines[0]
			}
			if o.Lines[1] > hi {
				hi = o.Lines[1]
			}
		}
		fmt.Fprintf(out, "      %s:%d-%d %d symbols (%s, ...)\n", f, lo, hi, len(group), group[0].ID)
	}
}

// printVerifyPulled is printVerifyHuman for a connected repo: which rules it
// checked, what each module needs, and apart from that the links whose rule
// changed, which are neither drift nor passing.
func printVerifyPulled(out io.Writer, rep *drift.Report) {
	r := rep.Rules
	fmt.Fprintf(out, "Rules v%d, pulled %s.", r.Version, ago(r.PulledAt))
	if r.Release != "" {
		fmt.Fprintf(out, " On %s.", r.Release)
	}
	fmt.Fprintln(out)
	if now().Sub(r.CheckedAt) > remote.StaleAfter {
		fmt.Fprintf(out, "Rules last checked %s. Run specpin pull.\n", ago(r.CheckedAt))
	}
	fmt.Fprintln(out)

	total := 0
	for _, d := range rep.Docs {
		total += len(d.Requirements)
		if d.LinkSet == 0 && len(d.Requirements) > 0 {
			fmt.Fprintf(out, "Not linked yet. Run specpin link to map %s to code.\n\n", count(len(d.Requirements), "rule"))
			continue
		}
		if d.BlameUnavailable != "" {
			fmt.Fprintf(out, "%s\n\n", d.BlameUnavailable)
		}
		byModule := map[string][]drift.ReqReport{}
		var modules []string
		for _, r := range d.Requirements {
			if !needsLine(r.State) {
				continue
			}
			if _, seen := byModule[r.Module]; !seen {
				modules = append(modules, r.Module)
			}
			byModule[r.Module] = append(byModule[r.Module], r)
		}
		sort.Slice(modules, func(i, j int) bool { return remote.LessModule(modules[i], modules[j]) })
		for _, m := range modules {
			fmt.Fprintln(out, remote.ModuleTitle(m))
			printRequirements(out, d.Doc, byModule[m], r.Release)
			fmt.Fprintln(out)
		}
		if len(d.Omitted) > 0 {
			printOmitted(out, d.Omitted)
			fmt.Fprintln(out)
		}
		printLinksToCheck(out, d.LinksToCheck)
	}
	if total == 0 {
		fmt.Fprintln(out, "The project has no rules for this repo yet. Approve some on the dashboard, then run specpin pull.")
		return
	}
	fmt.Fprintln(out, summaryLine(rep.Summary))
}

// printLinksToCheck prints the links whose rule changed or was retired, one
// block per rule.
func printLinksToCheck(out io.Writer, links []drift.LinkToCheck) {
	for _, part := range []struct{ state, title string }{
		{store.LinkNeedsRecheck, "Needs recheck (the rule changed since the link was made):"},
		{store.LinkOrphaned, "Orphaned (the rule was retired, or this repo doesn't get it any more):"},
		{store.LinkNotPulled, "Not pulled (linked against newer rules than the ones here). Run specpin pull:"},
	} {
		printed := false
		for i, l := range links {
			if l.State != part.state {
				continue
			}
			if !printed {
				fmt.Fprintln(out, part.title)
				printed = true
			}
			versions := ""
			if part.state == store.LinkNeedsRecheck && l.From > 0 {
				versions = fmt.Sprintf("  v%d -> v%d", l.From, l.To)
				if l.From == l.To {
					versions = "  (it was retired for a while)"
				}
			}
			fmt.Fprintf(out, "  %s%s  %s\n", l.Req, versions, linkName(l.Symbol))
			if i+1 < len(links) && links[i+1].Req == l.Req {
				continue // the wording and the command come once, after the last one
			}
			if part.state == store.LinkNotPulled {
				continue
			}
			if part.state == store.LinkOrphaned {
				fmt.Fprintf(out, "        Run specpin recheck %s --unlink.\n", l.Req)
				continue
			}
			if l.Was != "" {
				fmt.Fprintf(out, "        was: %s\n", l.Was)
			}
			fmt.Fprintf(out, "        now: %s\n        Run specpin recheck %s.\n", l.Now, l.Req)
		}
		if printed {
			fmt.Fprintln(out)
		}
	}
}

// needsLine reports whether a requirement in this state gets a line of its
// own. ReqNeedsRecheck doesn't, because its links are listed apart.
func needsLine(s drift.ReqState) bool {
	return s != drift.ReqOK && s != drift.ReqNotApplicable && s != drift.ReqNeedsRecheck
}

func printDocRequirements(out io.Writer, d drift.DocReport) {
	printRequirements(out, d.Doc, d.Requirements, "")
}

// printRequirements prints every one of all that needs a line, worst first.
// release is the release branch checked out, if it is one.
func printRequirements(out io.Writer, doc string, all []drift.ReqReport, release string) {
	reqs := make([]drift.ReqReport, 0, len(all))
	for _, r := range all {
		if needsLine(r.State) {
			reqs = append(reqs, r)
		}
	}
	sort.SliceStable(reqs, func(i, j int) bool {
		if drift.ReqRank[reqs[i].State] != drift.ReqRank[reqs[j].State] {
			return drift.ReqRank[reqs[i].State] > drift.ReqRank[reqs[j].State]
		}
		return reqs[i].ID < reqs[j].ID
	})

	grouped := groupedParseErrors(reqs)
	for _, pe := range sortedKeys(grouped) {
		fmt.Fprintf(out, "  %d requirement(s) affected by: %s\n", len(grouped[pe]), pe)
	}

	for _, r := range reqs {
		if r.State == drift.ReqSkipped {
			fmt.Fprintf(out, "  %s skipped for %s: %s\n", r.ID, release, r.Text)
			continue
		}
		fmt.Fprintf(out, "  %s %s: %s\n", r.ID, r.State, reqDetail(doc, r))
		if r.WaitingOnOwner {
			fmt.Fprintf(out, "      waiting on the owner: backport it to %s, or skip it\n", release)
		}
		for _, s := range r.Symbols {
			if s.State == drift.SymOK {
				continue
			}
			if s.ParseError != "" && grouped[s.ParseError] != nil {
				continue // already summarized in the one grouped line above
			}
			fmt.Fprintf(out, "      %s\n", symbolDetail(s))
		}
		if (r.State == drift.ReqPartial || r.State == drift.ReqNotImplemented) && r.How != "" {
			fmt.Fprintf(out, "      %s\n", r.How)
		}
		if r.RelinkHint {
			// Not `--only changed`: a not_implemented requirement's own
			// text never changed (that's why it needs this hint in the
			// first place), so --only changed would filter it out and
			// link nothing -- found by actually running the suggested
			// command against a real failed case, not by reading the
			// code (a second gin field-test round).
			fmt.Fprintf(out, "      code near this changed since it was linked; run `specpin relink %s %s` to check if it's done now\n", doc, r.ID)
		}
		if e := r.Explanation; e != nil {
			cached := ""
			if e.Cached {
				cached = " (cached)"
			}
			fmt.Fprintf(out, "      %s%s: %s\n", e.Verdict, cached, e.Why)
		}
		if r.FixRequestedAt != nil {
			fmt.Fprintf(out, "      fix requested on %s\n", r.FixRequestedAt.Local().Format("2 Jan 2006"))
		}
	}
}

// groupedParseErrors returns, keyed by the exact parse-error text,
// every requirement ID that has at least one symbol reporting it --
// but only for an error shared by more than one requirement. A build
// broken in one file can leave every requirement linked anywhere in
// it reporting the identical message; printing that once, naming how
// many requirements it affects, reads far better than repeating the
// same line per requirement.
func groupedParseErrors(reqs []drift.ReqReport) map[string][]string {
	byError := map[string][]string{}
	for _, r := range reqs {
		seen := map[string]bool{}
		for _, s := range r.Symbols {
			if s.ParseError != "" && !seen[s.ParseError] {
				seen[s.ParseError] = true
				byError[s.ParseError] = append(byError[s.ParseError], r.ID)
			}
		}
	}
	for pe, ids := range byError {
		if len(ids) < 2 {
			delete(byError, pe)
		}
	}
	return byError
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// reqDetail is the one-line description after "ID state:" -- the
// requirement's own text for a code-level drift, or a fixed
// explanation plus the next command for a doc-level one.
func reqDetail(doc string, r drift.ReqReport) string {
	switch r.State {
	case drift.ReqStale:
		return fmt.Sprintf("the doc changed this requirement after it was linked. Run `specpin link %s --only changed`.", doc)
	case drift.ReqUnlinked:
		return fmt.Sprintf("nothing links to this requirement yet. Run `specpin link %s --only changed`.", doc)
	default:
		return r.Text
	}
}

func symbolDetail(s drift.SymbolReport) string {
	if s.ParseError != "" {
		return s.ParseError + " -- shown as missing because this file doesn't parse right now, not because the symbol was deleted"
	}
	loc := s.ID
	switch {
	case s.SubLines != nil:
		loc = fmt.Sprintf("%s:%d-%d %s", s.File, s.SubLines[0], s.SubLines[1], symbolTail(s.ID))
	case s.File != "":
		loc = fmt.Sprintf("%s:%d %s", s.File, s.Lines[0], symbolTail(s.ID))
	}
	refNote := ""
	if len(s.ChangedRefs) > 0 {
		// The symbol's own text is unchanged; name what it reads that
		// actually drifted, so this never reads as an unexplained
		// "changed" on code that looks untouched.
		names := make([]string, len(s.ChangedRefs))
		for i, id := range s.ChangedRefs {
			names[i] = symbolTail(id)
		}
		refNote = fmt.Sprintf(" (%s changed, not %s itself)", strings.Join(names, ", "), symbolTail(s.ID))
	}
	if len(s.Commits) == 0 {
		return fmt.Sprintf("%s, %s%s", loc, s.State, refNote)
	}
	c := s.Commits[0]
	if c.SHA == "" {
		return fmt.Sprintf("%s, %s%s: uncommitted changes", loc, s.State, refNote)
	}
	suffix := ""
	if len(s.Commits) > 1 {
		suffix = fmt.Sprintf(" (+%d earlier commit(s))", len(s.Commits)-1)
	}
	return fmt.Sprintf("%s, %s%s in %s by %s %s: %q%s", loc, s.State, refNote, c.Short(), c.Author, relativeDate(c.Date), c.Subject, suffix)
}

// symbolTail returns id without its package, e.g.
// "example.com/app/otp.codeTTL" -> "codeTTL",
// "example.com/app/auth.Auth.Register" -> "Auth.Register".
func symbolTail(id string) string {
	short := shortSymbolID(id)
	if dot := strings.IndexByte(short, '.'); dot >= 0 {
		return short[dot+1:]
	}
	return short
}

// relativeDate turns a git %aI timestamp into "today", "yesterday",
// "N days ago", or an absolute date for anything older, relative to
// now(). An unparseable date (should not happen with %aI) is returned
// as-is rather than hidden.
func relativeDate(aI string) string {
	t, err := time.Parse(time.RFC3339, aI)
	if err != nil {
		return aI
	}
	t, n := t.Local(), now().Local()
	days := int(n.Truncate(24*time.Hour).Sub(t.Truncate(24*time.Hour)).Hours() / 24)
	switch {
	case days <= 0:
		return "today"
	case days == 1:
		return "yesterday"
	case days < 7:
		return fmt.Sprintf("%d days ago", days)
	default:
		return "on " + t.Format("2 Jan 2006")
	}
}

func reqCountPhrase(n int) string {
	if n == 1 {
		return "its 1 requirement"
	}
	return fmt.Sprintf("its %d requirements", n)
}

// summaryLine is the one-line totals shown by --quiet and at the end
// of the full human report. not_applicable is never mentioned: a
// non-goal needs no action, ever, so it would only be noise here.
func summaryLine(s drift.Summary) string {
	type part struct {
		n     int
		label string
	}
	parts := []part{
		{s.OK, "match"},
		{s.Partial, "partial"},
		{s.NotImplemented, "not implemented"},
		{s.Changed, "changed"},
		{s.Moved, "moved"},
		{s.Missing, "missing"},
		{s.Stale, "stale"},
		{s.NeedsRecheck, "to recheck"},
		{s.Unlinked, "not linked"},
		{s.Omitted, "omitted"},
		{s.Skipped, "skipped"},
		{s.Orphaned, "orphaned"},
	}
	var pieces []string
	for _, p := range parts {
		if p.n > 0 {
			pieces = append(pieces, fmt.Sprintf("%d %s", p.n, p.label))
		}
	}
	if len(pieces) == 0 {
		return "Nothing to verify yet. Approve a doc and link it, then run this again."
	}
	return strings.Join(pieces, ", ") + "."
}
