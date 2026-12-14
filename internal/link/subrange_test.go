package link

import (
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// subRangeIndex builds an index with a multi-statement Login (so a
// sub_lines range has real statements to select from) alongside the
// plain testIndex fixture's other symbols.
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

func TestValidateAcceptsSubLines(t *testing.T) {
	ix := subRangeIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "Compares a and b.", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubLines: &[2]int{2, 3}},
		}},
		{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope."},
	}
	if ps := Validate(items, testReqs(), ix); len(ps) != 0 {
		t.Fatalf("want a clean pass, got %v", ps)
	}
}

func TestValidateRejectsSubLinesOnNonFunc(t *testing.T) {
	ix := subRangeIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements},
			{ID: "x.N", Role: store.Implements, SubLines: &[2]int{1, 1}},
		}},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) == 0 {
		t.Fatal("want a problem for sub_lines on a non-func symbol")
	}
}

func TestValidateRejectsSubLinesOutOfRange(t *testing.T) {
	ix := subRangeIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubLines: &[2]int{1, 50}},
		}},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) == 0 {
		t.Fatal("want a problem for a sub_lines range beyond the symbol's own lines")
	}
}

func TestValidateRejectsSubLinesCuttingAStatement(t *testing.T) {
	ix := subRangeIndex(t)
	// Login's body (rel lines): 1 "func Login() bool {", 2 "a := 1",
	// 3 "b := 2", 4 "return a ==", 5 "b" (the return spans 4-5), 6 "}".
	// A range of just 4-4 cuts through that statement.
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubLines: &[2]int{4, 4}},
		}},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) == 0 {
		t.Fatal("want a problem for a sub_lines range cutting through a statement")
	}
}

func TestFillComputesSubFingerprint(t *testing.T) {
	ix := subRangeIndex(t)
	want, err := ix.FingerprintRange("x.Login", 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubLines: &[2]int{2, 3}, SubFingerprint: "the-agent-made-this-up"},
		}},
	}
	filled := Fill(items, ix)
	got := filled[0].Symbols[0]
	if got.SubLines == nil || *got.SubLines != [2]int{2, 3} {
		t.Fatalf("got SubLines %+v, want {2,3}", got.SubLines)
	}
	if got.SubFingerprint != want {
		t.Fatalf("got SubFingerprint %q, want the index's own %q (and never the agent-supplied value)", got.SubFingerprint, want)
	}
}
