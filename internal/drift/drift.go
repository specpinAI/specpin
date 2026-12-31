// Package drift compares a doc's approved link set against the code as
// it is now, and reports whether each requirement still holds.
package drift

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
)

// Format is the current version of Report's JSON shape, documented in
// docs/formats.md.
const Format = 1

// SymbolState is one linked symbol's state against the current code.
type SymbolState string

const (
	SymOK      SymbolState = "ok"
	SymChanged SymbolState = "changed"
	SymMoved   SymbolState = "moved"
	SymMissing SymbolState = "missing"
)

// ReqState is one requirement's overall drift state: the worst of its
// own doc-staleness and its symbols' states.
type ReqState string

const (
	ReqOK ReqState = "ok"
	// ReqPartial and ReqNotImplemented come straight from the link
	// item's own status (store.Partial, store.NotImplemented) -- known
	// gaps the linking agent already found, independent of whether the
	// linked symbol's fingerprint has changed since. Before these
	// existed, both fell through to being checked like a plain
	// "implemented" link (so an unchanged partial symbol silently read
	// as ReqOK, "match") or got merged into ReqUnlinked (so "linked,
	// agent says not done" was indistinguishable from "nobody has
	// linked this yet") -- real drift a person approving links would
	// never see in `specpin verify` again. Found by field-testing
	// against a real repo, not by a unit test.
	ReqPartial        ReqState = "partial"
	ReqNotImplemented ReqState = "not_implemented"
	ReqChanged        ReqState = "changed"
	ReqMoved          ReqState = "moved"
	ReqMissing        ReqState = "missing"
	ReqStale          ReqState = "stale"
	ReqUnlinked       ReqState = "unlinked"
	ReqNotApplicable  ReqState = "not_applicable"
	// ReqNeedsRecheck and ReqSkipped only occur in a connected repo.
	// ReqNeedsRecheck: the linked code is as it was, but the rule's wording
	// changed since, so nobody knows yet whether it still matches. Neither
	// drift nor passing. ReqSkipped: the owner said this release branch
	// does without the rule.
	ReqNeedsRecheck ReqState = "needs_recheck"
	ReqSkipped      ReqState = "skipped"
)

// ReqRank orders ReqState worst-first: missing > changed >
// not_implemented > partial > stale > moved > needs_recheck > unlinked >
// ok > not_applicable > skipped. Exported so a presentation layer (cmd/specpin's
// human output) can sort by the same order without redefining it.
var ReqRank = map[ReqState]int{
	ReqMissing:        10,
	ReqChanged:        9,
	ReqNotImplemented: 8,
	ReqPartial:        7,
	ReqStale:          6,
	ReqMoved:          5,
	ReqNeedsRecheck:   4,
	ReqUnlinked:       3,
	ReqOK:             2,
	ReqNotApplicable:  1,
	ReqSkipped:        0,
}

func worstReq(a, b ReqState) ReqState {
	if ReqRank[a] >= ReqRank[b] {
		return a
	}
	return b
}

// SymbolReport is one linked symbol's current state: File and Lines
// reflect where it is now (or, for a missing symbol, where it was last
// known to be).
type SymbolReport struct {
	ID    string      `json:"id"`
	State SymbolState `json:"state"`
	File  string      `json:"file,omitempty"`
	Lines [2]int      `json:"lines,omitempty"`
	// SubLines, when the link named a sub-range, is that range's own
	// current absolute lines (re-anchored to wherever this symbol is
	// now), for a presentation layer to show instead of Lines -- never
	// nil before this field existed.
	SubLines *[2]int       `json:"sub_lines,omitempty"`
	Commits  []gitx.Commit `json:"commits,omitempty"`
	// ParseError, when non-empty, means this symbol's own file failed
	// to parse (from codeindex.Index.Errors) -- State is still
	// SymMissing (the symbol genuinely cannot be found), but the file
	// was never deleted, it just could not be indexed. Without this, a
	// syntax error or a leftover merge-conflict marker in one file
	// makes every requirement linked anywhere in it look identically
	// like a deletion, with no way to tell the two apart.
	ParseError string `json:"parse_error,omitempty"`
	// ChangedRefs names which of this symbol's package-level
	// references (store.SymbolRef.RefFingerprints) have themselves
	// changed since linking -- set only when that is the actual reason
	// this symbol reports SymChanged while its own fingerprint (or
	// sub-fingerprint) is unchanged, so the report can name the real
	// cause (e.g. "abortIndex changed") instead of leaving a function
	// that looks untouched marked changed with no visible reason.
	ChangedRefs []string `json:"changed_refs,omitempty"`
	// OverrideLines names every extra location, beyond this symbol's
	// own anchored Lines/SubLines, that its own fingerprint folds in:
	// a later plain reassignment to a field it sets, anywhere else in
	// the same function (FieldOverrideLines/RangeOverrideLines), or a
	// same-package init() function's own assignment to a linked var
	// (InitOverrideLines). Always computed, the same as SubLines,
	// regardless of State -- a presentation layer (explain's own NEW
	// CODE block, blame) uses it to show or attribute the real edit,
	// since the anchored lines never change when one of these is what
	// actually drifted.
	OverrideLines []codeindex.OverrideLocation `json:"override_lines,omitempty"`
	// OutsideAnchorChanged is true when this symbol's own anchor is
	// itself unchanged, but something OUTSIDE it changed since this
	// ref was last filled or acked -- the actual reason State reports
	// SymChanged, when it is the reason (G55, G63, G66, G68). A real
	// field-testing miss: once a whole-symbol link auto-narrows to
	// one statement (gin's own O-1, narrowed to Default's own
	// Use(...) line), a call statement added, removed, or edited in
	// place ELSEWHERE in the function, for a PURE sub_stmts anchor
	// only (H10, an unrequested admin route wired in; Y3, a limit
	// check's own comparison edited; store.SymbolRef.OutsideCallsFingerprint,
	// ANY change; G70 excludes this once SubField also governs --
	// see that field's own doc comment), or a non-call statement
	// REMOVED from outside a narrowed SubStmts anchor (a tenth-round
	// miss: OutsideCallsFingerprint's own call-only metric cannot see
	// a removed if-block at all; store.SymbolRef.AnchorStmtTotal, a
	// DECREASE, SubStmts only), or a sibling override statement on a
	// SubField anchor's own receiver variable added, removed, or
	// edited in place (gin's tenth round, S14/S17/S18;
	// store.SymbolRef.SiblingOverridesFingerprint, G68, ANY change) --
	// went completely unwatched, since nothing outside the narrowed
	// anchor was being compared at all. Never set when the relevant
	// stored field was never tracked (empty/0, a link set from
	// before it existed, or a bare whole-symbol link with no anchor
	// at all).
	OutsideAnchorChanged bool `json:"outside_anchor_changed,omitempty"`

	linked string // the ID the link names, which differs from ID after a move
}

