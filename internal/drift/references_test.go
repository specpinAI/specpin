package drift

import (
	"strings"
	"testing"

	"specpin.dev/specpin/internal/store"
)

var refReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Requests abort after a fixed number of middleware.", Quote: "abort after a fixed number"},
}

const refReply = `{"items":[{"req":"O-1","status":"implemented","how":"Aborts using abortIndex.","symbols":[{"id":"x.Abort","role":"implements"}]}]}`

const abortSrc = "package x\n\nconst abortIndex = 63\n\nfunc Abort() int {\n\treturn abortIndex\n}\n"

// TestCheckSymbolFlagsChangedReference is the gin-scale finding this
// mechanism exists for: a function's own text (Abort's body) never
// changes, only a package-level const it reads does -- a requirement
// linked to Abort must still notice.
func TestCheckSymbolFlagsChangedReference(t *testing.T) {
	st, r, _ := setup(t, abortSrc, refReqs, refReply)

	r.Write("f.go", "package x\n\nconst abortIndex = 31\n\nfunc Abort() int {\n\treturn abortIndex\n}\n")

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
	if got := req.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x.abortIndex" {
		t.Fatalf("got ChangedRefs %+v, want [x.abortIndex]", got)
	}
}

var methodRefReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "A login checks the code is valid.", Quote: "A login checks the code is valid."},
}

const methodRefReply = `{"items":[{"req":"O-1","status":"implemented","how":"Logs in by checking the code.","symbols":[{"id":"x.Login","role":"implements"}]}]}`

const methodRefSrc = "package x\n\n" +
	"type Validator struct{}\n" +
	"func (v Validator) Check(n int) bool { return n > 100 }\n\n" +
	"func Login(v Validator, n int) bool {\n\treturn v.Check(n)\n}\n"

// TestCheckSymbolFlagsChangedMethodReference is 0003 Round 7's own
// finding, end to end: Login's own text never changes, only the
// method it calls does -- before the method-call extension to
// ReferencedSymbols, this was invisible to drift entirely.
func TestCheckSymbolFlagsChangedMethodReference(t *testing.T) {
	st, r, _ := setup(t, methodRefSrc, methodRefReqs, methodRefReply)

	r.Write("f.go", "package x\n\n"+
		"type Validator struct{}\n"+
		"func (v Validator) Check(n int) bool { return n > 200 }\n\n"+
		"func Login(v Validator, n int) bool {\n\treturn v.Check(n)\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if got := req.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x.Validator.Check" {
		t.Fatalf("got ChangedRefs %+v, want [x.Validator.Check]", got)
	}
}

// TestCheckSymbolIgnoresUnchangedReferences is the control: with
// nothing edited at all, a function that reads a package-level const
// must stay ok, not perpetually flagged just for having a reference on
// record.
func TestCheckSymbolIgnoresUnchangedReferences(t *testing.T) {
	st, r, _ := setup(t, abortSrc, refReqs, refReply)

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("got %v, want ok", req.State)
	}
	if len(req.Symbols) != 1 || len(req.Symbols[0].ChangedRefs) != 0 {
		t.Fatalf("got %+v, want no ChangedRefs", req.Symbols)
	}
}

// TestCheckSymbolReferenceGoneMissing checks the other half of
// changedReferences: a referenced symbol that disappears entirely (not
// just edited) also counts as changed, not silently ignored.
func TestCheckSymbolReferenceGoneMissing(t *testing.T) {
	st, r, _ := setup(t, abortSrc, refReqs, refReply)

	r.Write("f.go", "package x\n\nfunc Abort() int {\n\treturn abortIndex\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
	if got := req.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x.abortIndex" {
		t.Fatalf("got ChangedRefs %+v, want [x.abortIndex]", got)
	}
}

// TestBlamePointsAtChangedReferenceNotLinkedFunction checks that blame
// follows the real edit: Abort's own lines were never touched by the
// commit that changed abortIndex, so blaming Abort's own lines would
// show stale, unrelated history (whatever commit last touched
// "return abortIndex", likely the very first commit). Blame must
// instead point at abortIndex's own line and the commit that actually
// changed it.
func TestBlamePointsAtChangedReferenceNotLinkedFunction(t *testing.T) {
	st, r, _ := setup(t, abortSrc, refReqs, refReply)

	r.Write("f.go", "package x\n\nconst abortIndex = 31\n\nfunc Abort() int {\n\treturn abortIndex\n}\n")
	changed := r.Commit("lower abortIndex")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	sym := req.Symbols[0]
	if sym.ID != "x.Abort" {
		t.Fatalf("got symbol %q, want x.Abort", sym.ID)
	}
	if len(sym.Commits) != 1 || sym.Commits[0].SHA != changed {
		t.Fatalf("got commits %+v, want exactly the commit that changed abortIndex (%s)", sym.Commits, changed)
	}
}

// TestCodeComparisonShowsChangedReferenceDiff checks that the Drift
// proof screen does not show Abort's own (identical) old/new text as
// if nothing happened -- it must also show abortIndex's own old and
// new values, the actual edit.
func TestCodeComparisonShowsChangedReferenceDiff(t *testing.T) {
	st, r, _ := setup(t, abortSrc, refReqs, refReply)

	r.Write("f.go", "package x\n\nconst abortIndex = 31\n\nfunc Abort() int {\n\treturn abortIndex\n}\n")
	r.Commit("lower abortIndex")

	cmp, err := BuildCodeComparison(st, r.Dir, "doc", "O-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmp.OldCode, "abortIndex = 63") {
		t.Fatalf("old code should include abortIndex's old value, got %q", cmp.OldCode)
	}
	if !strings.Contains(cmp.NewCode, "abortIndex = 31") {
		t.Fatalf("new code should include abortIndex's new value, got %q", cmp.NewCode)
	}
}
