package store

import (
	"fmt"
	"path/filepath"
	"time"
)

// LinkSetStatus is a link set's lifecycle stage. Named distinctly from
// Status (Imported/Tagged/Approved): a link set has no "imported" stage,
// it goes straight from proposed to approved.
type LinkSetStatus string

const (
	LinkProposed LinkSetStatus = "proposed"
	LinkApproved LinkSetStatus = "approved"
)

// LinkSetMeta is one entry in doc.json's "linksets" array: lifecycle
// metadata about a link set. Its content (the actual links) lives
// separately, in links/l<K>.json.
type LinkSetMeta struct {
	K          int           `json:"k"`
	DocVersion int           `json:"doc_version"`
	Status     LinkSetStatus `json:"status"`
	Commit     string        `json:"commit,omitempty"`
	CreatedAt  time.Time     `json:"created_at"`
	ApprovedAt *time.Time    `json:"approved_at,omitempty"`
	ApprovedBy string        `json:"approved_by,omitempty"`
	By         string        `json:"by,omitempty"` // which agent proposed it
	// Notes are what the person should know about how it was saved.
	Notes []string `json:"-"`
}

// SymbolRole says whether a symbol implements a requirement's behavior
// or verifies it with a test.
type SymbolRole string

const (
	Implements SymbolRole = "implements"
	Verifies   SymbolRole = "verifies"
)

// LinkStatus says how well a requirement is carried by its linked
// symbols.
type LinkStatus string

const (
	Implemented    LinkStatus = "implemented"
	Partial        LinkStatus = "partial"
	NotImplemented LinkStatus = "not_implemented"
	NotApplicable  LinkStatus = "not_applicable"
)