// ReqReport is one requirement's drift state. Explanation is left nil
// by Check and Verify; `specpin verify --explain` (D4) fills it in for
// a changed or moved requirement.
type ReqReport struct {
	ID    string   `json:"id"`
	Text  string   `json:"text"`
	Quote string   `json:"-"`
	State ReqState `json:"state"`
	// How is the linking agent's own explanation of how the code
	// carries this requirement, straight from the approved link item
	// (store.LinkItem.How) -- set whenever the requirement is linked
	// at all. For ReqPartial and ReqNotImplemented this is often the
	// only place the actual gap ("checks 8 characters, not 10") is
	// written down; Explanation below needs a separate agent call and
	// only ever covers a changed or moved symbol, not a status a
	// linking agent already flagged.
	How         string         `json:"how,omitempty"`
	Symbols     []SymbolReport `json:"symbols,omitempty"`
	Explanation *Explanation   `json:"explanation,omitempty"`
	// FixRequestedAt is set when `specpin fix` was run for this
	// requirement and it has neither been acked since nor reverted to
	// ok on its own (D7). nil otherwise.
	FixRequestedAt *time.Time `json:"fix_requested_at,omitempty"`
	// RelinkHint is true for a ReqNotImplemented requirement when
	// either (a) a sibling requirement's own linked symbol, in a file
	// that changed since this doc's link set was approved, shares a
	// real (idf-weighted) word with this requirement's own text
	// (codeindex.SymbolRelevance), or (b) a new, uncovered symbol
	// (DocReport.Omitted) does -- a not_implemented requirement has no
	// symbols of its own to notice drift with, so nothing flags it
	// when the gap gets closed; this is the closest available signal
	// that nearby or brand-new code moved on and a relink might be
	// worth checking. (b) alone covers the case nothing had ever
	// linked to at all (a new init() rewriting a 404 body, G46); (a)
	// alone used to fire on ANY sibling file changing regardless of
	// relevance, which a real field test found fired on 13 of 18
	// scenarios -- common enough that a person learns to ignore it.
	// Never set for any other state.
	RelinkHint bool `json:"relink_hint,omitempty"`
	// Module is the pulled rule's module, "" when it is project-wide.
	Module string `json:"module,omitempty"`
	// WaitingOnOwner is set on a release branch while the owner hasn't
	// answered whether this rule is backported or skipped there.
	WaitingOnOwner bool `json:"waiting_on_owner,omitempty"`
}

// DocReport is one doc's drift state. LinkSet is 0 when the doc has no
// approved link set yet.
type DocReport struct {
	Doc          string      `json:"doc"`
	Title        string      `json:"title"`
	Baseline     int         `json:"baseline"`
	LinkSet      int         `json:"linkset"`
	Requirements []ReqReport `json:"requirements"`
	// BlameUnavailable, when non-empty, means this doc's link set
	// commit is not reachable in the repository's history (a shallow
	// checkout that never fetched back far enough) -- fillBlame checks
	// this once per doc, before running any blame or relink-hint git
	// calls that would otherwise fail outright. Every symbol's state
	// and fingerprint are still fully correct; only history-dependent
	// commits and relink hints are unavailable.
	BlameUnavailable string `json:"blame_unavailable,omitempty"`
	// Omitted lists exported symbols that are new since this doc's own
	// approved link set commit and that no approved link set, in any
	// doc, covers at all -- a different kind of finding than
	// Requirements: not a requirement drifting from what it once
	// linked, but code that showed up with nothing in the whole spec
	// acknowledging it (0003's Round 7: a new rate limiter that
	// violated a stated non-goal got no flag at all, because nothing
	// looked for exported code added since baseline that nothing links
	// to). nil when this doc has no approved link set, or one with no
	// commit to diff against, or when the commit is not reachable in
	// this repository's history (the same condition BlameUnavailable
	// reports).
	Omitted []OmittedSymbol `json:"omitted,omitempty"`
	// LinksToCheck lists the links whose pulled rule changed or was retired
	// since they were made. They never change the exit code.
	LinksToCheck []LinkToCheck `json:"links_to_check,omitempty"`
}

// LinkToCheck is one link DocReport.LinksToCheck names.
type LinkToCheck struct {
	Req    string `json:"req"`
	Symbol string `json:"symbol,omitempty"` // "" when the link says nothing does this yet
	State  string `json:"state"`            // store.LinkNeedsRecheck, LinkOrphaned or LinkNotPulled
	From   int    `json:"from,omitempty"`   // the rule version the link was made against; 0 when unknown
	To     int    `json:"to,omitempty"`     // the rule's version now
	Was    string `json:"was,omitempty"`    // the wording then, when it was kept
	Now    string `json:"now,omitempty"`
}

// RulesInfo says which pulled rules a report was checked against.
type RulesInfo struct {
	Project   string    `json:"project"`
	Repo      string    `json:"repo"`
	Version   int64     `json:"version"`
	PulledAt  time.Time `json:"pulled_at"`
	CheckedAt time.Time `json:"checked_at"`
	Release   string    `json:"release,omitempty"` // the release branch checked out, if it is one
}

// OmittedSymbol is one exported symbol DocReport.Omitted names.
type OmittedSymbol struct {
	ID    string         `json:"id"`
	Kind  codeindex.Kind `json:"kind"`
	File  string         `json:"file"`
	Lines [2]int         `json:"lines"`
	// PossibleNonGoal is a non-goal requirement's own ID, set when
	// this symbol's name, signature and doc comment words overlap
	// that non-goal's own text more than any other non-goal in the
	// same doc (codeindex.SymbolRelevance, idf-weighted) -- a real
	// field-testing miss (0003 Round N: a new rate limiter, which
	// NG-2 explicitly ruled out, showed up as omitted but was never
	// tied back to the non-goal it violates). Empty when nothing
	// overlaps, or more than one non-goal ties for the best score --
	// never guessed at among a tie, the same rule every other
	// auto-narrowing in this project follows.
	PossibleNonGoal string `json:"possible_non_goal,omitempty"`
}

// Summary totals every requirement's state across every doc, plus
// Omitted, a doc-level (not per-requirement) count.
type Summary struct {
	OK             int `json:"ok"`
	Partial        int `json:"partial"`
	NotImplemented int `json:"not_implemented"`
	Changed        int `json:"changed"`
	Moved          int `json:"moved"`
	Missing        int `json:"missing"`
	Stale          int `json:"stale"`
	Unlinked       int `json:"unlinked"`
	NotApplicable  int `json:"not_applicable"`
	Omitted        int `json:"omitted"`
	// Only in a connected repo. None of them asks for attention.
	NeedsRecheck int `json:"needs_recheck,omitempty"`
	Skipped      int `json:"skipped,omitempty"`
	Orphaned     int `json:"orphaned,omitempty"` // links, not requirements
}

// NeedsAttention reports whether anything in s is worth a non-zero
// exit code: a changed, missing or stale requirement, a partial or
// not_implemented one -- both of those are a linking agent's own
// on-record admission that a requirement is not fully carried, which
// is exactly the kind of thing a non-zero exit (and a blocking
// pre-push hook) exists to surface, not something a clean `specpin
// verify` should silently let through -- or an omitted symbol (new
// code nothing in the whole spec acknowledges). Unlinked and
// not_applicable requirements do not count -- an unlinked requirement
// is the normal state of something not yet linked, not a sign that
// something agreed-upon broke. Moved does not count either (G58): it
// only ever fires when the current body's own fingerprint already
// matches the ref's own baseline one exactly (checkSymbol, G37/G51) --
// a pure rename or a rename behind a thin wrapper, by construction
// never a behavior change -- so flagging it for attention (and
// failing a pre-push hook over it) is noise a person can do nothing
// about beyond acking the rename. Still reported in Moved itself and
// in a requirement's own State, for traceability -- only the
// attention-worthiness judgment changes, not whether moved code is
// visible at all.
func (s Summary) NeedsAttention() bool {
	return s.Changed+s.Missing+s.Stale+s.Partial+s.NotImplemented+s.Omitted > 0
}

// DriftOnly reports whether anything in s represents a change since
// linking or approval -- changed, moved, missing or stale code, or a
// newly omitted symbol -- deliberately excluding Partial and
// NotImplemented, a linking agent's own already-known, on-record gap
// rather than something that changed. `specpin verify --fail-on
// changed` (G45) uses this instead of NeedsAttention: a baseline that
// already carries a partial or not_implemented requirement otherwise
// makes NeedsAttention's own exit code identical whether or not
// anything new actually happened since the link was approved -- a
// real field-testing find (gin's own baseline already had two partial
// and one not_implemented requirement, so every run, clean or
// drifted, exited the same way and CI could never tell them apart).
func (s Summary) DriftOnly() bool {
	return s.Changed+s.Moved+s.Missing+s.Stale+s.Omitted > 0
}

