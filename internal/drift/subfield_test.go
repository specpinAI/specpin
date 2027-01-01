package drift

import (
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

var subFieldReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Trailing-slash redirect defaults on.", Quote: "Trailing-slash redirect defaults on."},
	{ID: "O-2", Kind: "outcome", Text: "Forwarding by client IP defaults on.", Quote: "Forwarding by client IP defaults on."},
}

const subFieldReply = `{"items":[
	{"req":"O-1","status":"implemented","how":"Defaults the redirect on.","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]},
	{"req":"O-2","status":"implemented","how":"Defaults client-IP forwarding on.","symbols":[{"id":"x.New","role":"implements","sub_field":"ForwardedByClientIP"}]}
]}`

const subFieldSrc = "package x\n\n" +
	"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
	"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n"

// TestSubFieldOnlyFlagsItsOwnField is the real motivating case (0003
// Round 9): two requirements each name one field set by the very same
// statement -- sub_stmts cannot tell them apart, but sub_field can.
// Editing one field's own value must flag only that requirement.
func TestSubFieldOnlyFlagsItsOwnField(t *testing.T) {
	st, r, _ := setup(t, subFieldSrc, subFieldReqs, subFieldReply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("O-1's own field changed: got %v, want changed", got)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqOK {
		t.Fatalf("O-2's field is untouched: got %v, want ok", got)
	}
}

// TestSubFieldStableWhenUnrelatedFieldChanges mirrors
// TestSubRangeStableWhenUnrelatedLineChangesOutsideFunction, at field
// granularity instead of statement granularity: both fields are set
// by the same statement, so this also proves sub_field is narrower
// than sub_stmts, not just narrower than the whole symbol.
func TestSubFieldStableWhenUnrelatedFieldChanges(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	st, r, _ := setup(t, subFieldSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  false,\n\t}\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("a sibling field in the very same statement changed; O-1 names a different field, got %v, want ok", got)
	}
}

// TestSubFieldFollowsSymbolMove mirrors TestSubRangeFollowsSymbolMove.
func TestSubFieldFollowsSymbolMove(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	st, r, _ := setup(t, subFieldSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func Default() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMoved {
		t.Fatalf("got %v, want moved", req.State)
	}
	if len(req.Symbols) != 1 || req.Symbols[0].ID != "x.Default" {
		t.Fatalf("got %+v", req.Symbols)
	}
}

// TestSubFieldNotFoundCountsAsChanged mirrors
// TestSubRangeMissingStatementCountsAsChanged: a renamed or removed
// field (selectField can no longer find it) counts as changed, never
// an error.
func TestSubFieldNotFoundCountsAsChanged(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	st, r, _ := setup(t, subFieldSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tForwardedByClientIP bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tForwardedByClientIP: true,\n\t}\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("got %v, want changed", got)
	}
}

// TestBuildCodeComparisonUsesSubField mirrors TestBuildCodeComparisonUsesSubRange.
func TestBuildCodeComparisonUsesSubField(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	st, r, _ := setup(t, subFieldSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")
	r.Commit("flip RedirectTrailingSlash")

	cmp, err := BuildCodeComparison(st, r.Dir, "doc", "O-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmp.OldCode, "RedirectTrailingSlash: true") || strings.Contains(cmp.OldCode, "ForwardedByClientIP") || strings.Contains(cmp.OldCode, "func New") {
		t.Fatalf("old code should be only O-1's own field, got %q", cmp.OldCode)
	}
	if !strings.Contains(cmp.NewCode, "RedirectTrailingSlash: false") || strings.Contains(cmp.NewCode, "ForwardedByClientIP") {
		t.Fatalf("new code should be only O-1's own field, got %q", cmp.NewCode)
	}
}

// TestAckPreservesSubField mirrors TestAckPreservesSubRange -- the
// exact oversight the original sub_stmts comment warns was "caught
// only by actually re-checking this path after shipping, not by any
// test written then." Written up front here instead.
func TestAckPreservesSubField(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	st, r, _ := setup(t, subFieldSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")
	r.Commit("flip RedirectTrailingSlash")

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

	// An edit to the sibling field, after the ack, must not drift
	// O-1 -- it would, if ack had dropped the field anchor back to
	// whole-symbol tracking.
	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  false,\n\t}\n}\n")
	r.Commit("flip ForwardedByClientIP too, unrelated to O-1")

	final, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, final, "O-1").State; got != ReqOK {
		t.Fatalf("an unrelated field changing after ack should not drift a field-anchored requirement: got %v", got)
	}
}

