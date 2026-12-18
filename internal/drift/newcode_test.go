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
	if ref.OutsideCallsFingerprint == "" {
		t.Fatalf("want OutsideCallsFingerprint tracked (engine := New() is outside the narrowed statement 2 anchor and is call-shaped), got empty")
	}
	if ref.AnchorStmtTotal != 3 {
		t.Fatalf("want AnchorStmtTotal 3 (engine := New(); engine.Use(...); return engine), got %d", ref.AnchorStmtTotal)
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
	if !req.Symbols[0].OutsideAnchorChanged {
		t.Fatalf("want OutsideAnchorChanged true")
	}
}

// TestCheckSymbolIgnoresUnrelatedEditsInsideNarrowedAnchor is the
// control: with nothing changed outside the narrowed anchor, the
// requirement must stay ok, not perpetually flagged just for having
// an AnchorStmtCount/AnchorStmtTotal on record.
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
	if req.Symbols[0].OutsideAnchorChanged {
		t.Fatalf("want OutsideAnchorChanged false")
	}
}

var removedCheckReqs = []store.Requirement{
	{ID: "FR-4", Kind: "outcome", Text: "combineHandlers merges the engine's own handlers with the route's own.", Quote: "combineHandlers merges the engine's own handlers with the route's own."},
}

const removedCheckReply = `{"items":[{"req":"FR-4","status":"implemented","how":"Merges via make().","symbols":[{"id":"x.combineHandlers","role":"implements","sub_stmts":[2,2]}]}]}`

const removedCheckSrc = "package x\n\n" +
	"func combineHandlers(n, m int) []int {\n" +
	"\tif n+m > 100 {\n" + // the "too many handlers" check -- an if-block, not call-shaped
	"\t\tpanic(\"too many handlers\")\n" +
	"\t}\n" +
	"\tmerged := make([]int, n+m)\n" + // the anchor
	"\treturn merged\n" +
	"}\n"

// TestCheckSymbolFlagsNonCallStatementRemovedOutsideNarrowedAnchor is
// gin's own tenth round, S7/S10, end to end: a validation check
// removed from OUTSIDE an already-narrowed anchor must be caught even
// though it is an IF block, not a call -- AnchorStmtCount's own
// call-only metric (G55) can never see it appear or disappear, only
// AnchorStmtTotal's own total count (G63) can. The anchor's own
// content (make(...)) is untouched, just shifted up one position --
// G60 must still correctly re-anchor it, not confuse the shift itself
// with the real removal.
func TestCheckSymbolFlagsNonCallStatementRemovedOutsideNarrowedAnchor(t *testing.T) {
	st, r, _ := setup(t, removedCheckSrc, removedCheckReqs, removedCheckReply)

	r.Write("f.go", "package x\n\n"+
		"func combineHandlers(n, m int) []int {\n"+
		"\tmerged := make([]int, n+m)\n"+ // the check removed; make()'s own content untouched
		"\treturn merged\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "FR-4")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if len(req.Symbols) != 1 || !req.Symbols[0].OutsideAnchorChanged {
		t.Fatalf("got %+v, want OutsideAnchorChanged true", req.Symbols)
	}
}

