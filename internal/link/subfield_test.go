package link

import (
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// subFieldIndex builds an index with a New func building one struct
// literal with two fields in a single statement -- sub_stmts cannot
// separate them (they're the same statement); sub_field can, by key.
func subFieldIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
			"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n\n" +
			"const N = 5\n",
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

func TestValidateAcceptsSubField(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "Defaults trailing-slash redirect on.", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash"},
		}},
		{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope."},
	}
	if ps := Validate(items, testReqs(), ix); len(ps) != 0 {
		t.Fatalf("want a clean pass, got %v", ps)
	}
}

// TestValidateDoesNotCheckSubField mirrors TestValidateDoesNotCheckSubStmts:
// a bad field name is Fill's job to degrade, never a Validate Problem.
func TestValidateDoesNotCheckSubField(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements, SubField: "NoSuchField"}, // sub_field on a non-func
		}},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) != 0 {
		t.Fatalf("want no problems (a bad sub_field degrades in Fill instead): got %v", ps)
	}
}

func TestFillComputesSubFieldFingerprint(t *testing.T) {
	ix := subFieldIndex(t)
	wantFP, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	wantLines, err := ix.FieldLines("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash", SubFingerprint: "the-agent-made-this-up"},
		}},
	}
	filled, notes := Fill(items, ix)
	if len(notes) != 0 {
		t.Fatalf("a valid field should not produce a degradation note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubField != "RedirectTrailingSlash" {
		t.Fatalf("got SubField %q, want RedirectTrailingSlash", got.SubField)
	}
	if got.SubFingerprint != wantFP {
		t.Fatalf("got SubFingerprint %q, want the index's own %q (and never the agent-supplied value)", got.SubFingerprint, wantFP)
	}
	if got.SubLines == nil || *got.SubLines != wantLines {
		t.Fatalf("got SubLines %+v, want the resolved %+v", got.SubLines, wantLines)
	}
}

// TestFillDegradesBadSubFieldWithoutLosingOtherSymbols mirrors
// TestFillDegradesBadSubStmtsWithoutLosingOtherSymbols: one bad field
// name on one symbol of one requirement must not cost every other
// correct link in the same reply.
func TestFillDegradesBadSubFieldWithoutLosingOtherSymbols(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements, SubField: "NoSuchField"}, // bad: N is a const, not a func
		}},
		{Req: "NG-1", Status: store.Implemented, How: "y", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash"}, // good
		}},
	}
	filled, notes := Fill(items, ix)
	if len(notes) != 1 {
		t.Fatalf("want exactly one degradation note, got %v", notes)
	}
	bad := filled[0].Symbols[0]
	if bad.SubField != "" || bad.SubFingerprint != "" || bad.SubLines != nil {
		t.Fatalf("the bad ref should fall back to whole-symbol tracking, got %+v", bad)
	}
	if bad.ID != "x.N" || bad.Fingerprint == "" {
		t.Fatalf("the bad ref should still be filled as a plain whole-symbol link, got %+v", bad)
	}
	good := filled[1].Symbols[0]
	if good.SubField != "RedirectTrailingSlash" || good.SubFingerprint == "" {
		t.Fatalf("the other, valid requirement's field should be unaffected: got %+v", good)
	}
}

// TestFillSubFieldOverwritesSubStmtsWhenBothGiven: when an agent gives
// both on the same ref, SubField's own resolution governs
// SubFingerprint/SubLines -- the narrower anchor wins. SubStmts is
// still stored (informational), just not what drift later compares.
func TestFillSubFieldOverwritesSubStmtsWhenBothGiven(t *testing.T) {
	ix := subFieldIndex(t)
	fieldFP, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	stmtFP, err := ix.FingerprintRange("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if fieldFP == stmtFP {
		t.Fatal("test fixture's field and statement fingerprints must differ for this test to mean anything")
	}

	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}, SubField: "RedirectTrailingSlash"},
		}},
	}
	filled, notes := Fill(items, ix)
	if len(notes) != 0 {
		t.Fatalf("both should resolve cleanly: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{1, 1} {
		t.Fatalf("SubStmts should still be stored, got %+v", got.SubStmts)
	}
	if got.SubField != "RedirectTrailingSlash" {
		t.Fatalf("got SubField %q, want RedirectTrailingSlash", got.SubField)
	}
	if got.SubFingerprint != fieldFP {
		t.Fatalf("got SubFingerprint %q, want the field's own %q to govern (not the statement's %q)", got.SubFingerprint, fieldFP, stmtFP)
	}
}
