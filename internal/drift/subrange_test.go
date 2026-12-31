package drift

import (
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

var subRangeReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Minimum length is checked.", Quote: "Minimum length is checked."},
	{ID: "O-2", Kind: "outcome", Text: "Maximum length is checked.", Quote: "Maximum length is checked."},
}

const subRangeReply = `{"items":[
	{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[1,1]}]},
	{"req":"O-2","status":"implemented","how":"Checks the maximum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[2,2]}]}
]}`

const subRangeSrc = "package x\n\nfunc Register() bool {\n\tminLen := 10\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n"

// TestSubRangeOnlyFlagsItsOwnLines reproduces the bug report's "one
// edit flagged four requirements": two requirements link to different
// sub-ranges of the same function; editing one range's own line must
// flag only that requirement, leaving the other ok.
func TestSubRangeOnlyFlagsItsOwnLines(t *testing.T) {
	st, r, _ := setup(t, subRangeSrc, subRangeReqs, subRangeReply)

	r.Write("f.go", "package x\n\nfunc Register() bool {\n\tminLen := 100\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("O-1's own line changed: got %v, want changed", got)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqOK {
		t.Fatalf("O-2's line is untouched: got %v, want ok", got)
	}
}

// TestSubRangeStableWhenUnrelatedLineChangesOutsideFunction checks that
// editing a completely different function leaves a sub-ranged link
// alone.
func TestSubRangeStableWhenUnrelatedLineChangesOutsideFunction(t *testing.T) {
	src := subRangeSrc + "\nfunc Unrelated() int {\n\treturn 1\n}\n"
	st, r, _ := setup(t, src, subRangeReqs, subRangeReply)

	r.Write("f.go", subRangeSrc+"\nfunc Unrelated() int {\n\treturn 2\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("got %v, want ok", got)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqOK {
		t.Fatalf("got %v, want ok", got)
	}
}

// TestSubRangeFollowsSymbolMove checks that a pure rename (no other
// edit -- drift's "moved" is keyed on an unchanged whole-symbol
// fingerprint under a different ID, the same way TestRenameIsMoved
// checks it for a plain symbol) still reports moved, not changed, for
// a sub-ranged link: a whole-fingerprint match guarantees the
// sub-range's own content (and so its own fingerprint, re-anchored to
// the new ID's current StartLine) is unchanged too.
func TestSubRangeFollowsSymbolMove(t *testing.T) {
	reqs := []store.Requirement{subRangeReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[1,1]}]}]}`
	st, r, _ := setup(t, subRangeSrc, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Enroll() bool {\n\tminLen := 10\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMoved {
		t.Fatalf("got %v, want moved", req.State)
	}
	if len(req.Symbols) != 1 || req.Symbols[0].ID != "x.Enroll" {
		t.Fatalf("got %+v", req.Symbols)
	}
}

// TestSubRangeMissingStatementCountsAsChanged checks the "occasional
// false positive, never a false negative" rule: if the function
// shrinks enough that the sub-range no longer resolves at all
// (FingerprintRange itself errors), that counts as changed rather than
// failing verify outright.
func TestSubRangeMissingStatementCountsAsChanged(t *testing.T) {
	reqs := []store.Requirement{subRangeReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[1,1]}]}]}`
	st, r, _ := setup(t, subRangeSrc, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Register() bool {\n\treturn true\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("got %v, want changed", got)
	}
}