// SymbolRef is one code or test symbol linked to a requirement. File,
// Lines, SubLines, Fingerprint and SubFingerprint always come from the
// code index, never from an agent's reply (SubStmts and SubField are
// the two exceptions: the agent chooses which statements or which
// field, the index only resolves what they currently mean).
type SymbolRef struct {
	ID          string     `json:"id"`
	Role        SymbolRole `json:"role"`
	File        string     `json:"file,omitempty"`
	Lines       [2]int     `json:"lines,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
	// SubStmts, when non-nil, narrows this ref to specific statements
	// within the symbol: a 1-indexed, inclusive range of *statement
	// indices* within the symbol's own top-level body (statement 1 is
	// its first top-level statement) -- not a line number. Addressing
	// by statement index rather than line means a comment, blank line,
	// or reformat anywhere in the function never shifts which
	// statements this names (an earlier line-number design did shift,
	// a real false-positive source field-testing found); inserting or
	// removing a whole statement before this range still shifts it, an
	// accepted, narrower residual limit. Only meaningful for a func or
	// method symbol. nil means "the whole symbol," the only behavior
	// before this field existed.
	SubStmts *[2]int `json:"sub_stmts,omitempty"`
	// SubField, when non-empty, narrows this ref to one named field of
	// a struct literal anywhere in the symbol's own body, matched by
	// its key rather than by position -- the real gap SubStmts leaves:
	// several fields set by one statement (gin's own New, a dozen
	// Engine fields in one composite literal) cannot be told apart by
	// statement index alone. The agent's own choice, like SubStmts;
	// only meaningful on a func or method. When both are set on the
	// same ref, SubField's own resolution governs SubLines/
	// SubFingerprint below -- the narrower anchor wins; SubStmts is
	// still stored, just no longer consulted for comparison once
	// SubField resolves (see drift's checkSymbol).
	SubField string `json:"sub_field,omitempty"`
	// SubLines is whichever of SubStmts or SubField actually governs
	// this ref's own current absolute file lines, resolved once (same
	// as Lines) whenever this ref is filled or acked -- purely for a
	// presentation layer to show a person real file:line without
	// needing to rebuild a code index itself. A pointer: see SubStmts
	// above for why omitempty needs one on a fixed-size array.
	SubLines *[2]int `json:"sub_lines,omitempty"`
	// SubFingerprint is whichever of SubStmts or SubField actually
	// governs this ref's own fingerprint -- see SubField above.
	SubFingerprint string `json:"sub_fingerprint,omitempty"`
	// RefFingerprints is the fingerprint of every package-level const,
	// var or func this symbol's own body directly references, one
	// level deep (codeindex.Index.ReferencedSymbols), keyed by that
	// referenced symbol's own ID -- captured whenever this ref is
	// filled or acked, same as SubFingerprint. Lets drift notice a
	// change to a value a linked function reads, not just to the
	// function's own text. nil for a const/var/type ref (only a func
	// or method has anything to reference) or a func/method that
	// happens to reference nothing.
	RefFingerprints map[string]string `json:"ref_fingerprints,omitempty"`
	// RefFiles is the same keys as RefFingerprints, each mapped to
	// that referenced symbol's own file at the time this ref was
	// filled or acked -- lets drift tell "this reference disappeared
	// because its own file failed to parse" (ix.Errors names that
	// file; nothing reliable can be said about it either way until
	// the syntax error is fixed) from "this reference was genuinely
	// deleted" (a real field-testing find: a broken build in one file
	// marked every OTHER requirement that merely referenced something
	// in it "changed" too, pure noise on top of the parse error
	// already reported for the file itself).
	RefFiles map[string]string `json:"ref_files,omitempty"`
	// InitFingerprint is codeindex.Index.FingerprintInitOverrides'
	// result for this ref, captured whenever it is filled or acked,
	// same as RefFingerprints -- empty either because this symbol is
	// not a var at all, or because it is a var nothing's init()
	// overrides. Lets drift notice a package-level var's *effective*
	// starting value changing through an init() override, not just
	// its own declared initializer (a real gap found by field-
	// testing: a var's declaration never changing while a same-
	// package init() quietly overwrote it at startup was invisible to
	// anything comparing only the var's own declaration).
	InitFingerprint string `json:"init_fingerprint,omitempty"`
	// OutsideCallsFingerprint is a fingerprint of the SET of the
	// symbol's own top-level CALL statements OUTSIDE the narrowed
	// anchor (codeindex.Index.CallStatementsOutsideRange), captured
	// whenever SubStmts or SubField resolves and this ref is filled
	// or acked -- lets drift notice a call statement added, removed,
	// or edited IN PLACE anywhere else in the same function. Replaces
	// the earlier G55 mechanism (AnchorStmtCount, a bare count that
	// only ever reacted to an INCREASE): once a whole-symbol link
	// auto-narrows to one statement, an unrequested admin route wired
	// in afterward (H10) is exactly the shape AnchorStmtCount already
	// caught, but a call's own argument edited in place, or a call
	// replaced outright by a no-op, left the COUNT unchanged either
	// way (a real field-testing miss, gin's tenth round: Y3, a limit
	// check's own comparison operator edited; Y4/Y5, a call swapped
	// for a harmless statement) -- invisible to a count, visible to a
	// content fingerprint. Scoped to CALL statements only, never
	// every statement: a harmless non-call statement inserted above
	// an already-narrowed anchor (gin's own S1, a shift G60 already
	// correctly treats as no real change) must stay invisible here
	// too, by construction -- a full content fingerprint over every
	// statement was tried first and rejected, because it regressed
	// S1 and the long-standing "an edit to a genuinely unrelated
	// statement must not drift a narrowed link" guarantee
	// (TestAckPreservesSubRange), both for the same reason.
	// "" when SubStmts and SubField are both nil, or for a link set
	// from before this field existed; both read as "not tracked,"
	// never a false "no calls outside the anchor," so an old link set
	// degrades to its prior behavior rather than falsely reporting
	// new code on its very first check after upgrading.
	OutsideCallsFingerprint string `json:"outside_calls_fingerprint,omitempty"`
	// AnchorStmtTotal is the WHOLE function's own total top-level
	// statement count (codeindex.Index.TopLevelStatementCount -- every
	// statement, unlike OutsideCallsFingerprint's call-only one),
	// captured whenever SubStmts is set and this ref is filled or
	// acked. Two uses, both needing the TOTAL rather than the
	// call-only count.
	//
	// (G60) Telling a genuine in-place edit to the anchored statement
	// (the function's own total count unchanged, so nothing was
	// inserted or removed anywhere in it) apart from an edit landing
	// at the anchor's own position only because an earlier statement
	// was inserted or removed somewhere before it, shifting what that
	// position even refers to (SubStmts's own previously-accepted
	// "shifts if anything is inserted or removed before it" residual
	// limit -- see SubStmts's own doc comment above). A real
	// field-testing find: once this shift happens, blindly trusting
	// the stored position's CURRENT content, as `ack` used to, let a
	// later REAL edit at the anchor's TRUE (now-shifted) position go
	// completely unwatched forever, silently anchored to an unrelated
	// statement instead.
	//
	// (G63) Noticing a statement REMOVED from outside the narrowed
	// anchor -- a too-many-handlers check removed from
	// combineHandlers, and Abort() removed from AbortWithStatusJSON,
	// both sitting just before their own anchors, went completely
	// unseen on OutsideCallsFingerprint's own call-only metric, which
	// never tracked a non-call statement (an `if` block) at all,
	// present or absent. The total catches a removal regardless of
	// whether the removed statement was itself call-shaped; using it
	// for an INCREASE too would also catch a harmless non-call
	// insertion (OutsideCallsFingerprint's own S1 case, above), so an
	// increase stays scoped to that mechanism alone.
	//
	// 0 when SubStmts is nil, or for a link set from before this
	// field existed -- both read as "not tracked," the same
	// convention OutsideCallsFingerprint already uses, degrading to
	// the safer "don't trust this position blindly, and don't flag a
	// removal"
	// behavior rather than a false "nothing shifted or removed."
	AnchorStmtTotal int `json:"anchor_stmt_total,omitempty"`
	// SiblingOverridesFingerprint (G68) is a fingerprint of the SET of
	// every OTHER "x.OtherField = value" override statement sharing
	// SubField's own receiver variable
	// (codeindex.Index.SiblingOverridesOutsideField), captured
	// whenever SubField resolves via an override (never a struct
	// literal's own key -- see that function's own doc comment) and
	// this ref is filled or acked -- mirrors OutsideCallsFingerprint
	// (G66), just for a sub_field anchor's own sibling fields instead
	// of a sub_stmts anchor's own sibling calls. Lets drift notice a
	// sibling field's own override statement added, removed, or
	// edited in place anywhere else in the same function (gin's own
	// tenth round: S14/S17, a status-code override dropped outright;
	// S18, a latency override's own value edited in place) -- all
	// three otherwise invisible, since FingerprintField only ever
	// looks at this one field's own statement.
	//
	// "" when field is set only by a struct literal's own key (no
	// receiver variable to correlate through at all), or for a link
	// set from before this field existed -- both read as "not
	// tracked," never a false "no sibling overrides," so an old link
	// set degrades to its prior behavior rather than falsely
	// reporting new code on its first check after upgrading.
	SiblingOverridesFingerprint string `json:"sibling_overrides_fingerprint,omitempty"`
	RuleMark
}

// LinkItem is one requirement's link: its status, a plain-English
// explanation anyone can follow, and the symbols that carry it.
type LinkItem struct {
	Req     string      `json:"req"`
	Status  LinkStatus  `json:"status"`
	How     string      `json:"how"`
	Symbols []SymbolRef `json:"symbols"`
	// RuleMark is used only when Symbols is empty: "nothing does this yet"
	// was said about one wording of the rule too.
	RuleMark
}

func (s *Store) linkSetPath(slug string, k int) string {
	return filepath.Join(s.docDir(slug), "links", fmt.Sprintf("l%d.json", k))
}

type linkSetFile struct {
	DocVersion int        `json:"doc_version"`
	Items      []LinkItem `json:"items"`
	// Asked is which rules a proposal in a connected repo is about. The other
	// items are only carried along: approving leaves their committed links as
	// they are by then, which another branch may have changed.
	Asked *[]string `json:"asked,omitempty"`
}

// SaveLinkItems writes link set k's items for slug.
func (s *Store) SaveLinkItems(slug string, k int, docVersion int, items []LinkItem) error {
	return writeJSON(s.linkSetPath(slug, k), linkSetFile{DocVersion: docVersion, Items: items})
}

// SaveProposal is SaveLinkItems for a proposal in a connected repo.
func (s *Store) SaveProposal(slug string, k int, docVersion int, items []LinkItem, asked []string) error {
	return writeJSON(s.linkSetPath(slug, k), linkSetFile{DocVersion: docVersion, Items: items, Asked: &asked})
}

// Asked reads which rules proposal k is about: all of its own when it was
// made before this was recorded.
func (s *Store) Asked(slug string, k int) (map[string]bool, error) {
	var f linkSetFile
	if err := readJSON(s.linkSetPath(slug, k), &f); err != nil {
		return nil, err
	}
	asked := map[string]bool{}
	if f.Asked == nil {
		for _, it := range f.Items {
			asked[it.Req] = true
		}
		return asked, nil
	}
	for _, id := range *f.Asked {
		asked[id] = true
	}
	return asked, nil
}

// LinkItems reads link set k's items for slug.
func (s *Store) LinkItems(slug string, k int) ([]LinkItem, error) {
	var f linkSetFile
	err := readJSON(s.linkSetPath(slug, k), &f)
	return f.Items, err
}
