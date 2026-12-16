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

var engineRefReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Trailing-slash redirect defaults on.", Quote: "Trailing-slash redirect defaults on."},
	{ID: "O-2", Kind: "outcome", Text: "The multipart upload limit defaults to MaxUpload.", Quote: "The multipart upload limit defaults to MaxUpload."},
}

const engineRefReply = `{"items":[
	{"req":"O-1","status":"implemented","how":"Defaults the redirect on.","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]},
	{"req":"O-2","status":"implemented","how":"Defaults the upload limit.","symbols":[{"id":"x.New","role":"implements","sub_field":"MaxMultipartMemory"}]}
]}`

const engineRefSrc = "package x\n\n" +
	"const MaxUpload = 32 << 20\n\n" +
	"type Engine struct {\n\tRedirectTrailingSlash bool\n\tMaxMultipartMemory int64\n}\n\n" +
	"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tMaxMultipartMemory: MaxUpload,\n\t}\n}\n"

// TestCheckSymbolScopesChangedReferenceToItsOwnSubField is the exact
// bug a third gin field-test round found: New sets two fields in one
// statement, each linked to its own requirement via sub_field; only
// one field's own value (MaxMultipartMemory) actually reads MaxUpload.
// Changing MaxUpload must flag only O-2, not O-1 too -- before this,
// RefFingerprints was computed from New's whole body regardless of
// which field a ref was narrowed to, so both flagged, defeating
// sub_field's entire purpose for a symbol that also references
// something external to the linked field.
func TestCheckSymbolScopesChangedReferenceToItsOwnSubField(t *testing.T) {
	st, r, _ := setup(t, engineRefSrc, engineRefReqs, engineRefReply)

	r.Write("f.go", "package x\n\n"+
		"const MaxUpload = 64 << 20\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tMaxMultipartMemory int64\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tMaxMultipartMemory: MaxUpload,\n\t}\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("O-1's own field (RedirectTrailingSlash) never reads MaxUpload: got %v, want ok", got)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqChanged {
		t.Fatalf("O-2's own field (MaxMultipartMemory) reads MaxUpload directly: got %v, want changed", got)
	}
}

// TestAckPreservesSubFieldReferenceScope is the same real bug,
// checked after an ack: acking O-2 (whose field, unlike O-1's, reads
// MaxUpload) must still scope its carried-forward RefFingerprints to
// that one field, not back to the whole symbol.
func TestAckPreservesSubFieldReferenceScope(t *testing.T) {
	st, r, _ := setup(t, engineRefSrc, engineRefReqs, engineRefReply)

	r.Write("f.go", "package x\n\n"+
		"const MaxUpload = 64 << 20\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tMaxMultipartMemory int64\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tMaxMultipartMemory: MaxUpload,\n\t}\n}\n")
	r.Commit("widen MaxUpload")

	if _, err := Ack(st, "doc", "O-2", "intentional", false, t0); err != nil {
		t.Fatal(err)
	}

	// Change MaxUpload again -- O-2 should flag (it still reads
	// MaxUpload); O-1 should stay ok, which it only will if acking
	// did not drop O-2's carried-forward reference back to covering
	// the whole symbol (it would otherwise still correctly flag O-2,
	// but the real risk this test guards is RefFingerprints silently
	// losing its scope on carry-forward).
	r.Write("f.go", "package x\n\n"+
		"const MaxUpload = 96 << 20\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tMaxMultipartMemory int64\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tMaxMultipartMemory: MaxUpload,\n\t}\n}\n")
	r.Commit("widen MaxUpload again")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("O-1 never read MaxUpload: got %v, want ok", got)
	}
	if got := reqByID(t, rep, "O-2").State; got != ReqChanged {
		t.Fatalf("O-2 still reads MaxUpload: got %v, want changed", got)
	}
}