// TestBuildCodeComparisonUsesSubRange checks that the Drift proof
// screen's old/new code is exactly as narrow as the link itself: just
// O-1's own line, not maxLen's line or the function's signature/brace.
func TestBuildCodeComparisonUsesSubRange(t *testing.T) {
	reqs := []store.Requirement{subRangeReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[1,1]}]}]}`
	st, r, _ := setup(t, subRangeSrc, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Register() bool {\n\tminLen := 100\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")
	r.Commit("widen minLen")

	cmp, err := BuildCodeComparison(st, r.Dir, "doc", "O-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmp.OldCode, "minLen := 10") || strings.Contains(cmp.OldCode, "maxLen") || strings.Contains(cmp.OldCode, "func Register") {
		t.Fatalf("old code should be only O-1's own line, got %q", cmp.OldCode)
	}
	if !strings.Contains(cmp.NewCode, "minLen := 100") || strings.Contains(cmp.NewCode, "maxLen") {
		t.Fatalf("new code should be only O-1's own line, got %q", cmp.NewCode)
	}
}

// TestAckPreservesSubRange checks that acking a changed sub-ranged
// symbol keeps it sub-ranged afterward, rather than silently reverting
// to whole-symbol tracking: an unrelated edit elsewhere in the same
// function, made *after* the ack, must still not drift it.
func TestAckPreservesSubRange(t *testing.T) {
	reqs := []store.Requirement{subRangeReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[1,1]}]}]}`
	st, r, _ := setup(t, subRangeSrc, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Register() bool {\n\tminLen := 100\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")
	r.Commit("widen minLen")

	before, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if reqByID(t, before, "O-1").State != ReqChanged {
		t.Fatal("setup should have produced a changed requirement")
	}

	if _, err := Ack(st, "doc", "O-1", "intentional", false, t0); err != nil {
		t.Fatal(err)
	}

	after, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, after, "O-1").State; got != ReqOK {
		t.Fatalf("acking should go clean: got %v", got)
	}

	// An edit to a different line of the same function, after the ack,
	// must not drift O-1 -- it would, if ack had dropped the sub-range
	// back to whole-symbol tracking.
	r.Write("f.go", "package x\n\nfunc Register() bool {\n\tminLen := 100\n\tmaxLen := 99\n\treturn minLen < maxLen\n}\n")
	r.Commit("change maxLen, unrelated to O-1")

	final, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, final, "O-1").State; got != ReqOK {
		t.Fatalf("an unrelated edit after ack should not drift a sub-ranged requirement: got %v", got)
	}
}

// TestExplainInputNarrowsToSubRange checks that --explain's own prompt
// builder, like BuildCodeComparison, sends only a sub-ranged symbol's
// own lines to the agent, not the whole function -- less irrelevant
// context, not just a narrower display.
func TestExplainInputNarrowsToSubRange(t *testing.T) {
	reqs := []store.Requirement{subRangeReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x.Register","role":"implements","sub_stmts":[1,1]}]}]}`
	st, r, _ := setup(t, subRangeSrc, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Register() bool {\n\tminLen := 100\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")
	r.Commit("widen minLen")

	d, err := st.Doc("doc")
	if err != nil {
		t.Fatal(err)
	}
	baseline := d.Baseline()
	curReqs, err := st.Requirements("doc", baseline.N)
	if err != nil {
		t.Fatal(err)
	}
	ls := d.ApprovedLinkSet()
	all, err := st.LinkItems("doc", ls.K)
	if err != nil {
		t.Fatal(err)
	}
	items := byReq(all)

	ix := buildIndex(t, r.Dir)
	oldIx, err := codeindex.BuildAt(r.Dir, ls.Commit)
	if err != nil {
		t.Fatal(err)
	}
	rr := checkRequirement(curReqs[0], items, nil, ix, nil, nil)

	in, _, _ := buildExplainInput(rr, items["O-1"], always(oldIx), ix, nil)
	if !strings.Contains(in.OldCode, "minLen := 10") || strings.Contains(in.OldCode, "maxLen") || strings.Contains(in.OldCode, "func Register") {
		t.Fatalf("old code should be only O-1's own line, got %q", in.OldCode)
	}
	if !strings.Contains(in.NewCode, "minLen := 100") || strings.Contains(in.NewCode, "maxLen") {
		t.Fatalf("new code should be only O-1's own line, got %q", in.NewCode)
	}
}

// TestSubStmtsCatchesLaterReassignment is the real gin case a fifth
// field-test round found, end to end: New's sub_stmts anchor selects
// the statement building the struct literal; a later statement
// outside that range reassigns one of its fields. The selected
// statement's own text never changes, but the field's effective
// value does, and a requirement linked via sub_stmts must still flag
// -- the same fix sub_field already had (G23), now also for
// sub_stmts.
func TestSubStmtsCatchesLaterReassignment(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Trailing-slash redirect defaults on.", Quote: "Trailing-slash redirect defaults on."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_stmts":[1,1]}]}]}`
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"override\"\n" +
		"\treturn engine\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct{ SecureJSONPrefix string }\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n"+
		"\tengine.SecureJSONPrefix = \"changed-override\"\n"+
		"\treturn engine\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("the out-of-range override's own value changed even though the selected statement's did not: got %v, want changed", got)
	}
}