// TestExplainInputNarrowsToSubField mirrors TestExplainInputNarrowsToSubRange.
func TestExplainInputNarrowsToSubField(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	st, r, _ := setup(t, subFieldSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")
	r.Commit("flip RedirectTrailingSlash")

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
	if !strings.Contains(in.OldCode, "RedirectTrailingSlash: true") || strings.Contains(in.OldCode, "ForwardedByClientIP") || strings.Contains(in.OldCode, "func New") {
		t.Fatalf("old code should be only O-1's own field, got %q", in.OldCode)
	}
	if !strings.Contains(in.NewCode, "RedirectTrailingSlash: false") || strings.Contains(in.NewCode, "ForwardedByClientIP") {
		t.Fatalf("new code should be only O-1's own field, got %q", in.NewCode)
	}
}

// TestSubFieldCatchesLaterReassignment is the real gin case a fourth
// field-test round found, end to end: New's struct literal sets
// RedirectTrailingSlash, then a later statement in the same function
// reassigns it -- the literal's own value never changes, but the
// field's effective value does, and a requirement linked to it via
// sub_field must still flag.
func TestSubFieldCatchesLaterReassignment(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	src := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n" +
		"\tengine.RedirectTrailingSlash = false\n" +
		"\treturn engine\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n"+
		"\tengine.RedirectTrailingSlash = true\n"+ // the override's own value changes
		"\treturn engine\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("the override's own value changed even though the literal's did not: got %v, want changed", got)
	}
}

// TestExplainInputIncludesFieldOverride closes explain's own gap in
// the same scenario TestSubFieldCatchesLaterReassignment already
// proves drift catches: the override statement, not the literal, is
// what actually changed, so OldCode/NewCode must include it -- before
// this, FieldLines (and so explain's own view) pointed only at the
// literal's own, byte-identical, line, leaving the agent no way to
// see what had actually drifted.
func TestExplainInputIncludesFieldOverride(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	src := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n" +
		"\tengine.RedirectTrailingSlash = false\n" +
		"\treturn engine\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n"+
		"\tengine.RedirectTrailingSlash = true\n"+ // the override's own value changes
		"\treturn engine\n}\n")
	r.Commit("flip the override")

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
	if rr.State != ReqChanged {
		t.Fatalf("setup should have produced a changed requirement, got %v", rr.State)
	}

	in, _, _ := buildExplainInput(rr, items["O-1"], always(oldIx), ix, nil)
	if !strings.Contains(in.OldCode, "engine.RedirectTrailingSlash = false") {
		t.Fatalf("old code should include the override statement, got %q", in.OldCode)
	}
	if !strings.Contains(in.NewCode, "engine.RedirectTrailingSlash = true") {
		t.Fatalf("new code should include the override statement, got %q", in.NewCode)
	}
	// X17/G47: an override statement is just one floating line with
	// nothing around it naming which symbol it belongs to -- unlike a
	// whole function body, which is self-describing via its own
	// "func ..." line. Labeled with the symbol's own ID so the agent
	// (or a person reading the prompt) is not left guessing.
	if !strings.Contains(in.OldCode, "x.New (overridden elsewhere in the same function):") {
		t.Fatalf("old code's override statement should be labeled with its own symbol ID, got %q", in.OldCode)
	}
	if !strings.Contains(in.NewCode, "x.New (overridden elsewhere in the same function):") {
		t.Fatalf("new code's override statement should be labeled with its own symbol ID, got %q", in.NewCode)
	}
}

// TestFillBlameIncludesFieldOverrideCommit is "list the commits that
// touched them": when a later reassignment is what actually drifted,
// its own commit must show up in Commits (and so, through it,
// explain's CommitSubjects), not just whatever unrelated history
// touches the literal's own, unchanged, line.
func TestFillBlameIncludesFieldOverrideCommit(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	src := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n" +
		"\tengine.RedirectTrailingSlash = false\n" +
		"\treturn engine\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n"+
		"\tengine.RedirectTrailingSlash = true\n"+
		"\treturn engine\n}\n")
	r.Commit("flip the override")

	ix := buildIndex(t, r.Dir)
	rep, err := Check(st, ix)
	if err != nil {
		t.Fatal(err)
	}
	if err := fillBlame(st, r.Dir, &rep.Docs[0], ix); err != nil {
		t.Fatal(err)
	}
	rr := reqByID(t, rep, "O-1")
	if len(rr.Symbols) != 1 {
		t.Fatalf("want one symbol, got %+v", rr.Symbols)
	}
	found := false
	for _, c := range rr.Symbols[0].Commits {
		if c.Subject == "flip the override" {
			found = true
		}
	}
	if !found {
		t.Fatalf("want the override's own commit in Commits, got %+v", rr.Symbols[0].Commits)
	}
}

// TestSubFieldStableWhenFieldMovesOutOfLiteralWithSameEffectiveValue
// is the real gin case (X7) a seventh field-test round found: the
// field is refactored out of New's struct literal entirely, kept at
// the exact same effective value by a plain assignment -- a
// requirement linked to it via sub_field must stay ok, not flag just
// because the literal's own key disappeared.
func TestSubFieldStableWhenFieldMovesOutOfLiteralWithSameEffectiveValue(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	src := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n" +
		"\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{\n\t\tForwardedByClientIP:  true,\n\t}\n"+
		"\tengine.RedirectTrailingSlash = true\n"+ // same effective value, moved out of the literal
		"\treturn engine\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("the effective value did not change, got %v, want ok", got)
	}
}

