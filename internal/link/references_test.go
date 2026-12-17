package link

import (
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// refIndex builds an index where Login reads a package-level const
// (Limit), so Fill has something real to put in RefFingerprints, next
// to N, which references nothing.
func refIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nconst Limit = 5\n\nfunc Login(n int) bool {\n\treturn n < Limit\n}\n\nconst N = 5\n",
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

func TestFillPopulatesRefFingerprints(t *testing.T) {
	ix := refIndex(t)
	limit, ok := ix.Lookup("x.Limit")
	if !ok {
		t.Fatal("x.Limit should be indexed")
	}
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("want no notes, got %v", notes)
	}
	got := filled[0].Symbols[0]
	if len(got.RefFingerprints) != 1 || got.RefFingerprints["x.Limit"] != limit.Fingerprint {
		t.Fatalf("got RefFingerprints %+v, want {x.Limit: %q}", got.RefFingerprints, limit.Fingerprint)
	}
}

// TestFillSkipsRefFingerprintsWhenNothingToReference checks that a
// symbol with nothing to reference (a const, and a func that
// references nothing) gets no RefFingerprints at all -- the ordinary
// case, not a degraded one.
func TestFillSkipsRefFingerprintsWhenNothingToReference(t *testing.T) {
	ix := refIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("want no notes, got %v", notes)
	}
	if got := filled[0].Symbols[0].RefFingerprints; got != nil {
		t.Fatalf("want nil RefFingerprints for a const, got %+v", got)
	}
}

// TestFillPopulatesRefFingerprintsForMethodCall is 0003 Round 7's
// own finding, verified at the layer that actually stores it: a
// method call (no receiver-type resolution, matched by name) is
// tracked the same way a bare package-level reference already was.
func TestFillPopulatesRefFingerprintsForMethodCall(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Validator struct{}\n" +
			"func (v Validator) Check(n int) bool { return n > 0 }\n\n" +
			"func Login(v Validator, n int) bool {\n\treturn v.Check(n)\n}\n",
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
	check, ok := ix.Lookup("x.Validator.Check")
	if !ok {
		t.Fatal("x.Validator.Check should be indexed")
	}
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("want no notes, got %v", notes)
	}
	got := filled[0].Symbols[0]
	if len(got.RefFingerprints) != 1 || got.RefFingerprints["x.Validator.Check"] != check.Fingerprint {
		t.Fatalf("got RefFingerprints %+v, want {x.Validator.Check: %q}", got.RefFingerprints, check.Fingerprint)
	}
}

// TestFillPopulatesRefFingerprintsForSubRangedSymbol checks the
// ordinary case: a sub-ranged symbol whose one (and only) statement
// is the sub-range itself still gets its real reference tracked --
// see TestFillScopesRefFingerprintsToSubField/ToSubStmts below for
// the case that actually distinguishes "scoped to the sub-range" from
// "the whole body," which this fixture's single-statement function
// cannot.
func TestFillPopulatesRefFingerprintsForSubRangedSymbol(t *testing.T) {
	ix := refIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Login", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("want no notes, got %v", notes)
	}
	got := filled[0].Symbols[0]
	if len(got.RefFingerprints) != 1 {
		t.Fatalf("want RefFingerprints populated for a sub-ranged symbol too, got %+v", got.RefFingerprints)
	}
}

// engineWithTwoFieldsFixture builds an index for the real bug a
// third gin field-test round found: New sets two fields in one
// composite literal, only one of which reads a package-level const
// -- RefFingerprints computed from New's *whole* body (unscoped)
// attached that const to both fields' own refs regardless of which
// field actually touched it, so changing it flagged every requirement
// linked to any field of New, defeating sub_field's whole point.
func engineWithTwoFieldsFixture(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"const MaxUpload = 32 << 20\n\n" +
			"type Engine struct {\n\tRedirectTrailingSlash bool\n\tMaxMultipartMemory int64\n}\n\n" +
			"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tMaxMultipartMemory: MaxUpload,\n\t}\n}\n",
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

func TestFillScopesRefFingerprintsToSubField(t *testing.T) {
	ix := engineWithTwoFieldsFixture(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash"},
		}},
		{Req: "O-2", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "MaxMultipartMemory"},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("want no notes, got %v", notes)
	}
	redirect := filled[0].Symbols[0]
	if len(redirect.RefFingerprints) != 0 {
		t.Fatalf("RedirectTrailingSlash does not itself reference MaxUpload, want no RefFingerprints, got %+v", redirect.RefFingerprints)
	}
	memory := filled[1].Symbols[0]
	if _, ok := memory.RefFingerprints["x.MaxUpload"]; !ok || len(memory.RefFingerprints) != 1 {
		t.Fatalf("MaxMultipartMemory's own value is MaxUpload, want RefFingerprints == {x.MaxUpload: ...}, got %+v", memory.RefFingerprints)
	}
}

// TestFillPopulatesInitFingerprintForVar is the real gin case a
// fourth field-test round found: a var overwritten by an init()
// function in a different file. Fill must capture that override's
// own fingerprint, not just the var's own declared initializer.
func TestFillPopulatesInitFingerprintForVar(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"body.go":  "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
		"extra.go": "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n",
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
	want, err := ix.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if want == "" {
		t.Fatal("test fixture should have a real override to capture")
	}

	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.NotFoundBody", Role: store.Implements},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("want no notes, got %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.InitFingerprint != want {
		t.Fatalf("got InitFingerprint %q, want the index's own %q", got.InitFingerprint, want)
	}
}
