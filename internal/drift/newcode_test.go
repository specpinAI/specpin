package drift

import (
	"testing"

	"specpin.dev/specpin/internal/store"
)

var defaultMiddlewareReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Default installs the Logger middleware.", Quote: "Default installs the Logger middleware."},
}

const defaultMiddlewareReply = `{"items":[{"req":"O-1","status":"implemented","how":"Installs Logger via Use.","symbols":[{"id":"x.Default","role":"implements"}]}]}`

const defaultMiddlewareSrc = "package x\n\n" +
	"type Engine struct{}\n" +
	"func (*Engine) Use(mw ...func()) {}\n" +
	"func (*Engine) GET(path string, h func()) {}\n\n" +
	"func Logger() func() { return func() {} }\n" +
	"func Recovery() func() { return func() {} }\n" +
	"func AdminHandler() {}\n\n" +
	"func New() *Engine { return &Engine{} }\n\n" +
	"func Default() *Engine {\n" +
	"\tengine := New()\n" +
	"\tengine.Use(Logger(), Recovery())\n" +
	"\treturn engine\n" +
	"}\n"

// TestCheckSymbolFlagsNewCallStatementAddedOutsideNarrowedAnchor is
// gin's own H10, end to end: Default's whole-symbol link auto-narrows
// (G49) to its one Use(Logger(), Recovery()) statement, then later an
// unrelated admin route is wired into Default's body with a brand-new
// call statement -- the narrowed statement itself never changes, so
// before G55 this went completely unwatched.
func TestCheckSymbolFlagsNewCallStatementAddedOutsideNarrowedAnchor(t *testing.T) {
	st, r, _ := setup(t, defaultMiddlewareSrc, defaultMiddlewareReqs, defaultMiddlewareReply)

	items, err := st.LinkItems("doc", 1)
	if err != nil {
		t.Fatal(err)
	}
	ref := items[0].Symbols[0]
	if ref.SubStmts == nil || *ref.SubStmts != [2]int{2, 2} {
		t.Fatalf("want auto-narrowed to statement 2 (engine.Use(...)), got SubStmts %+v", ref.SubStmts)
	}
	if ref.AnchorStmtCount != 2 {
		t.Fatalf("want AnchorStmtCount 2 (engine := New(); engine.Use(...)), got %d", ref.AnchorStmtCount)
	}

	r.Write("f.go", "package x\n\n"+
		"type Engine struct{}\n"+
		"func (*Engine) Use(mw ...func()) {}\n"+
		"func (*Engine) GET(path string, h func()) {}\n\n"+
		"func Logger() func() { return func() {} }\n"+
		"func Recovery() func() { return func() {} }\n"+
		"func AdminHandler() {}\n\n"+
		"func New() *Engine { return &Engine{} }\n\n"+
		"func Default() *Engine {\n"+
		"\tengine := New()\n"+
		"\tengine.Use(Logger(), Recovery())\n"+
		"\tengine.GET(\"/admin\", AdminHandler)\n"+
		"\treturn engine\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if len(req.Symbols) != 1 || req.Symbols[0].State != SymChanged {
		t.Fatalf("got %+v", req.Symbols)
	}
	if !req.Symbols[0].NewCodeOutsideAnchor {
		t.Fatalf("want NewCodeOutsideAnchor true")
	}
}

// TestCheckSymbolIgnoresUnrelatedEditsInsideNarrowedAnchor is the
// control: with nothing added outside the narrowed anchor, the
// requirement must stay ok, not perpetually flagged just for having
// an AnchorStmtCount on record.
func TestCheckSymbolIgnoresUnrelatedEditsInsideNarrowedAnchor(t *testing.T) {
	st, r, _ := setup(t, defaultMiddlewareSrc, defaultMiddlewareReqs, defaultMiddlewareReply)

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("got %v, want ok", req.State)
	}
	if req.Symbols[0].NewCodeOutsideAnchor {
		t.Fatalf("want NewCodeOutsideAnchor false")
	}
}