// explainedChanged returns rep's own total Changed count, minus any
// requirement whose cached explanation says `still_matches` for the
// CURRENT fingerprint pair (G65) -- `--explain` already computed
// this (or reused it from `.specpin/cache/explain/`, keyed on the
// exact old/new fingerprints, so a stale verdict can never survive a
// further code change); nothing here ever triggers a new agent call
// just to decide an exit code. A real field-testing find: once a
// whole-function link (G53) makes several requirements share one
// hub function (gin's own FR-2/FR-3/FR-5, all linked to
// handleHTTPRequest), a single harmless edit to it -- a debug log
// line, N1 -- flags EVERY one of them `changed`, even though
// `--explain` already, correctly, judges every one `still_matches`;
// the exit code and `NeedsAttention` ignored that judgment entirely,
// so the ONE mechanism meant to tell a harmless edit from a real one
// had no effect on the one thing a CI gate actually checks. `state`
// itself is never touched here (D4/D5's own "only ack clears a
// change" rule stands exactly as it did) -- only whether a changed-
// but-still_matches requirement counts toward attention.
func explainedChanged(rep *Report) int {
	n := 0
	for _, d := range rep.Docs {
		for _, r := range d.Requirements {
			if r.State != ReqChanged {
				continue
			}
			if r.Explanation != nil && r.Explanation.Verdict == StillMatches {
				continue
			}
			n++
		}
	}
	return n
}

// NeedsAttention is Summary.NeedsAttention's own bar, computed from
// rep directly rather than rep.Summary alone so it can also apply
// explainedChanged's own exclusion (G65) -- identical to
// Summary.NeedsAttention when no requirement has a cached
// explanation at all (the ordinary case, `--explain` never run),
// since explainedChanged then just equals rep.Summary.Changed.
func (rep *Report) NeedsAttention() bool {
	s := rep.Summary
	return explainedChanged(rep)+s.Missing+s.Stale+s.Partial+s.NotImplemented+s.Omitted > 0
}

// DriftOnly is Summary.DriftOnly's own bar, the same explainedChanged
// substitution NeedsAttention above makes.
func (rep *Report) DriftOnly() bool {
	s := rep.Summary
	return explainedChanged(rep)+s.Moved+s.Missing+s.Stale+s.Omitted > 0
}

// Report is the result of Check or Verify. GeneratedAt, Commit and
// Dirty are left at their zero value by Check; Verify and `specpin
// verify` fill them in once they know the repo's current commit and
// clean/dirty state.
type Report struct {
	Format      int       `json:"format"`
	GeneratedAt time.Time `json:"generated_at,omitempty"`
	Commit      string    `json:"commit,omitempty"`
	Dirty       bool      `json:"dirty,omitempty"`
	// Rules is set in a connected repo only.
	Rules   *RulesInfo  `json:"rules,omitempty"`
	Summary Summary     `json:"summary"`
	Docs    []DocReport `json:"docs"`
}

