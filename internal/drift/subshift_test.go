package drift

import (
	"testing"

	"specpin.dev/specpin/internal/store"
)

var shiftReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Default installs the Logger and Recovery middleware.", Quote: "Default installs the Logger and Recovery middleware."},
}

const shiftReply = `{"items":[{"req":"O-1","status":"implemented","how":"Installs Logger and Recovery via Use.","symbols":[{"id":"x.Default","role":"implements","sub_stmts":[2,2]}]}]}`

const shiftSrc = "package x\n\n" +
	"type Engine struct{}\n" +
	"func (*Engine) Use(mw ...func()) {}\n\n" +
	"func Logger() func() { return func() {} }\n" +
	"func Recovery() func() { return func() {} }\n\n" +
	"func New() *Engine { return &Engine{} }\n\n" +
	"func Default() *Engine {\n" +
	"\tengine := New()\n" +
	"\tengine.Use(Logger(), Recovery())\n" +
	"\treturn engine\n" +
	"}\n"

// TestSubStmtsSurvivesAnUnrelatedShiftThenStillCatchesRealDrift is
// G60's own fix, end to end -- gin's real "N1" shape (tenth field-test
// round): a SubStmts anchor's own stored position shifts whenever a
// whole statement is inserted or removed anywhere before it, a long-
// accepted residual limit. Before this fix, that shift alone falsely
// flagged O-1 as changed (step 1) with no blame, AND once acked,
// permanently anchored the link to the WRONG, now-shifted-in
// statement -- so a later, genuinely real drift (dropping Recovery)
// went completely unwatched (step 3), silently anchored to
// `engine := New()` instead. All three steps must now behave
// correctly: step 1 stays ok (the content merely moved), step 2 has
// nothing to ack, and step 3 correctly reports changed with blame
// landing on the commit that actually dropped Recovery.
func TestSubStmtsSurvivesAnUnrelatedShiftThenStillCatchesRealDrift(t *testing.T) {
	st, r, _ := setup(t, shiftSrc, shiftReqs, shiftReply)

	// Step 1: a harmless statement inserted BEFORE the anchor shifts
	// it from position 2 to position 3 -- the content itself never
	// changed.
	r.Write("f.go", "package x\n\n"+
		"type Engine struct{}\n"+
		"func (*Engine) Use(mw ...func()) {}\n\n"+
		"func Logger() func() { return func() {} }\n"+
		"func Recovery() func() { return func() {} }\n\n"+
		"func New() *Engine { return &Engine{} }\n\n"+
		"func Default() *Engine {\n"+
		"\tengine := New()\n"+
		"\t_ = 1\n"+
		"\tengine.Use(Logger(), Recovery())\n"+
		"\treturn engine\n"+
		"}\n")
	r.Commit("insert a harmless line above the anchor")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("step 1: a pure positional shift, content unchanged, should stay ok, got %v", got)
	}

	// Step 2: nothing changed, so there is nothing to ack.
	if _, err := Ack(st, "doc", "O-1", "", false, t0); err == nil {
		t.Fatal("step 2: want ErrAckNothingChanged, got nil error")
	}

	// Step 3: a REAL drift -- Recovery dropped -- on top of the same
	// shift. The anchor's own stored position ([2,2], never touched
	// by step 2 since nothing was acked) now sits on `engine := New()`
	// after the shift; this must not be mistaken for that statement's
	// own content having changed.
	r.Write("f.go", "package x\n\n"+
		"type Engine struct{}\n"+
		"func (*Engine) Use(mw ...func()) {}\n\n"+
		"func Logger() func() { return func() {} }\n"+
		"func Recovery() func() { return func() {} }\n\n"+
		"func New() *Engine { return &Engine{} }\n\n"+
		"func Default() *Engine {\n"+
		"\tengine := New()\n"+
		"\t_ = 1\n"+
		"\tengine.Use(Logger())\n"+
		"\treturn engine\n"+
		"}\n")
	dropCommit := r.Commit("drop Recovery")

	final, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, final, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("step 3: dropping Recovery is a real drift, got %v", req.State)
	}
	if len(req.Symbols) != 1 {
		t.Fatalf("got %+v", req.Symbols)
	}
	found := false
	for _, c := range req.Symbols[0].Commits {
		if c.SHA == dropCommit {
			found = true
		}
	}
	if !found {
		t.Fatalf("want blame to include the commit that actually dropped Recovery (%s), got %+v", dropCommit, req.Symbols[0].Commits)
	}
}

// TestSubStmtsTrustsStalePositionForAnOrdinaryInPlaceEdit is the
// control: with nothing shifted at all, an ordinary edit to the
// anchored statement itself must keep blaming exactly that statement,
// not fall back to the whole function -- G60 must not regress the
// common case while fixing the shift one.
func TestSubStmtsTrustsStalePositionForAnOrdinaryInPlaceEdit(t *testing.T) {
	st, r, _ := setup(t, shiftSrc, shiftReqs, shiftReply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct{}\n"+
		"func (*Engine) Use(mw ...func()) {}\n\n"+
		"func Logger() func() { return func() {} }\n"+
		"func Recovery() func() { return func() {} }\n\n"+
		"func New() *Engine { return &Engine{} }\n\n"+
		"func Default() *Engine {\n"+
		"\tengine := New()\n"+
		"\tengine.Use(Logger())\n"+
		"\treturn engine\n"+
		"}\n")
	dropCommit := r.Commit("drop Recovery, nothing shifted")

	final, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, final, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if req.Symbols[0].SubLines == nil {
		t.Fatalf("an ordinary in-place edit, nothing shifted, should still blame its own precise line, got no SubLines")
	}
	found := false
	for _, c := range req.Symbols[0].Commits {
		if c.SHA == dropCommit {
			found = true
		}
	}
	if !found {
		t.Fatalf("want blame to include %s, got %+v", dropCommit, req.Symbols[0].Commits)
	}
}
