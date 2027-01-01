package drift

import (
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

var referencedVarReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "A 404 response has a fixed body.", Quote: "A 404 response has a fixed body."},
}

const referencedVarReply = `{"items":[{"req":"O-1","status":"implemented","how":"Returns NotFoundBody.","symbols":[{"id":"x.NotFoundHandler","role":"implements"}]}]}`

const referencedVarSrc = "package x\n\n" +
	"var NotFoundBody = []byte(\"404 not found\")\n\n" +
	"func NotFoundHandler() []byte {\n\treturn NotFoundBody\n}\n"

// TestCheckSymbolFlagsNewInitOverrideOnAReferencedVar is gin's own
// "agent-view" X1 (tenth round, G59): G24 tracks a var's own init()
// override only when that var IS the linked ref itself
// (SymbolRef.InitFingerprint). Here the agent instead linked O-1 to
// NotFoundHandler, the function that READS NotFoundBody, not to
// NotFoundBody directly -- a real, equally valid linking shape. A
// later init() rewriting NotFoundBody never touches NotFoundHandler's
// own text, and never touches NotFoundBody's own DECLARED
// fingerprint either, so before this fix nothing flagged it at all.
func TestCheckSymbolFlagsNewInitOverrideOnAReferencedVar(t *testing.T) {
	st, r, _ := setup(t, referencedVarSrc, referencedVarReqs, referencedVarReply)

	r.Write("extra.go", "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed (a new init() now overrides NotFoundBody, which NotFoundHandler reads)", req.State)
	}
	if len(req.Symbols) != 1 || len(req.Symbols[0].ChangedRefs) != 1 || req.Symbols[0].ChangedRefs[0] != "x.NotFoundBody" {
		t.Fatalf("got %+v, want ChangedRefs [x.NotFoundBody]", req.Symbols)
	}
}

// TestCheckSymbolIgnoresUnchangedReferencedVarWithNoOverride is the
// control: with nothing added at all, O-1 must stay ok.
func TestCheckSymbolIgnoresUnchangedReferencedVarWithNoOverride(t *testing.T) {
	st, r, _ := setup(t, referencedVarSrc, referencedVarReqs, referencedVarReply)

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("got %v, want ok", req.State)
	}
}

// TestExplainInputShowsChangedInitOverrideOnAReferencedVar closes the
// other half of G59: without the override folded into OldCode/NewCode,
// the agent would see byte-identical text for NotFoundBody (its own
// declaration never changes) on both sides of a real behavior change.
func TestExplainInputShowsChangedInitOverrideOnAReferencedVar(t *testing.T) {
	st, r, _ := setup(t, referencedVarSrc, referencedVarReqs, referencedVarReply)
	r.Write("extra.go", "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n")
	r.Commit("add the override")

	d, err := st.Doc("doc")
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
	baseline := d.Baseline()
	curReqs, err := st.Requirements("doc", baseline.N)
	if err != nil {
		t.Fatal(err)
	}
	rr := checkRequirement(curReqs[0], items, nil, ix, nil, nil)
	if rr.State != ReqChanged {
		t.Fatalf("setup should have produced a changed requirement, got %v", rr.State)
	}

	in, _, _ := buildExplainInput(rr, items["O-1"], always(oldIx), ix, nil)
	if !strings.Contains(in.OldCode, `NotFoundBody = []byte("404 not found")`) {
		t.Fatalf("old code should show NotFoundBody still at its un-overridden value, got %q", in.OldCode)
	}
	if !strings.Contains(in.NewCode, `NotFoundBody = []byte("rewritten")`) {
		t.Fatalf("new code should include the init() override statement, got %q", in.NewCode)
	}
}