// Verify builds the code index at root, runs Check against it, and
// fills in Blame results for every changed, moved or missing symbol,
// using each doc's approved link set commit as the base. A doc with no
// approved link set, or one approved without being tied to any commit
// (an approval made with --dirty on a repo with no history), is left
// without commits -- there is no base to blame from.
func Verify(st *store.Store, root string) (*Report, error) {
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		return nil, err
	}
	rep, err := Check(st, ix)
	if err != nil {
		return nil, err
	}
	for i := range rep.Docs {
		if err := fillBlame(st, root, &rep.Docs[i], ix); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

// fillBlame fills each changed/moved/missing symbol's commits, and
// sets RelinkHint on any not_implemented requirement in dr whose own
// text shares a real word with a sibling's changed symbol or a new,
// uncovered one (relinkHintFromChangedSiblingSymbol,
// relinkHintFromOmittedSymbol).
func fillBlame(st *store.Store, root string, dr *DocReport, ix *codeindex.Index) error {
	d, err := st.Doc(dr.Doc)
	if err != nil {
		return err
	}
	ls, items, err := linkfile.Approved(st, d)
	if err != nil {
		return err
	}
	if ls == nil || ls.Commit == "" {
		return nil
	}
	bases := baseCommits(root, ls, items)
	if !gitx.CommitReachable(root, ls.Commit) && !bases.any() {
		// Checked once per doc, before any of the git calls below that
		// would otherwise all fail identically -- a shallow checkout
		// (or a rewritten baseline) that never fetched back to this
		// commit. Every symbol's state and fingerprint above are
		// already correct (codeindex never needed history); only
		// blame, the relink hint, and the omission check (checkDoc's
		// own use of this exact same commit, gated the same way, just
		// earlier) are unavailable -- all three, not just the first
		// two, a real field-testing find: a person seeing no omitted
		// symbols here had no way to tell "nothing new" from "the
		// check silently could not run."
		dr.BlameUnavailable = "the approved commit is not in this repository's history (a shallow checkout?); fetch more history to see blame, the relink hint and the new-code check"
		return nil
	}
	hasNotImplemented := false
	for ri := range dr.Requirements {
		req := &dr.Requirements[ri]
		if req.State == ReqNotImplemented {
			hasNotImplemented = true
		}
		for si := range req.Symbols {
			sym := &req.Symbols[si]
			if sym.State == SymOK || sym.File == "" {
				continue
			}
			base := bases.of(req.ID, sym.linked)
			if base == "" {
				continue
			}
			file, lines := sym.File, sym.Lines
			if sym.SubLines != nil {
				// Blame the requirement's own lines, not the whole
				// symbol's -- an unrelated commit touching a different
				// part of the same function should not show up here.
				lines = *sym.SubLines
			}
			var targets []codeindex.OverrideLocation
			if len(sym.ChangedRefs) > 0 {
				// sym's own lines are unchanged text; blaming them would
				// show stale, unrelated history. Blame every changed
				// reference's own current location instead -- that is
				// where the real edit actually is. A reference now
				// missing from ix (ChangedRefs still names it, as
				// "disappeared entirely" counts as changed) contributes
				// nothing rather than guessing a location for it.
				for _, refID := range sym.ChangedRefs {
					if ref, ok := ix.Lookup(refID); ok {
						targets = append(targets, codeindex.OverrideLocation{File: ref.File, Lines: [2]int{ref.StartLine, ref.EndLine}})
						if ref.Kind == codeindex.KindVar {
							// G59: when what actually changed is refID's
							// own init() override, not its declaration,
							// refID's own declared lines just above show
							// stale, unrelated history -- blame the
							// override's own location(s) too, the same
							// reasoning the "else" branch below already
							// applies to sym's own OverrideLines.
							if locs, err := ix.InitOverrideLines(refID); err == nil {
								targets = append(targets, locs...)
							}
						}
					}
				}
				if len(targets) == 0 {
					targets = []codeindex.OverrideLocation{{File: file, Lines: lines}}
				}
			} else {
				// Blame sym's own anchored lines, plus every override
				// location its own fingerprint folds in (a later field
				// reassignment, a same-package init() override) -- when
				// an override is what actually drifted, sym's own lines
				// alone would show stale, unrelated history; when the
				// anchor itself is what changed, the override locations
				// (if any) are blamed too, harmlessly, since nothing
				// there changed.
				targets = append(targets, codeindex.OverrideLocation{File: file, Lines: lines})
				targets = append(targets, sym.OverrideLines...)
			}
			var commits []gitx.Commit
			seenSHA := map[string]bool{}
			for _, tgt := range targets {
				cs, err := gitx.Blame(root, base, tgt.File, tgt.Lines[0], tgt.Lines[1])
				if err != nil {
					return err
				}
				for _, c := range cs {
					if !seenSHA[c.SHA] {
						seenSHA[c.SHA] = true
						commits = append(commits, c)
					}
				}
			}
			sym.Commits = commits
		}
	}

	if hasNotImplemented && gitx.CommitReachable(root, ls.Commit) {
		changedFiles, err := gitx.ChangedFiles(root, ls.Commit, "HEAD")
		if err != nil {
			return err
		}
		changed := map[string]bool{}
		for _, f := range changedFiles {
			changed[f] = true
		}
		for ri := range dr.Requirements {
			req := &dr.Requirements[ri]
			if req.State != ReqNotImplemented {
				continue
			}
			if relinkHintFromChangedSiblingSymbol(ix, req.Text, dr.Requirements, changed) ||
				relinkHintFromOmittedSymbol(ix, req.Text, dr.Omitted) {
				req.RelinkHint = true
			}
		}
	}
	return nil
}

// relinkHintFromChangedSiblingSymbol reports whether any OTHER
// requirement's own linked symbol, in a file that changed since this
// doc's link set was approved, shares a real, specific (idf-weighted)
// word (codeindex.SymbolRelevanceSpecific) with reqText -- the
// narrower replacement (G46) for the old "any linked file in the doc
// changed" blanket check, which fired the hint on every
// not_implemented requirement at once regardless of whether the
// changed code had anything to do with any one of them, 13 of 18
// scenarios in a real field test. G57 tightened "shares a word" to
// "shares a SPECIFIC word" (SymbolRelevanceSpecific, not the bare
// SymbolRelevance > 0 this used before): a real field-testing miss
// (gin round 7) found the old bar fired on any single shared word at
// all, however generic.
func relinkHintFromChangedSiblingSymbol(ix *codeindex.Index, reqText string, siblings []ReqReport, changed map[string]bool) bool {
	for _, sib := range siblings {
		for _, sym := range sib.Symbols {
			if !changed[sym.File] {
				continue
			}
			cur, ok := ix.Lookup(sym.ID)
			if !ok {
				continue
			}
			if codeindex.SymbolRelevanceSpecific(ix, cur, reqText) {
				return true
			}
		}
	}
	return false
}

// relinkHintFromOmittedSymbol reports whether any new, uncovered
// symbol (DocReport.Omitted) shares a real, specific word with reqText
// (G57, see relinkHintFromChangedSiblingSymbol's own doc comment) --
// the other half of a real field-testing miss (G46): a
// not_implemented requirement's gap closed by brand-new code that
// nothing links to at all (a new init() rewriting a 404 body) got no
// hint, since the old check only ever looked at files a sibling
// requirement had already linked to.
func relinkHintFromOmittedSymbol(ix *codeindex.Index, reqText string, omitted []OmittedSymbol) bool {
	for _, o := range omitted {
		sym, ok := ix.Lookup(o.ID)
		if !ok {
			continue
		}
		if codeindex.SymbolRelevanceSpecific(ix, sym, reqText) {
			return true
		}
	}
	return false
}

// Check compares every doc's approved link set against ix, the current
// code index, and reports each baseline requirement's drift state. A
// doc with no approved version is skipped; a doc with no approved link
// set yet reports every requirement as unlinked.
func Check(st *store.Store, ix *codeindex.Index) (*Report, error) {
	report := &Report{Format: Format}
	var pulled *remote.Copy
	if st.Connected() {
		var err error
		if pulled, err = remote.Current(st); err != nil {
			return nil, err
		}
		branch, err := gitx.CurrentBranch(st.Root)
		if err != nil {
			return nil, err
		}
		report.Rules = &RulesInfo{
			Project: pulled.Project.Name, Repo: pulled.Repo.DisplayName, Version: pulled.Version,
			PulledAt: pulled.PulledAt, CheckedAt: pulled.CheckedAt, Release: pulled.ReleaseBranch(branch),
		}
	}
	docs, err := st.Docs()
	if err != nil {
		return nil, err
	}
	covered, err := allCoveredSymbols(st, docs)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		baseline := d.Baseline()
		if baseline == nil {
			continue
		}
		dr, err := checkDoc(st, d, baseline, ix, covered)
		if err != nil {
			return nil, err
		}
		if pulled != nil {
			if err := checkPulled(st, d, &dr, pulled, report.Rules.Release); err != nil {
				return nil, err
			}
		}
		report.Docs = append(report.Docs, dr)
	}
	sort.Slice(report.Docs, func(i, j int) bool { return report.Docs[i].Doc < report.Docs[j].Doc })
	report.Summary = Summarize(report.Docs)

	decisions, err := st.Decisions()
	if err != nil {
		return nil, err
	}
	open := openFixRequests(decisions)
	for di := range report.Docs {
		for ri := range report.Docs[di].Requirements {
			req := &report.Docs[di].Requirements[ri]
			if req.State == ReqOK {
				continue // reverted to the baseline's fingerprint on its own
			}
			if t, ok := open[[2]string{report.Docs[di].Doc, req.ID}]; ok {
				tt := t
				req.FixRequestedAt = &tt
			}
		}
	}
	return report, nil
}

// openFixRequests scans the decision log once for every requirement
// with an open "fix the code" request: the time of its most recent
// fix_requested, unless an ack happened after it (acking always
// supersedes a fix request -- there is nothing left to fix once the
// change is accepted as-is).
func openFixRequests(decisions []store.Decision) map[[2]string]time.Time {
	open := map[[2]string]time.Time{}
	for _, d := range decisions {
		key := [2]string{d.Doc, d.Req}
		switch d.Kind {
		case "fix_requested":
			open[key] = d.At
		case "ack":
			delete(open, key)
		}
	}
	return open
}

// Fix records that a person wants reqID's code changed back to match
// the doc, rather than acking the drift. Shown by Check/Verify next to
// the requirement until it is acked or the code reverts to the
// baseline's fingerprint on its own.
func Fix(st *store.Store, slug, reqID, note string, now time.Time) error {
	d, err := st.Doc(slug)
	if err != nil {
		return err
	}
	baseline := d.Baseline()
	if baseline == nil {
		return fmt.Errorf("%s has no approved baseline yet", slug)
	}
	reqs, err := st.Requirements(slug, baseline.N)
	if err != nil {
		return err
	}
	found := false
	for _, r := range reqs {
		if r.ID == reqID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("%s has no requirement %q", slug, reqID)
	}
	return st.AppendDecision(store.Decision{At: now.UTC(), By: gitx.User(st.Root), Kind: "fix_requested", Doc: slug, Req: reqID, Note: note})
}

// allCoveredSymbols returns the ID of every symbol any doc's approved
// link set names, across every doc -- "covered by the spec," not just
// by one doc, since the question findOmissions asks ("does anything
// in the whole spec acknowledge this code") is not scoped to a single
// doc.
func allCoveredSymbols(st *store.Store, docs []*store.Doc) (map[string]bool, error) {
	covered := map[string]bool{}
	for _, d := range docs {
		_, items, err := linkfile.Approved(st, d)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			for _, s := range item.Symbols {
				covered[s.ID] = true
			}
		}
	}
	return covered, nil
}