// TestSubFieldFlagsWhenFieldMovesOutOfLiteralWithDifferentValue is the
// control: moving the field out of the literal AND changing its
// effective value must still flag.
func TestSubFieldFlagsWhenFieldMovesOutOfLiteralWithDifferentValue(t *testing.T) {
	reqs := []store.Requirement{subFieldReqs[0]}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	src := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n" +
		"\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{\n\t\tForwardedByClientIP:  true,\n\t}\n"+
		"\tengine.RedirectTrailingSlash = false\n"+ // genuinely different effective value
		"\treturn engine\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("the effective value did change, got %v, want changed", got)
	}
}

// TestSubFieldTracksAFieldAbsentFromTheLiteral is the real gin case
// (O-2, G52): "no middleware attached by default" names the Handlers
// field by implication, even though New's own literal never gives it
// a key at all. Stays ok while the field stays absent (unlike a
// whole-symbol link, an unrelated field's own edit must not flag
// this), and flags changed the moment the field actually gets a
// value -- the real drift this exists to catch.
func TestSubFieldTracksAFieldAbsentFromTheLiteral(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-2", Kind: "outcome", Text: "No middleware is attached by default.", Quote: "No middleware is attached by default."},
	}
	reply := `{"items":[{"req":"O-2","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"Handlers"}]}]}`
	src := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tHandlers []func()\n}\n\n" +
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t}\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	// An unrelated field changing must not flag O-2 at all.
	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tHandlers []func()\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t}\n}\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqOK {
		t.Fatalf("Handlers is still absent, an unrelated field changed: got %v, want ok", got)
	}

	// Handlers actually getting a value is the real drift.
	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tHandlers []func()\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tHandlers: []func(){func() {}},\n\t}\n}\n")
	rep, err = Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqChanged {
		t.Fatalf("Handlers now has a value, want changed: got %v", got)
	}
}

// TestSubFieldOnlyIgnoresUnrelatedCallRemovedElsewhereInTheFunction is
// G70: the external validation pack's own gin case Y2, end to end. A
// SubField-only ref (no SubStmts at all, New's own real shape) must
// NOT watch the WHOLE function's own set of call statements for
// G66's OutsideCallsFingerprint -- a harmless debug call removed
// anywhere in the constructor must not flag every field-narrowed
// requirement linked to it. Before G70, "no range to exclude" (0, 0)
// meant the whole function counted as "outside," so this exact
// removal flagged.
func TestSubFieldOnlyIgnoresUnrelatedCallRemovedElsewhereInTheFunction(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "New defaults the redirect on.", Quote: "New defaults the redirect on."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`
	src := "package x\n\n" +
		"type Engine struct{ RedirectTrailingSlash bool }\n\n" +
		"func debugPrintWARNINGNew() {}\n\n" +
		"func New() *Engine {\n" +
		"\tdebugPrintWARNINGNew()\n" +
		"\treturn &Engine{RedirectTrailingSlash: true}\n" +
		"}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct{ RedirectTrailingSlash bool }\n\n"+
		"func debugPrintWARNINGNew() {}\n\n"+
		"func New() *Engine {\n"+
		"\treturn &Engine{RedirectTrailingSlash: true}\n"+ // the debug call removed
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("removing an unrelated debug call is not O-1's own concern: got %v, want ok", got)
	}
}

// TestSubFieldWithSubStmtsIgnoresAHarmlessShiftBeforeTheAnchor is G70:
// the external validation pack's own gin case S12, end to end. A ref
// with BOTH SubField and SubStmts set (SecureJSON's own real shape --
// SubField governs the fingerprint comparison, which selectField
// already resolves position-independently) must not let
// OutsideCallsFingerprint's own NUMERIC range use SubStmts' now-stale
// position once a harmless statement is inserted before it: G60's
// own shift-resolution only runs in checkSymbol's SubStmts-only
// switch branch, which SubField governing skips entirely, so before
// G70 the stale position silently excluded the WRONG statement and
// read a newly "outside" call that was never really new.
func TestSubFieldWithSubStmtsIgnoresAHarmlessShiftBeforeTheAnchor(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "SecureJSON renders with the configured prefix.", Quote: "SecureJSON renders with the configured prefix."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.SecureJSON","role":"implements","sub_field":"Prefix","sub_stmts":[1,1]}]}]}`
	src := "package x\n\n" +
		"type Out struct{ Prefix string }\n\n" +
		"func render(o Out) {}\n\n" +
		"func SecureJSON(code int, prefix string) {\n" +
		"\trender(Out{Prefix: prefix})\n" +
		"}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Out struct{ Prefix string }\n\n"+
		"func render(o Out) {}\n\n"+
		"func SecureJSON(code int, prefix string) {\n"+
		"\t_ = code\n"+ // a harmless insertion, shifting render(...) to statement 2
		"\trender(Out{Prefix: prefix})\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("a harmless statement inserted before the anchor is not O-1's own concern: got %v, want ok", got)
	}
}