// TestCheckSymbolIgnoresHarmlessNonCallInsertionOutsideNarrowedAnchor
// is the control -- and the regression guard for the FULL
// content-fingerprint design this project tried and rejected: a
// harmless NON-call statement inserted above the anchor (the exact
// shape of gin's own N1/S1) must stay ok. G60 already re-anchors the
// shift; AnchorStmtCount's own call-only metric never even notices a
// non-call insertion; AnchorStmtTotal only fires on a DECREASE, never
// an increase, so the shift itself (a pure INCREASE here) must not
// also trip it.
func TestCheckSymbolIgnoresHarmlessNonCallInsertionOutsideNarrowedAnchor(t *testing.T) {
	st, r, _ := setup(t, removedCheckSrc, removedCheckReqs, removedCheckReply)

	r.Write("f.go", "package x\n\n"+
		"func combineHandlers(n, m int) []int {\n"+
		"\tif n+m > 100 {\n"+
		"\t\tpanic(\"too many handlers\")\n"+
		"\t}\n"+
		"\t_ = 1\n"+ // a harmless insertion, shifting the anchor down one
		"\tmerged := make([]int, n+m)\n"+
		"\treturn merged\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "FR-4")
	if req.State != ReqOK {
		t.Fatalf("got %v, want ok (a harmless insertion, G60's own shift case)", req.State)
	}
}

var editedCallCheckReqs = []store.Requirement{
	{ID: "FR-9", Kind: "outcome", Text: "AbortWithStatusJSON aborts the chain and writes the given status.", Quote: "AbortWithStatusJSON aborts the chain and writes the given status."},
}

const editedCallCheckReply = `{"items":[{"req":"FR-9","status":"implemented","how":"Writes JSON via writeJSON.","symbols":[{"id":"x.AbortWithStatusJSON","role":"implements","sub_stmts":[2,2]}]}]}`

const editedCallCheckSrc = "package x\n\n" +
	"func assert1(ok bool, msg string) {}\n" +
	"func writeJSON(code int) {}\n\n" +
	"func AbortWithStatusJSON(code int) {\n" +
	"\tassert1(code < 500, \"bad status\")\n" + // outside the anchor, call-shaped
	"\twriteJSON(code)\n" + // the anchor
	"}\n"

// TestCheckSymbolFlagsCallContentEditedInPlaceOutsideNarrowedAnchor is
// gin's own tenth round, Y3, end to end: a limit check's own
// comparison operator edited in place outside an already-narrowed
// anchor -- the SAME call statement, the SAME total count, so neither
// AnchorStmtCount/OutsideCallsFingerprint's old bare-count form nor
// AnchorStmtTotal (G63) ever saw it; the anchor's own content
// (writeJSON(code)) is completely untouched.
func TestCheckSymbolFlagsCallContentEditedInPlaceOutsideNarrowedAnchor(t *testing.T) {
	st, r, _ := setup(t, editedCallCheckSrc, editedCallCheckReqs, editedCallCheckReply)

	r.Write("f.go", "package x\n\n"+
		"func assert1(ok bool, msg string) {}\n"+
		"func writeJSON(code int) {}\n\n"+
		"func AbortWithStatusJSON(code int) {\n"+
		"\tassert1(code <= 500, \"bad status\")\n"+ // < changed to <=, same call, same count
		"\twriteJSON(code)\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "FR-9")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if len(req.Symbols) != 1 || !req.Symbols[0].OutsideAnchorChanged {
		t.Fatalf("got %+v, want OutsideAnchorChanged true", req.Symbols)
	}
}

// TestCheckSymbolFlagsCallReplacedByNoOpOutsideNarrowedAnchor is
// gin's own tenth round, Y4/Y5, end to end: a call outside the
// narrowed anchor swapped for a harmless non-call statement -- the
// TOTAL statement count unchanged (so G63's own AnchorStmtTotal
// decrease check never fires), but the call itself is gone, which
// OutsideCallsFingerprint's content-based set must still catch.
func TestCheckSymbolFlagsCallReplacedByNoOpOutsideNarrowedAnchor(t *testing.T) {
	st, r, _ := setup(t, editedCallCheckSrc, editedCallCheckReqs, editedCallCheckReply)

	r.Write("f.go", "package x\n\n"+
		"func assert1(ok bool, msg string) {}\n"+
		"func writeJSON(code int) {}\n\n"+
		"func AbortWithStatusJSON(code int) {\n"+
		"\t_ = code\n"+ // assert1(...) removed outright, replaced by a no-op; same total count
		"\twriteJSON(code)\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "FR-9")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if len(req.Symbols) != 1 || !req.Symbols[0].OutsideAnchorChanged {
		t.Fatalf("got %+v, want OutsideAnchorChanged true", req.Symbols)
	}
}

// TestCheckSymbolIgnoresUnrelatedCallOutsideNarrowedAnchorWhenUnedited
// is the control: with the call outside the anchor left completely
// untouched, the requirement must stay ok.
func TestCheckSymbolIgnoresUnrelatedCallOutsideNarrowedAnchorWhenUnedited(t *testing.T) {
	st, r, _ := setup(t, editedCallCheckSrc, editedCallCheckReqs, editedCallCheckReply)

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "FR-9")
	if req.State != ReqOK {
		t.Fatalf("got %v, want ok", req.State)
	}
	if req.Symbols[0].OutsideAnchorChanged {
		t.Fatalf("want OutsideAnchorChanged false")
	}
}