// findOmissions returns, sorted by ID, every exported symbol in ix
// that did not exist among oldSymbols (by ID, and not merely moved or
// renamed -- a fingerprint match means it is the same code under a
// different name, not new) and that covered does not name. Test
// symbols are excluded: a test added since baseline is not the kind
// of "new behavior nothing describes" this check looks for.
//
// oldSymbols comes from codeindex.SymbolsAt, not BuildAt: this check
// never needs any symbol's own source text, only its identity, and
// BuildAt's unconditional one-git-show-per-file cost (real, found
// directly against a 5,000-file benchmark repository) would otherwise
// make every `specpin verify` run pay for fetching content this check
// never looks at.
//
// nonGoals (this doc's own current requirements of kind "nongoal")
// are compared against each found omission (possibleNonGoal) so a
// new, uncovered symbol that plainly matches a stated non-goal is
// flagged as such, not just as generic new code (G44).
func findOmissions(ix *codeindex.Index, oldSymbols []codeindex.Symbol, covered map[string]bool, nonGoals []store.Requirement) []OmittedSymbol {
	oldByID := map[string]bool{}
	oldFingerprints := map[string]bool{}
	for _, s := range oldSymbols {
		oldByID[s.ID] = true
		oldFingerprints[s.Fingerprint] = true
	}

	var out []OmittedSymbol
	for _, s := range ix.Symbols {
		if s.IsTest || !isExportedID(s.ID) || covered[s.ID] {
			continue
		}
		if oldByID[s.ID] {
			continue
		}
		if oldFingerprints[s.Fingerprint] {
			continue // moved or renamed, not genuinely new
		}
		out = append(out, OmittedSymbol{ID: s.ID, Kind: s.Kind, File: s.File, Lines: [2]int{s.StartLine, s.EndLine}, PossibleNonGoal: possibleNonGoal(ix, s, nonGoals)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// possibleNonGoal returns the ID of the one non-goal in nonGoals
// whose own text scores strictly higher (codeindex.SymbolRelevance,
// idf-weighted overlap on s's name, signature and doc words) than
// every other non-goal, as long as that score is positive (some real
// word shared, not just stopwords). A tie for the best score, or no
// positive score at all, returns "" -- which non-goal was meant is
// never guessed at.
func possibleNonGoal(ix *codeindex.Index, s codeindex.Symbol, nonGoals []store.Requirement) string {
	bestID := ""
	bestScore := 0
	tie := false
	for _, ng := range nonGoals {
		sc := codeindex.SymbolRelevance(ix, s, ng.Text)
		switch {
		case sc > bestScore:
			bestID, bestScore, tie = ng.ID, sc, false
		case sc == bestScore && sc > 0:
			tie = true
		}
	}
	if bestScore == 0 || tie {
		return ""
	}
	return bestID
}

// isExportedID reports whether id's own declared name (the text after
// its last dot) starts with an uppercase letter, the ordinary Go
// convention for "exported."
func isExportedID(id string) bool {
	name := id
	if i := strings.LastIndexByte(id, '.'); i >= 0 {
		name = id[i+1:]
	}
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

func checkDoc(st *store.Store, d *store.Doc, baseline *store.Version, ix *codeindex.Index, covered map[string]bool) (DocReport, error) {
	curReqs, err := st.Requirements(d.Slug, baseline.N)
	if err != nil {
		return DocReport{}, err
	}
	dr := DocReport{Doc: d.Slug, Title: d.Title, Baseline: baseline.N}

	approvedLS, all, err := linkfile.Approved(st, d)
	if err != nil {
		return DocReport{}, err
	}
	items := map[string]store.LinkItem{}
	staleIDs := map[string]bool{}
	linkedDirectly := map[string]bool{}
	linkedWhole := map[string]bool{}
	if approvedLS != nil {
		dr.LinkSet = approvedLS.K
		for _, it := range all {
			items[it.Req] = it
			// Built from the WHOLE doc's own approved link set, not
			// one requirement at a time (G54) -- the same bridge-
			// exclusion set link.Fill/drift.Ack already build, here
			// immune to how link time happened to batch requirements
			// across calls (M7's own batching can split two
			// requirements that should share one exclusion set).
			for _, s := range it.Symbols {
				if s.Role == store.Implements {
					linkedDirectly[s.ID] = true
					if s.SubStmts == nil && s.SubField == "" {
						linkedWhole[s.ID] = true
					}
				}
			}
		}
		// A pulled rule that changed is checkPulled's business.
		if approvedLS.DocVersion != baseline.N && d.Repo == "" {
			oldReqs, err := st.Requirements(d.Slug, approvedLS.DocVersion)
			if err != nil {
				return DocReport{}, err
			}
			// Only a genuine text/quote change makes a requirement stale.
			// A requirement added since the link set was made has no
			// entry in items at all, so it is already unlinked without
			// needing to be marked stale too (D9).
			for _, c := range tag.Diff(oldReqs, curReqs) {
				if c.Kind == "changed" {
					staleIDs[c.New.ID] = true
				}
			}
		}
	}

	for _, req := range curReqs {
		dr.Requirements = append(dr.Requirements, checkRequirement(req, items, staleIDs, ix, linkedDirectly, linkedWhole))
	}
	sort.Slice(dr.Requirements, func(i, j int) bool { return dr.Requirements[i].ID < dr.Requirements[j].ID })

	if approvedLS != nil && approvedLS.Commit != "" && gitx.CommitReachable(st.Root, approvedLS.Commit) {
		oldSymbols, err := codeindex.SymbolsAt(st.Root, approvedLS.Commit)
		if err != nil {
			return DocReport{}, err
		}
		dr.Omitted = findOmissions(ix, oldSymbols, covered, nonGoalsIn(curReqs))
	}
	return dr, nil
}

// nonGoalsIn returns, in reqs' own order, every requirement of kind
// "nongoal" -- the candidates findOmissions' own possibleNonGoal
// compares each new, uncovered symbol against.
func nonGoalsIn(reqs []store.Requirement) []store.Requirement {
	var out []store.Requirement
	for _, r := range reqs {
		if r.Kind == "nongoal" {
			out = append(out, r)
		}
	}
	return out
}

func checkRequirement(req store.Requirement, items map[string]store.LinkItem, staleIDs map[string]bool, ix *codeindex.Index, linkedDirectly, linkedWhole map[string]bool) ReqReport {
	rr := ReqReport{ID: req.ID, Text: req.Text, Quote: req.Quote, Module: req.Module}

	item, hasItem := items[req.ID]
	state := ReqUnlinked
	switch {
	case !hasItem:
		state = ReqUnlinked
	case item.Status == store.NotApplicable:
		state = ReqNotApplicable
	default:
		rr.How = item.How
		switch item.Status {
		case store.NotImplemented:
			state = ReqNotImplemented
		case store.Partial:
			state = ReqPartial
		default: // store.Implemented
			state = ReqOK
		}
		// Still check symbols even for a partial or not_implemented
		// link: if what little is linked later goes missing or moves,
		// that is worse than the gap already on record, and worstReq
		// picks whichever is actually worse.
		for _, ref := range item.Symbols {
			sr := checkSymbol(ref, ix, linkedDirectly, linkedWhole)
			sr.linked = ref.ID
			rr.Symbols = append(rr.Symbols, sr)
			state = worstReq(state, symToReqState(sr.State))
		}
	}
	if staleIDs[req.ID] {
		state = worstReq(state, ReqStale)
	}
	rr.State = state
	sort.Slice(rr.Symbols, func(i, j int) bool { return rr.Symbols[i].ID < rr.Symbols[j].ID })
	return rr
}

func symToReqState(s SymbolState) ReqState {
	switch s {
	case SymOK:
		return ReqOK
	case SymChanged:
		return ReqChanged
	case SymMoved:
		return ReqMoved
	default:
		return ReqMissing
	}
}

// resolveSubStmtsAnchor is G60's own fix for SubStmts's long-accepted
// "shifts if anything is inserted or removed before it" residual
// limit: given subStmts/subFingerprint (ref's own stored anchor) no
// longer matching symbolID's CURRENT code at that position, decides
// what position should now be treated as authoritative, and whether
// the linked requirement's own real behavior actually changed at all.
// Three outcomes:
//
//   - resolved = the ONE other position whose current content exactly
//     matches subFingerprint, contentUnchanged = true: the content
//     itself never changed, only its own index shifted (an earlier
//     statement inserted or removed somewhere before it) -- not a
//     real drift, the exact false alarm a real field-testing round
//     found (gin's own harmless debug line, or any statement, added
//     above an already-narrowed anchor).
//   - resolved = subStmts unchanged, contentUnchanged = false: the old
//     content is nowhere else in the function, but the function's own
//     total top-level statement count (anchorStmtTotal, the symbol's
//     own count at link/ack time; 0 means "not tracked," an old link
//     set) is UNCHANGED since then -- nothing was inserted or removed
//     anywhere, so the stored position is still the right one; a real,
//     ordinary in-place edit to it.
//   - resolved = nil, contentUnchanged = false: the old content is
//     nowhere else, AND the statement count also changed (or was
//     never tracked) -- a shift may have invalidated the stored
//     position too, and fingerprint matching alone cannot tell an
//     edit made in place apart from an edit at some OTHER, now-
//     shifted-in position landing on the same index by coincidence.
//     SubLines/blame should fall back to the whole function rather
//     than confidently naming a position that might be wrong --
//     exactly the gap that let `ack` blindly re-pin to whatever
//     content now sat at a stale index, permanently masking a real
//     later edit at the anchor's TRUE position (gin's own
//     Default/Recovery case: once a harmless line shifted the anchor
//     and nothing re-verified the new position's content, a later,
//     genuine drop of Recovery went completely unwatched).
func resolveSubStmtsAnchor(ix *codeindex.Index, symbolID string, subStmts [2]int, subFingerprint string, anchorStmtTotal int) (resolved *[2]int, contentUnchanged bool) {
	length := subStmts[1] - subStmts[0] + 1
	if starts, err := ix.FindRangeByFingerprint(symbolID, length, subFingerprint); err == nil && len(starts) == 1 {
		found := [2]int{starts[0], starts[0] + length - 1}
		return &found, true
	}
	if anchorStmtTotal > 0 {
		if n, err := ix.TopLevelStatementCount(symbolID); err == nil && n == anchorStmtTotal {
			return &subStmts, false
		}
	}
	return nil, false
}

// checkSymbol compares one linked symbol against ix. A symbol found by
// its stored ID is "ok" or "changed" depending on its fingerprint.
// Otherwise, exactly one symbol elsewhere in the index sharing its
// fingerprint means it "moved"; more than one is ambiguous, so it
// counts as missing rather than guessing which one it became.
func checkSymbol(ref store.SymbolRef, ix *codeindex.Index, linkedDirectly, linkedWhole map[string]bool) SymbolReport {
	if sym, ok := ix.Lookup(ref.ID); ok {
		state := SymOK
		switch {
		case ref.SubField != "":
			// The narrowest anchor, checked first: compare only this
			// one field's own value, not the whole symbol's or even
			// its containing statement's -- a sibling field changing
			// in the very same struct literal must not drift a
			// requirement that only ever named this one field. A
			// field that no longer resolves cleanly (renamed, or its
			// literal removed) counts as changed, the same false-
			// positive-over-false-negative rule SubStmts already
			// follows below.
			curFP, err := ix.FingerprintField(ref.ID, ref.SubField)
			if err != nil || curFP != ref.SubFingerprint {
				state = SymChanged
			}
		case ref.SubStmts != nil:
			// Compare only the linked sub-range's own fingerprint, not
			// the whole symbol's -- an edit elsewhere in the same
			// function must not drift a requirement that only ever
			// named these statements.
			curFP, err := ix.FingerprintRange(ref.ID, ref.SubStmts[0], ref.SubStmts[1])
			if err != nil || curFP != ref.SubFingerprint {
				// G60: before counting this as changed, check whether
				// the range's own CONTENT simply shifted position --
				// inserting or removing a whole statement somewhere
				// before it does exactly that, a previously-accepted
				// residual limit (SubStmts's own doc comment) that real
				// field-testing found can also mask a genuine LATER
				// drift once something (ack, below) blindly trusts the
				// stale position's new content as if it were the same
				// statement, edited. resolveSubStmtsAnchor tells a pure
				// shift (content identical, found exactly once
				// elsewhere -- not a real drift at all) apart from a
				// genuine edit (state stays changed either way the
				// position resolves).
				resolved, contentUnchanged := resolveSubStmtsAnchor(ix, ref.ID, *ref.SubStmts, ref.SubFingerprint, ref.AnchorStmtTotal)
				if !contentUnchanged {
					state = SymChanged
				}
				ref.SubStmts = resolved
			}
		case sym.Fingerprint != ref.Fingerprint:
			state = SymChanged
			// The symbol's own body can become a single wrapper call to
			// a new function holding what used to be its own logic
			// verbatim (a rename behind a wrapper) -- reported as
			// "moved" to that new function, the same as when a symbol's
			// own ID disappears entirely, rather than "changed" with no
			// real content change behind it. A real field-testing case:
			// --explain already correctly judged this "still_matches";
			// detection's own state said otherwise for no visible
			// reason.
			if targetID, ok := ix.WrapperTarget(ref.ID); ok {
				if target, tok := ix.Lookup(targetID); tok && target.Fingerprint == ref.Fingerprint {
					return SymbolReport{ID: targetID, State: SymMoved, File: target.File, Lines: [2]int{target.StartLine, target.EndLine}, SubLines: currentSubLines(ref, targetID, ix)}
				}
			}
		}
		if state == SymOK && sym.Kind == codeindex.KindVar {
			// A var's own declared initializer is not necessarily its
			// effective starting value: an init() function anywhere
			// in the same package can overwrite it before anything
			// else runs. Checked whenever nothing else already
			// explains drift, the same reasoning as ChangedRefs below
			// -- a real gap field-testing found: a linked var's own
			// text never changing while a same-package init() quietly
			// rewrote it was invisible to anything comparing only the
			// var's own declaration.
			curInitFP, err := ix.FingerprintInitOverrides(ref.ID)
			if err != nil || curInitFP != ref.InitFingerprint {
				state = SymChanged
			}
		}
		outsideAnchorChanged := false
		if state == SymOK && ref.SubStmts != nil && ref.SubField == "" && ref.OutsideCallsFingerprint != "" {
			// Only meaningful for a PURE sub_stmts anchor (G55, G66):
			// a bare whole-symbol link already watches every
			// statement, and an empty OutsideCallsFingerprint means
			// either no such anchor at all or a link set from before
			// this field existed -- "not tracked," never a false "no
			// calls outside the anchor." ANY change to the set of
			// CALL statements outside the anchor counts -- added,
			// removed, or edited in place (never every statement --
			// see OutsideCallsFingerprint's own doc comment for why: a
			// harmless non-call insertion, G63's own S1 case, must
			// not flag). Deliberately excluded once SubField ALSO
			// governs (G70): see validate.go's own capture-time
			// comment for the real gin regressions (S12, Y2) this
			// numeric-range check caused once a SubField anchor's own
			// position could shift, or had no position at all --
			// SiblingOverridesFingerprint (G68) below is the correct,
			// position-independent mechanism for that shape.
			if fp, err := ix.CallStatementsOutsideRange(ref.ID, ref.SubStmts[0], ref.SubStmts[1]); err == nil && fp != ref.OutsideCallsFingerprint {
				state = SymChanged
				outsideAnchorChanged = true
			}
		}
		if state == SymOK && ref.SubField != "" && ref.SiblingOverridesFingerprint != "" {
			// (G68) The sub_field counterpart of the check just above:
			// ANY change to the set of sibling override statements on
			// the same receiver variable as this ref's own SubField --
			// added, removed, or edited in place (gin's tenth round:
			// S14/S17, a status-code override dropped outright; S18, a
			// latency override's own value edited in place). Never
			// tracked at all for a pure struct-literal key
			// (SiblingOverridesFingerprint's own "" for that shape), so
			// the long-standing sibling-literal-key guarantee
			// (TestSubFieldStableWhenUnrelatedFieldChanges) never
			// reaches this branch.
			if fp, err := ix.SiblingOverridesOutsideField(ref.ID, ref.SubField); err == nil && fp != ref.SiblingOverridesFingerprint {
				state = SymChanged
				outsideAnchorChanged = true
			}
		}
		if state == SymOK && ref.SubStmts != nil && ref.AnchorStmtTotal > 0 {
			// (G63) A DECREASE in the TOTAL statement count -- a
			// statement removed from outside the narrowed anchor,
			// regardless of whether it was itself call-shaped (gin's
			// tenth round: a too-many-handlers check, an if-block, is
			// not call-shaped at all, so OutsideCallsFingerprint's own
			// call-only metric above could never have caught its
			// removal). Only SubStmts is covered -- SubField has no
			// statement-level "outside" to speak of.
			if n, err := ix.TopLevelStatementCount(ref.ID); err == nil && n < ref.AnchorStmtTotal {
				state = SymChanged
				outsideAnchorChanged = true
			}
		}
		var changedRefs []string
		if state == SymOK {
			// Only worth checking when nothing else already explains
			// drift: if the symbol's own text (or its sub-range) already
			// changed, that is reported already, and checking references
			// too would be redundant.
			changedRefs = changedReferences(ref, ix, linkedDirectly, linkedWhole)
			if len(changedRefs) > 0 {
				state = SymChanged
			}
		}
		return SymbolReport{ID: ref.ID, State: state, File: sym.File, Lines: [2]int{sym.StartLine, sym.EndLine}, SubLines: currentSubLines(ref, ref.ID, ix), ChangedRefs: changedRefs, OverrideLines: currentOverrideLocations(ref, ref.ID, ix), OutsideAnchorChanged: outsideAnchorChanged}
	}
	if matches := ix.ByFingerprint(ref.Fingerprint); len(matches) == 1 {
		m := matches[0]
		return SymbolReport{ID: m.ID, State: SymMoved, File: m.File, Lines: [2]int{m.StartLine, m.EndLine}, SubLines: currentSubLines(ref, m.ID, ix)}
	}
	return SymbolReport{ID: ref.ID, State: SymMissing, File: ref.File, Lines: ref.Lines, ParseError: parseErrorFor(ref.File, ix)}
}

// parseErrorFor returns ix's own recorded parse error for file, if any
// (codeindex.Index.Errors entries are formatted "<file>: <message>").
func parseErrorFor(file string, ix *codeindex.Index) string {
	if file == "" {
		return ""
	}
	prefix := file + ": "
	for _, e := range ix.Errors {
		if !strings.HasPrefix(e, prefix) {
			continue
		}
		rest := strings.TrimPrefix(e, prefix)
		if strings.HasPrefix(rest, file+":") {
			// go/parser's own error already names file:line:col itself
			// (ix.Errors prefixes every entry with "file: " regardless,
			// for matching); drop the outer, redundant repeat.
			return rest
		}
		return e
	}
	return ""
}

// changedReferences returns, sorted, the IDs of every symbol in
// ref.RefFingerprints whose current fingerprint no longer matches what
// was recorded at link/ack time -- including one that has disappeared
// entirely (treated as changed, not missing: ref's own symbol is still
// right where it was, only what it reads is gone) -- except for two
// cases a disappeared reference is NOT treated as changed at all:
//
//   - its own file (ref.RefFiles[id], the file it lived in when this
//     ref was last filled or acked) currently fails to parse
//     (ix.Errors) -- nothing reliable can be said about it either way
//     until that syntax error is fixed, and the file's own symbols
//     already report their real cause (a parse error, not "changed")
//     directly; piling an unrelated "changed" onto every OTHER
//     requirement that merely referenced something in that same
//     broken file added noise with no new information, a real
//     field-testing find.
//   - exactly one CURRENT symbol shares its own OLD fingerprint
//     (ix.ByFingerprint) -- the same reasoning WrapperTarget and the
//     linked symbol's own ID disappearing already use: it did not
//     vanish, it moved or was renamed with an identical body, so its
//     own effective behavior is unchanged. A real field-testing find:
//     a renamed callee, no behavior change at all, still flagged
//     every caller that had referenced it by its old name.
//
// linkedDirectly is every symbol some requirement in the same doc's
// approved link set directly implements (role store.Implements);
// linkedWhole is the same, but only for one linked WHOLE (neither
// SubStmts nor SubField narrows it) -- see shieldedThroughOwnedBridge
// below (G62) for why the distinction matters. changedReferences
// uses both to re-derive, fresh against the CURRENT call graph
// (shieldedThroughOwnedBridge below), which of ref's own
// RefFingerprints entries are reached ONLY through a bridge some
// OTHER requirement owns directly -- that requirement will report
// the change on its own (its own direct fingerprint mismatch, or
// this same exclusion applying one hop closer for ITS own
// references), so flagging it again here would be a duplicate, not
// new information. A real field-testing miss (G54): M7's own
// batching can split two requirements that should share one
// exclusion set into different link batches, so G39's own per-batch
// bridge exclusion (link.Fill's own linkedDirectly, built from only
// that ONE batch's own items) never saw the other requirement's
// direct link at the moment RefFingerprints was computed and stored
// -- gin's own handleHTTPRequest, linked whole to FR-2/FR-3/FR-5,
// reaches redirectRequest two calls down, which FR-1 directly
// implements one hop from ITS OWN link (redirectTrailingSlash); a
// change to redirectRequest flagged FR-2/FR-3/FR-5 too, duplicating
// FR-1's own report. Re-deriving the same exclusion at CHECK time,
// from the WHOLE approved link set, is immune to how link time
// happened to batch anything -- it catches what the link-time
// exclusion missed, regardless of why.
func changedReferences(ref store.SymbolRef, ix *codeindex.Index, linkedDirectly, linkedWhole map[string]bool) []string {
	shielded := shieldedThroughOwnedBridge(ix, ref, linkedDirectly, linkedWhole)
	var changed []string
	for id, oldFP := range ref.RefFingerprints {
		if shielded[id] {
			continue
		}
		cur, ok := ix.Lookup(id)
		if ok {
			// ReferenceFingerprint, not cur.Fingerprint directly (G59):
			// oldFP already folds in id's own init() override
			// fingerprint, when it had one at link/ack time, the same
			// way a directly-linked var's own InitFingerprint does --
			// comparing against id's bare DECLARED fingerprint here
			// would miss a new or changed override that never touches
			// id's own declaration (gin's own "agent-view" X1: a
			// function reading NotFoundBody, rather than NotFoundBody
			// itself, saw no drift at all when a later init() quietly
			// rewrote it).
			if ix.ReferenceFingerprint(cur) != oldFP {
				changed = append(changed, id)
			}
			continue
		}
		if file := ref.RefFiles[id]; file != "" && parseErrorFor(file, ix) != "" {
			continue
		}
		if matches := ix.ByFingerprint(oldFP); len(matches) == 1 {
			continue
		}
		changed = append(changed, id)
	}
	sort.Strings(changed)
	return changed
}

// shieldedThroughOwnedBridge returns, as a set, every symbol reached
// ONLY via a bridge -- one of ref's OWN current, whole-function
// depth-1 references (codeindex.Index.DirectReferences) -- that some
// OTHER requirement directly implements (linkedDirectly). For each
// such owned bridge, the bridge's OWN depth-1 references (DirectReferences
// again, one hop from the bridge, never the bridge's own depth-2)
// are shielded: that is exactly the set the bridge's own owning
// requirement already tracks one hop from ITS OWN direct link (G34's
// own bounded one-level extension), so flagging the same id again
// here would duplicate it. Deliberately recomputed fresh from the
// CURRENT call graph every time, never from ref's own stored
// RefFingerprints (a flat id->fingerprint map with no path
// information at all once flattened, and possibly computed by a
// Fill() call that never saw the other requirement's direct link in
// the first place).
//
// ref's own narrowing (SubField/SubStmts) is deliberately NOT applied
// to the FIRST step (finding ref's own bridges) -- using ref's whole
// function can only ever find MORE candidate bridges than a narrowed
// lookup would, never fewer, and a bridge found this way only
// shields anything if the shielded id is ALSO already a key in
// ref.RefFingerprints -- which was itself only ever populated by the
// correctly-narrowed lookup at link/ack time. Finding an extra,
// irrelevant bridge here costs nothing; missing a real one would
// bring back the duplicate this exists to prevent.
//
// (G62) The bridge itself, not only what lies beyond it, is also
// shielded when its own owner links it WHOLE (linkedWhole) -- a
// shape G54's original fix never covered, since it only ever shields
// what is reached ONE HOP THROUGH a bridge, never a symbol that is
// ITSELF a direct, depth-1 reference of ref. A real field-testing
// case (gin's tenth round, X1/G59): FR-3 links `default404Body`
// (a var) whole; `handleHTTPRequest`, whole-function-linked by
// FR-2/FR-3/FR-5 after G53, references `default404Body` directly
// (depth 1, not through any bridge) -- a change to it (its own
// init() override, G59) is already FR-3's own report in full, so
// flagging it again for FR-2 and FR-5 duplicated FR-3's finding.
// Gated on WHOLE specifically, never a narrowed (SubStmts/SubField)
// owner: shielding a bridge the owner only watches PART of would
// leave nobody watching the rest of it at all -- the first version
// of this fix, tried without the WHOLE gate, broke exactly that case
// (FR-1 narrows redirectRequest to one statement; shielding the
// whole symbol from FR-2/FR-3/FR-5 lost X17/X18's own real drift,
// which lands outside FR-1's own narrowed line).
func shieldedThroughOwnedBridge(ix *codeindex.Index, ref store.SymbolRef, linkedDirectly, linkedWhole map[string]bool) map[string]bool {
	shielded := map[string]bool{}
	direct, err := ix.DirectReferences(ref.ID)
	if err != nil {
		return shielded
	}
	for _, d := range direct {
		if linkedWhole[d.ID] {
			shielded[d.ID] = true
		}
		if !linkedDirectly[d.ID] {
			continue
		}
		deeper, err := ix.DirectReferences(d.ID)
		if err != nil {
			continue
		}
		for _, dd := range deeper {
			shielded[dd.ID] = true
		}
	}
	// (G69) Never shield a reference ref's OWN narrowed anchor
	// specifically names -- gin's own tenth round, D1: combineHandlers'
	// narrowed anchor directly correlates abortLimit (via the shared
	// finalSize, callArgCorrelatedStmtsFor), but abortLimit is ALSO
	// owned whole by a sibling requirement, so the check above would
	// otherwise shield it here too -- wrongly, since this is not an
	// incidental bridge traversal of the WHOLE function (what the
	// check above exists to catch), it is exactly what the narrowed
	// anchor itself was linked to watch. Deliberately recomputed from
	// the SAME narrow lookup Fill/Ack use (ReferencedSymbolsInRange/
	// InField), never ref's own stored RefFingerprints (which could
	// predate this ref's own current narrowing after a move). Every
	// existing shielded case (TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridge
	// and friends) links its OWN checked ref WHOLE, never narrowed, so
	// this never engages for any of them.
	var narrow []codeindex.Symbol
	switch {
	case ref.SubField != "":
		narrow, _ = ix.ReferencedSymbolsInField(ref.ID, ref.SubField)
	case ref.SubStmts != nil:
		narrow, _ = ix.ReferencedSymbolsInRange(ref.ID, ref.SubStmts[0], ref.SubStmts[1])
	}
	for _, n := range narrow {
		delete(shielded, n.ID)
	}
	return shielded
}

// currentSubLines resolves whichever of ref.SubField or ref.SubStmts
// governs (SubField first, same priority checkSymbol uses) against
// curID's current body in ix (curID may differ from ref.ID after a
// move) into real file lines, for a presentation layer -- nil if ref
// names neither, or if the one it names no longer resolves cleanly
// (surfaced as SymChanged already; there is nothing meaningful to
// show as its "lines" then).
func currentSubLines(ref store.SymbolRef, curID string, ix *codeindex.Index) *[2]int {
	switch {
	case ref.SubField != "":
		lines, err := ix.FieldLines(curID, ref.SubField)
		if err != nil {
			return nil
		}
		return &lines
	case ref.SubStmts != nil:
		lines, err := ix.SubRangeLines(curID, ref.SubStmts[0], ref.SubStmts[1])
		if err != nil {
			return nil
		}
		return &lines
	default:
		return nil
	}
}

// currentOverrideLocations returns every extra location curID's own
// fingerprint folds in beyond its anchor (ref.SubField/SubStmts's own
// FieldOverrideLines/RangeOverrideLines, plus, for a var, every
// InitOverrideLines location) -- always computed, the same
// unconditional-of-state reasoning currentSubLines above already
// uses, so a presentation layer can show or attribute an override
// even when it is not itself the reason this symbol reports changed.
func currentOverrideLocations(ref store.SymbolRef, curID string, ix *codeindex.Index) []codeindex.OverrideLocation {
	var out []codeindex.OverrideLocation
	switch {
	case ref.SubField != "":
		if locs, err := ix.FieldOverrideLines(curID, ref.SubField); err == nil {
			out = append(out, locs...)
		}
	case ref.SubStmts != nil:
		if locs, err := ix.RangeOverrideLines(curID, ref.SubStmts[0], ref.SubStmts[1]); err == nil {
			out = append(out, locs...)
		}
	}
	if sym, ok := ix.Lookup(curID); ok && sym.Kind == codeindex.KindVar {
		if locs, err := ix.InitOverrideLines(curID); err == nil {
			out = append(out, locs...)
		}
	}
	return out
}

// Summarize totals every requirement's state across docs. Exported
// so a caller that filters Report.Docs (cmd/specpin's --doc) can
// recompute Report.Summary to match.
func Summarize(docs []DocReport) Summary {
	var s Summary
	for _, d := range docs {
		for _, r := range d.Requirements {
			switch r.State {
			case ReqOK:
				s.OK++
			case ReqPartial:
				s.Partial++
			case ReqNotImplemented:
				s.NotImplemented++
			case ReqChanged:
				s.Changed++
			case ReqMoved:
				s.Moved++
			case ReqMissing:
				s.Missing++
			case ReqStale:
				s.Stale++
			case ReqUnlinked:
				s.Unlinked++
			case ReqNotApplicable:
				s.NotApplicable++
			case ReqNeedsRecheck:
				s.NeedsRecheck++
			case ReqSkipped:
				s.Skipped++
			}
		}
		for _, l := range d.LinksToCheck {
			if l.State == store.LinkOrphaned {
				s.Orphaned++
			}
		}
		s.Omitted += len(d.Omitted)
	}
	return s
}
