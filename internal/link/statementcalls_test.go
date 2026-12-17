package link

import (
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// defaultWithUseIndex builds an index with a Default func whose body
// has two distinct calls (New, then engine.Use) -- the real gin
// shape: a whole-symbol link on Default flagging on any edit to it,
// not just the one statement a "default middleware" requirement
// actually concerns.
func defaultWithUseIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct{}\n" +
			"func (*Engine) Use() {}\n\n" +
			"func New() *Engine { return &Engine{} }\n\n" +
			"func Default() *Engine {\n" +
			"\tengine := New()\n" +
			"\tengine.Use()\n" +
			"\treturn engine\n" +
			"}\n",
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

// TestFillAutoNarrowsWholeSymbolLinkToOneStatementWhenUnambiguous is
// the real gin finding: a whole-symbol link on Default flagged on any
// edit to it, since nothing told drift the requirement only concerns
// the one engine.Use(...) call. When the requirement's own text
// unambiguously names exactly one of Default's own calls, Fill now
// narrows to that one statement itself.
func TestFillAutoNarrowsWholeSymbolLinkToOneStatementWhenUnambiguous(t *testing.T) {
	ix := defaultWithUseIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Default", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Default registers middleware via Use.", Quote: "Default registers middleware via Use."},
	}
	filled, notes := Fill(items, reqs, ix)
	if len(notes) != 0 {
		t.Fatalf("auto-narrowing should not itself produce a note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{2, 2} {
		t.Fatalf("want auto-narrowed to statement 2 (engine.Use()), got SubStmts %+v", got.SubStmts)
	}
	wantFP, err := ix.FingerprintRange("x.Default", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.SubFingerprint != wantFP {
		t.Fatalf("got SubFingerprint %q, want the range's own %q", got.SubFingerprint, wantFP)
	}
}

// TestFillDoesNotAutoNarrowWholeSymbolLinkWhenNoCallClearlyMatches is
// the control: when the requirement's own text names neither call
// clearly, Fill must stay at the whole-symbol anchor rather than
// guess.
func TestFillDoesNotAutoNarrowWholeSymbolLinkWhenNoCallClearlyMatches(t *testing.T) {
	ix := defaultWithUseIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Default", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A default engine is returned.", Quote: "A default engine is returned."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts != nil {
		t.Fatalf("want no auto-narrow (neither call is clearly named), got SubStmts %+v", got.SubStmts)
	}
}

// TestFillDoesNotAutoNarrowWholeSymbolLinkWhenAgentGaveSubStmts checks
// that this new whole-symbol narrowing never fires once the agent
// already gave its own sub_stmts (or sub_field) -- only a true,
// un-narrowed whole-symbol link is eligible.
func TestFillDoesNotAutoNarrowWholeSymbolLinkWhenAgentGaveSubStmts(t *testing.T) {
	ix := defaultWithUseIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Default", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Default registers middleware via Use.", Quote: "Default registers middleware via Use."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{1, 1} {
		t.Fatalf("want the agent's own sub_stmts preserved, got %+v", got.SubStmts)
	}
}

// defaultWithMiddlewareIndex builds an index with a Default func
// whose middleware-installing statement passes named functions as
// arguments (engine.Use(Logger(), Recovery())) -- the real gin shape
// a field-testing round found: the "default middleware" requirement
// names the middleware functions themselves, not the Use call that
// installs them.
func defaultWithMiddlewareIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct{}\n" +
			"func (*Engine) Use(mw ...func()) {}\n\n" +
			"func Logger() func() { return func() {} }\n" +
			"func Recovery() func() { return func() {} }\n\n" +
			"func New() *Engine { return &Engine{} }\n\n" +
			"func Default() *Engine {\n" +
			"\tengine := New()\n" +
			"\tengine.Use(Logger(), Recovery())\n" +
			"\treturn engine\n" +
			"}\n",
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

// TestFillAutoNarrowsWholeSymbolLinkByCallArgumentName is the real
// gin case (O-1) end to end: the requirement's own text names Logger,
// an argument to the Use(...) call, not Use itself -- StatementCallNames'
// own argument-name matching must still narrow to that one statement.
func TestFillAutoNarrowsWholeSymbolLinkByCallArgumentName(t *testing.T) {
	ix := defaultWithMiddlewareIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Default", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Default installs the Logger middleware.", Quote: "Default installs the Logger middleware."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{2, 2} {
		t.Fatalf("want auto-narrowed to statement 2 (engine.Use(Logger(), Recovery())), got SubStmts %+v", got.SubStmts)
	}
}
