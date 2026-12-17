package link

import (
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// subRangeIndex builds an index with a multi-statement Login (so a
// sub_stmts range has real statements to select from) alongside the
// plain testIndex fixture's other symbols. Login's body: statement 1
// "a := 1" (line 4), statement 2 "b := 2" (line 5), statement 3
// "return a ==\n\t\tb" (lines 6-7).
func subRangeIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nfunc Login() bool {\n\ta := 1\n\tb := 2\n\treturn a ==\n\t\tb\n}\n\nconst N = 5\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestValidateAcceptsSubStmts(t *testing.T) {
	ix := subRangeIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "Compares a and b.", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubStmts: &[2]int{1, 2}},
		}},
		{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope."},
	}
	if ps := Validate(items, testReqs(), ix); len(ps) != 0 {
		t.Fatalf("want a clean pass, got %v", ps)
	}
}

// TestValidateDoesNotCheckSubStmts confirms Validate never raises a
// Problem for a bad sub_stmts range -- unlike every other field, a bad
// range is Fill's job to degrade gracefully (see
// TestFillDegradesBadSubStmtsWithoutLosingOtherSymbols), not something
// that should cost a retry or block an otherwise-correct reply.
func TestValidateDoesNotCheckSubStmts(t *testing.T) {
	ix := subRangeIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements, SubStmts: &[2]int{1, 1}}, // sub_stmts on a non-func
		}},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) != 0 {
		t.Fatalf("want no problems (a bad sub_stmts degrades in Fill instead): got %v", ps)
	}
}

func TestFillComputesSubFingerprint(t *testing.T) {
	ix := subRangeIndex(t)
	wantFP, err := ix.FingerprintRange("x.Login", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	wantLines, err := ix.SubRangeLines("x.Login", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubStmts: &[2]int{1, 2}, SubFingerprint: "the-agent-made-this-up"},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("a valid range should not produce a degradation note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{1, 2} {
		t.Fatalf("got SubStmts %+v, want {1,2}", got.SubStmts)
	}
	if got.SubFingerprint != wantFP {
		t.Fatalf("got SubFingerprint %q, want the index's own %q (and never the agent-supplied value)", got.SubFingerprint, wantFP)
	}
	if got.SubLines == nil || *got.SubLines != wantLines {
		t.Fatalf("got SubLines %+v, want the resolved %+v", got.SubLines, wantLines)
	}
}

// TestFillDegradesBadSubStmtsWithoutLosingOtherSymbols is the exact
// friendlier behavior real field-testing asked for: an agent's one bad
// range (here, on a non-func symbol) on one symbol of one requirement
// must not cost every other correct link in the same reply -- Fill
// degrades just that ref to whole-symbol tracking and reports why,
// rather than Validate blocking the whole reply over it.
func TestFillDegradesBadSubStmtsWithoutLosingOtherSymbols(t *testing.T) {
	ix := subRangeIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements, SubStmts: &[2]int{1, 1}}, // bad: N is a const, not a func
		}},
		{Req: "NG-1", Status: store.Implemented, How: "y", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubStmts: &[2]int{1, 2}}, // good
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 1 {
		t.Fatalf("want exactly one degradation note, got %v", notes)
	}
	bad := filled[0].Symbols[0]
	if bad.SubStmts != nil || bad.SubFingerprint != "" || bad.SubLines != nil {
		t.Fatalf("the bad ref should fall back to whole-symbol tracking, got %+v", bad)
	}
	if bad.ID != "x.N" || bad.Fingerprint == "" {
		t.Fatalf("the bad ref should still be filled as a plain whole-symbol link, got %+v", bad)
	}
	good := filled[1].Symbols[0]
	if good.SubStmts == nil || *good.SubStmts != [2]int{1, 2} || good.SubFingerprint == "" {
		t.Fatalf("the other, valid requirement's sub-range should be unaffected: got %+v", good)
	}
}
