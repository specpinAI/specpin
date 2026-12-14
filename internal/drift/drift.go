// Package drift compares a doc's approved link set against the code as
// it is now, and reports whether each requirement still holds.
package drift

import (
	"sort"
	"time"

	"specpin.dev/specpin/internal/codeindex"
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
	ReqOK            ReqState = "ok"
	ReqChanged       ReqState = "changed"
	ReqMoved         ReqState = "moved"
	ReqMissing       ReqState = "missing"
	ReqStale         ReqState = "stale"
	ReqUnlinked      ReqState = "unlinked"
	ReqNotApplicable ReqState = "not_applicable"
)

// reqRank orders ReqState worst-first: missing > changed > stale >
// moved > unlinked > ok > not_applicable.
var reqRank = map[ReqState]int{
	ReqMissing:       6,
	ReqChanged:       5,
	ReqStale:         4,
	ReqMoved:         3,
	ReqUnlinked:      2,
	ReqOK:            1,
	ReqNotApplicable: 0,
}

func worstReq(a, b ReqState) ReqState {
	if reqRank[a] >= reqRank[b] {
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
}

// ReqReport is one requirement's drift state.
type ReqReport struct {
	ID      string         `json:"id"`
	Text    string         `json:"text"`
	State   ReqState       `json:"state"`
	Symbols []SymbolReport `json:"symbols,omitempty"`
}

// DocReport is one doc's drift state. LinkSet is 0 when the doc has no
// approved link set yet.
type DocReport struct {
	Doc          string      `json:"doc"`
	Title        string      `json:"title"`
	Baseline     int         `json:"baseline"`
	LinkSet      int         `json:"linkset"`
	Requirements []ReqReport `json:"requirements"`
}

// Summary totals every requirement's state across every doc.
type Summary struct {
	OK            int `json:"ok"`
	Changed       int `json:"changed"`
	Moved         int `json:"moved"`
	Missing       int `json:"missing"`
	Stale         int `json:"stale"`
	Unlinked      int `json:"unlinked"`
	NotApplicable int `json:"not_applicable"`
}

// Report is the result of Check. GeneratedAt, Commit and Dirty are left
// at their zero value; `specpin verify` (D3) fills them in once it
// knows the repo's current commit and clean/dirty state.
type Report struct {
	Format      int         `json:"format"`
	GeneratedAt time.Time   `json:"generated_at,omitempty"`
	Commit      string      `json:"commit,omitempty"`
	Dirty       bool        `json:"dirty,omitempty"`
	Summary     Summary     `json:"summary"`
	Docs        []DocReport `json:"docs"`
}

// Check compares every doc's approved link set against ix, the current
// code index, and reports each baseline requirement's drift state. A
// doc with no approved version is skipped; a doc with no approved link
// set yet reports every requirement as unlinked.
func Check(st *store.Store, ix *codeindex.Index) (*Report, error) {
	docs, err := st.Docs()
	if err != nil {
		return nil, err
	}
	report := &Report{Format: Format}
	for _, d := range docs {
		baseline := d.Baseline()
		if baseline == nil {
			continue
		}
		dr, err := checkDoc(st, d, baseline, ix)
		if err != nil {
			return nil, err
		}
		report.Docs = append(report.Docs, dr)
	}
	sort.Slice(report.Docs, func(i, j int) bool { return report.Docs[i].Doc < report.Docs[j].Doc })
	report.Summary = summarize(report.Docs)
	return report, nil
}

func checkDoc(st *store.Store, d *store.Doc, baseline *store.Version, ix *codeindex.Index) (DocReport, error) {
	curReqs, err := st.Requirements(d.Slug, baseline.N)
	if err != nil {
		return DocReport{}, err
	}
	dr := DocReport{Doc: d.Slug, Title: d.Title, Baseline: baseline.N}

	approvedLS := d.ApprovedLinkSet()
	items := map[string]store.LinkItem{}
	staleIDs := map[string]bool{}
	if approvedLS != nil {
		dr.LinkSet = approvedLS.K
		all, err := st.LinkItems(d.Slug, approvedLS.K)
		if err != nil {
			return DocReport{}, err
		}
		for _, it := range all {
			items[it.Req] = it
		}
		if approvedLS.DocVersion != baseline.N {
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
		dr.Requirements = append(dr.Requirements, checkRequirement(req, items, staleIDs, ix))
	}
	sort.Slice(dr.Requirements, func(i, j int) bool { return dr.Requirements[i].ID < dr.Requirements[j].ID })
	return dr, nil
}

func checkRequirement(req store.Requirement, items map[string]store.LinkItem, staleIDs map[string]bool, ix *codeindex.Index) ReqReport {
	rr := ReqReport{ID: req.ID, Text: req.Text}

	item, hasItem := items[req.ID]
	state := ReqUnlinked
	switch {
	case !hasItem:
		state = ReqUnlinked
	case item.Status == store.NotApplicable:
		state = ReqNotApplicable
	case item.Status == store.NotImplemented:
		state = ReqUnlinked
	default:
		state = ReqOK
		for _, ref := range item.Symbols {
			sr := checkSymbol(ref, ix)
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

// checkSymbol compares one linked symbol against ix. A symbol found by
// its stored ID is "ok" or "changed" depending on its fingerprint.
// Otherwise, exactly one symbol elsewhere in the index sharing its
// fingerprint means it "moved"; more than one is ambiguous, so it
// counts as missing rather than guessing which one it became.
func checkSymbol(ref store.SymbolRef, ix *codeindex.Index) SymbolReport {
	if sym, ok := ix.Lookup(ref.ID); ok {
		state := SymOK
		if sym.Fingerprint != ref.Fingerprint {
			state = SymChanged
		}
		return SymbolReport{ID: ref.ID, State: state, File: sym.File, Lines: [2]int{sym.StartLine, sym.EndLine}}
	}
	if matches := ix.ByFingerprint(ref.Fingerprint); len(matches) == 1 {
		m := matches[0]
		return SymbolReport{ID: m.ID, State: SymMoved, File: m.File, Lines: [2]int{m.StartLine, m.EndLine}}
	}
	return SymbolReport{ID: ref.ID, State: SymMissing, File: ref.File, Lines: ref.Lines}
}

func summarize(docs []DocReport) Summary {
	var s Summary
	for _, d := range docs {
		for _, r := range d.Requirements {
			switch r.State {
			case ReqOK:
				s.OK++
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
			}
		}
	}
	return s
}
