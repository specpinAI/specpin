package drift

import (
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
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

// TestCheckSymbolFlagsChangedCrossPackageReference is the real gin
// case a fourth field-test round found (binding.JSON swapped for a
// different implementation): a requirement linked to a function whose
// only connection to the actual behavior is a package-qualified bare
// reference into a *different* package (same repository) must still
// notice when that package-level var's own value changes, even though
// the linked function's own text never does.
func TestCheckSymbolFlagsChangedCrossPackageReference(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("binding/binding.go", "package binding\n\n"+
		"type Binding interface{ Bind() bool }\n\n"+
		"type jsonBinding struct{}\n"+
		"func (jsonBinding) Bind() bool { return true }\n\n"+
		"var JSON Binding = jsonBinding{}\n")
	r.Write("gin.go", "package x\n\n"+
		"import \"x/binding\"\n\n"+
		"func ShouldBindJSON() bool {\n\treturn binding.JSON.Bind()\n}\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "JSON binding validates the request.", Quote: "JSON binding validates the request."},
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.ShouldBindJSON","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	// Swap JSON's own implementation for one that skips validation --
	// ShouldBindJSON's own text never changes.
	r.Write("binding/binding.go", "package binding\n\n"+
		"type Binding interface{ Bind() bool }\n\n"+
		"type jsonBinding struct{}\n"+
		"func (jsonBinding) Bind() bool { return true }\n\n"+
		"type looseBinding struct{}\n"+
		"func (looseBinding) Bind() bool { return false }\n\n"+
		"var JSON Binding = looseBinding{}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed (binding.JSON's own value changed)", req.State)
	}
	if got := req.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x/binding.JSON" {
		t.Fatalf("got ChangedRefs %+v, want [x/binding.JSON]", got)
	}
}

// TestExplainInputIncludesSwappedImplementationMethods closes a real
// gin gap found testing the same scenario as
// TestCheckSymbolFlagsChangedCrossPackageReference through explain:
// detection already flags binding.JSON as changed, but the old
// buildExplainInput only ever showed its one-line construction
// ("JSON Binding = looseBinding{}"), never looseBinding's own Bind
// method -- so an agent could see THAT the implementation changed but
// not WHAT it actually does differently, leaving explain stuck on
// "unsure".
func TestExplainInputIncludesSwappedImplementationMethods(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("binding/binding.go", "package binding\n\n"+
		"type Binding interface{ Bind() bool }\n\n"+
		"type jsonBinding struct{}\n"+
		"func (jsonBinding) Bind() bool { return true }\n\n"+
		"var JSON Binding = jsonBinding{}\n")
	r.Write("gin.go", "package x\n\n"+
		"import \"x/binding\"\n\n"+
		"func ShouldBindJSON() bool {\n\treturn binding.JSON.Bind()\n}\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "JSON binding validates the request.", Quote: "JSON binding validates the request."},
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.ShouldBindJSON","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	r.Write("binding/binding.go", "package binding\n\n"+
		"type Binding interface{ Bind() bool }\n\n"+
		"type jsonBinding struct{}\n"+
		"func (jsonBinding) Bind() bool { return true }\n\n"+
		"type looseBinding struct{}\n"+
		"func (looseBinding) Bind() bool { return false }\n\n"+
		"var JSON Binding = looseBinding{}\n")
	r.Commit("swap JSON for a looser binding")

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
	if !strings.Contains(in.NewCode, "func (looseBinding) Bind() bool { return false }") {
		t.Fatalf("new code should include the new implementation's own Bind method, got %q", in.NewCode)
	}
}

// TestCheckSymbolFlagsChangedDepthTwoReference is the real gin case
// (H2b): a requirement linked to Bind, whose own body only calls
// decodeJSON, must still flag when validate -- two calls below Bind,
// never named in Bind's own text -- changes. No drift.go change was
// needed for this: ReferencedSymbols now follows one more level
// itself, so RefFingerprints (populated by link.Fill, the same
// mechanism as always) already includes validate, and
// changedReferences' own generic loop over RefFingerprints catches it
// exactly like any depth-1 reference.
func TestCheckSymbolFlagsChangedDepthTwoReference(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A request body binds to JSON.", Quote: "A request body binds to JSON."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Bind","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func validate() bool { return true }\n\n" +
		"func decodeJSON() bool { return validate() }\n\n" +
		"func Bind() bool { return decodeJSON() }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func validate() bool { return false }\n\n"+ // the depth-2 change
		"func decodeJSON() bool { return validate() }\n\n"+
		"func Bind() bool { return decodeJSON() }\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed (validate, two calls below Bind, changed)", req.State)
	}
	if got := req.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x.validate" {
		t.Fatalf("got ChangedRefs %+v, want [x.validate]", got)
	}
}

// TestBuildExplainInputIncludesUnchangedMiddleFunctionAsContext is
// H2b's own explain-side gap (G47): decodeJSON, the middle function
// between the linked Bind and the depth-2 reference (validate) that
// actually changed, is known in RefFingerprints (it is itself a
// depth-1 reference, tracked the same way) but was never itself in
// ChangedRefs (its own text is unchanged) -- the old skip condition
// treated "known" as "already shown," silently dropping decodeJSON
// from both OldCode and NewCode entirely, even though it is exactly
// the connective tissue that makes Bind-calls-decodeJSON-calls-
// validate comprehensible.
func TestBuildExplainInputIncludesUnchangedMiddleFunctionAsContext(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A request body binds to JSON.", Quote: "A request body binds to JSON."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Bind","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func validate() bool { return true }\n\n" +
		"func decodeJSON() bool { return validate() }\n\n" +
		"func Bind() bool { return decodeJSON() }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func validate() bool { return false }\n\n"+
		"func decodeJSON() bool { return validate() }\n\n"+
		"func Bind() bool { return decodeJSON() }\n")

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
	if !strings.Contains(in.NewCode, "func decodeJSON() bool { return validate() }") {
		t.Fatalf("decodeJSON (the unchanged middle function) should still be shown as call-chain context, got %q", in.NewCode)
	}
	if !strings.Contains(in.NewCode, "func validate() bool { return false }") {
		t.Fatalf("validate (the actual depth-2 change) should still be shown, got %q", in.NewCode)
	}
}

// TestExplainInputLabelsAChangedReferenceDistinctlyFromItsOwnCallSite
// is the real gin case (X17/X18, G51): redirectTrailingSlash is
// narrowed to the one statement that calls redirectRequest, so that
// statement's own text already mentions "redirectRequest" as a plain
// call site -- when redirectRequest's own body is what actually
// changed, its full definition is ALSO shown (as a changed
// reference), so the bare name "redirectRequest" appears twice in
// NewCode. Without a label, a person (or agent) reading the prompt
// sees the same identifier twice with nothing distinguishing the
// call site from the definition that changed -- read as confusing
// duplicate clutter, though it is not a literal text duplicate (G47's
// dedupeStrings correctly leaves it alone, since the two blocks are
// genuinely different text).
func TestExplainInputLabelsAChangedReferenceDistinctlyFromItsOwnCallSite(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "FR-1", Kind: "outcome", Text: "A trailing-slash request is redirected.", Quote: "A trailing-slash request is redirected."},
	}
	reply := `{"items":[{"req":"FR-1","status":"implemented","how":"x","symbols":[{"id":"x.redirectTrailingSlash","role":"implements","sub_stmts":[1,1]}]}]}`
	src := "package x\n\n" +
		"func redirectRequest(code int) int { return code }\n\n" +
		"func redirectTrailingSlash() int {\n" +
		"\treturn redirectRequest(301)\n" +
		"}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func redirectRequest(code int) int { return 302 }\n\n"+
		"func redirectTrailingSlash() int {\n"+
		"\treturn redirectRequest(301)\n"+
		"}\n")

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
	if got := rr.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x.redirectRequest" {
		t.Fatalf("got ChangedRefs %+v, want [x.redirectRequest]", got)
	}

	in, _, _ := buildExplainInput(rr, items["FR-1"], always(oldIx), ix, nil)
	if strings.Count(in.NewCode, "redirectRequest") < 2 {
		t.Fatalf("want redirectRequest named both in the call site and in its own changed body, got %q", in.NewCode)
	}
	if !strings.Contains(in.NewCode, "x.redirectRequest (this is the reference that actually changed):") {
		t.Fatalf("want the changed reference's own block labeled distinctly from the call site, got %q", in.NewCode)
	}
}

// TestBuildExplainInputDedupesRepeatedValueTypeMethodSource is X4's
// own case (G47): two linked symbols whose current values both
// construct the same concrete type each independently discover and
// append that type's own methods (includeValueTypeMethods, called
// once per symbol) -- without dedup, the same method's source is
// shown to the agent twice, with nothing distinguishing the copies.
func TestBuildExplainInputDedupesRepeatedValueTypeMethodSource(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A and B both bind requests.", Quote: "A and B both bind requests."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[
		{"id":"x.A","role":"implements"},
		{"id":"x.B","role":"implements"}
	]}]}`
	src := "package x\n\n" +
		"type Binding interface{ Bind() bool }\n\n" +
		"type impl struct{}\n\n" +
		"func (impl) Bind() bool { return true }\n\n" +
		"var A Binding = impl{}\n\n" +
		"var B Binding = impl{}\n"
	st, r, _ := setup(t, src, reqs, reply)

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
	want := "func (impl) Bind() bool { return true }"
	if n := strings.Count(in.OldCode, want); n != 1 {
		t.Fatalf("want impl.Bind's source exactly once (A and B both construct it), got %d times in %q", n, in.OldCode)
	}
}

// TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridge is the real
// gin case an eighth field-test round found: handleHTTPRequest calls
// redirectTrailingSlash (level 1), which calls redirectRequest
// (level 2) -- but redirectTrailingSlash is itself FR-1's own direct
// link. A change to redirectRequest must flag FR-1 (which genuinely
// reaches it, one level down from its own direct link) but not FR-2
// (whose only path to it is a depth-2 hop through a bridge FR-1
// already owns) -- before this fix, every requirement linked to a
// hub function duplicated every requirement's own change reachable
// through any bridge, on any edit to that hub's own callees.
func TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridge(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "FR-1", Kind: "outcome", Text: "redirectTrailingSlash redirects trailing-slash requests.", Quote: "redirectTrailingSlash redirects trailing-slash requests."},
		{ID: "FR-2", Kind: "outcome", Text: "handleHTTPRequest routes incoming requests.", Quote: "handleHTTPRequest routes incoming requests."},
	}
	reply := `{"items":[
		{"req":"FR-1","status":"implemented","how":"x","symbols":[{"id":"x.redirectTrailingSlash","role":"implements"}]},
		{"req":"FR-2","status":"implemented","how":"y","symbols":[{"id":"x.handleHTTPRequest","role":"implements"}]}
	]}`
	src := "package x\n\n" +
		"func redirectRequest() bool { return true }\n\n" +
		"func redirectTrailingSlash() bool { return redirectRequest() }\n\n" +
		"func handleHTTPRequest() bool { return redirectTrailingSlash() }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func redirectRequest() bool { return false }\n\n"+ // the real change
		"func redirectTrailingSlash() bool { return redirectRequest() }\n\n"+
		"func handleHTTPRequest() bool { return redirectTrailingSlash() }\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "FR-1").State; got != ReqChanged {
		t.Fatalf("FR-1 directly links redirectTrailingSlash, which itself calls redirectRequest one level down: got %v, want changed", got)
	}
	if got := reqByID(t, rep, "FR-2").State; got != ReqOK {
		t.Fatalf("FR-2's only path to redirectRequest is a depth-2 hop through FR-1's own bridge; want ok (no duplicate alarm), got %v", got)
	}
}

// TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridgeAcrossBatches
// is G54's own case (HARDER7): the exact same shape as
// TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridge, but FR-1
// and FR-2 are linked via TWO SEPARATE Fill() calls -- link.Accept's
// own real behavior once M7's batching splits two requirements
// apart (each batch gets its own Fill call). G39's link-time
// exclusion (built from only ONE batch's own items) never saw the
// OTHER batch's direct link at the moment FR-2's own RefFingerprints
// were computed and stored, so it is baked in un-excluded no matter
// what happens afterward. Only a CHECK-TIME exclusion, built from the
// WHOLE approved link set regardless of how link time happened to
// batch it, can still catch this.
func TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridgeAcrossBatches(t *testing.T) {
	src := "package x\n\n" +
		"func redirectRequest() bool { return true }\n\n" +
		"func redirectTrailingSlash() bool { return redirectRequest() }\n\n" +
		"func handleHTTPRequest() bool { return redirectTrailingSlash() }\n"
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", src)
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "FR-1", Kind: "outcome", Text: "redirectTrailingSlash redirects trailing-slash requests.", Quote: "redirectTrailingSlash redirects trailing-slash requests."},
		{ID: "FR-2", Kind: "outcome", Text: "handleHTTPRequest routes incoming requests.", Quote: "handleHTTPRequest routes incoming requests."},
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)

	ix := buildIndex(t, r.Dir)
	// Two SEPARATE Fill() calls, each seeing only its own requirement
	// -- simulating two different link batches, the real precondition
	// this bug needs.
	fr1Items, _ := link.Fill([]store.LinkItem{
		{Req: "FR-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.redirectTrailingSlash", Role: store.Implements}}},
	}, []store.Requirement{reqs[0]}, ix)
	fr2Items, _ := link.Fill([]store.LinkItem{
		{Req: "FR-2", Status: store.Implemented, How: "y", Symbols: []store.SymbolRef{{ID: "x.handleHTTPRequest", Role: store.Implements}}},
	}, []store.Requirement{reqs[1]}, ix)
	all := append(append([]store.LinkItem{}, fr1Items...), fr2Items...)

	if err := st.SaveLinkItems("doc", 1, 1, all); err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc("doc")
	if err != nil {
		t.Fatal(err)
	}
	d.LinkSets = append(d.LinkSets, store.LinkSetMeta{K: 1, DocVersion: 1, Status: store.LinkProposed, Commit: commit, CreatedAt: t0, By: "fake"})
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	r.Write("f.go", "package x\n\n"+
		"func redirectRequest() bool { return false }\n\n"+ // the real change
		"func redirectTrailingSlash() bool { return redirectRequest() }\n\n"+
		"func handleHTTPRequest() bool { return redirectTrailingSlash() }\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "FR-1").State; got != ReqChanged {
		t.Fatalf("FR-1 directly links redirectTrailingSlash, which itself calls redirectRequest one level down: got %v, want changed", got)
	}
	if got := reqByID(t, rep, "FR-2").State; got != ReqOK {
		t.Fatalf("FR-2's own batch never saw FR-1's direct link -- G54's own check-time exclusion must still catch it: got %v, want ok (no duplicate alarm)", got)
	}
}

// TestCheckSymbolShieldsAVarOwnedWholeAsADirectReference is G54's own
// gap, closed for real (G62, gin's tenth round, X1/G59): G54 only
// ever shields what is reached ONE HOP THROUGH a bridge, never a
// symbol that is itself a direct (depth-1) reference of the checked
// symbol. FR-3 links notFoundBody whole; handleHTTPRequest, a direct
// reference of itself (not through any bridge) for FR-2, reads it
// too -- a change to notFoundBody (here, a new init() override,
// G59) is already FR-3's own report in full, so FR-2 must not
// duplicate it.
func TestCheckSymbolShieldsAVarOwnedWholeAsADirectReference(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "FR-2", Kind: "outcome", Text: "handleHTTPRequest answers wrong-method requests.", Quote: "handleHTTPRequest answers wrong-method requests."},
		{ID: "FR-3", Kind: "outcome", Text: "notFoundBody is the fixed 404 response.", Quote: "notFoundBody is the fixed 404 response."},
	}
	reply := `{"items":[
		{"req":"FR-2","status":"implemented","how":"x","symbols":[{"id":"x.handleHTTPRequest","role":"implements"}]},
		{"req":"FR-3","status":"implemented","how":"y","symbols":[{"id":"x.notFoundBody","role":"implements"}]}
	]}`
	src := "package x\n\n" +
		"var notFoundBody = []byte(\"404\")\n\n" +
		"func handleHTTPRequest() []byte { return notFoundBody }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("extra.go", "package x\n\nfunc init() {\n\tnotFoundBody = []byte(\"rewritten\")\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "FR-3").State; got != ReqChanged {
		t.Fatalf("FR-3 directly links notFoundBody: got %v, want changed", got)
	}
	if got := reqByID(t, rep, "FR-2").State; got != ReqOK {
		t.Fatalf("FR-2's only path to notFoundBody is a direct reference FR-3 already owns WHOLE; want ok (no duplicate alarm), got %v", got)
	}
}

// TestCheckSymbolDoesNotShieldABridgeOwnedOnlyPartially is the
// regression guard for G62's own first attempt, which shielded EVERY
// owned bridge regardless of narrowing and broke the real X17/X18
// case: FR-1 narrows redirectRequest to one statement (logIt()), so
// a real edit to redirectRequest's OTHER statement is invisible to
// FR-1 itself. If FR-2's own reference to redirectRequest were
// shielded wholesale just because FR-1 owns it AT ALL, nobody would
// watch that edit -- shielding must require the owner to link the
// bridge WHOLE, never merely narrowed.
func TestCheckSymbolDoesNotShieldABridgeOwnedOnlyPartially(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "FR-1", Kind: "outcome", Text: "redirectRequest logs before redirecting.", Quote: "redirectRequest logs before redirecting."},
		{ID: "FR-2", Kind: "outcome", Text: "handleHTTPRequest routes incoming requests.", Quote: "handleHTTPRequest routes incoming requests."},
	}
	reply := `{"items":[
		{"req":"FR-1","status":"implemented","how":"x","symbols":[{"id":"x.redirectRequest","role":"implements","sub_stmts":[1,1]}]},
		{"req":"FR-2","status":"implemented","how":"y","symbols":[{"id":"x.handleHTTPRequest","role":"implements"}]}
	]}`
	src := "package x\n\n" +
		"func logIt() {}\n\n" +
		"func redirectRequest() bool {\n\tlogIt()\n\treturn true\n}\n\n" +
		"func handleHTTPRequest() bool { return redirectRequest() }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func logIt() {}\n\n"+
		"func redirectRequest() bool {\n\tlogIt()\n\treturn false\n}\n\n"+ // outside FR-1's own narrowed statement 1
		"func handleHTTPRequest() bool { return redirectRequest() }\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "FR-1").State; got != ReqOK {
		t.Fatalf("FR-1 is narrowed to statement 1 (logIt()), which never changed: got %v, want ok", got)
	}
	if got := reqByID(t, rep, "FR-2").State; got != ReqChanged {
		t.Fatalf("FR-2's own reference to redirectRequest must not be shielded -- FR-1 only owns it PARTIALLY (narrowed), nobody else watches the changed return statement: got %v, want changed", got)
	}
}

// TestCheckSymbolFlagsChangedFuncArgReference is the real gin case
// (D6/Recovery 503): a requirement linked to CustomRecoveryWithWriter
// must still flag when defaultHandleRecovery -- the function actually
// doing the work, passed in as a value by a different, unlinked
// function (RecoveryWithWriter) -- changes. CustomRecoveryWithWriter's
// own body never names defaultHandleRecovery at all.
func TestCheckSymbolFlagsChangedFuncArgReference(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A panic recovers with a 500 response.", Quote: "A panic recovers with a 500 response."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.CustomRecoveryWithWriter","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func defaultHandleRecovery() int { return 500 }\n\n" +
		"func CustomRecoveryWithWriter(handler func() int) int {\n" +
		"\treturn handler()\n" +
		"}\n\n" +
		"func RecoveryWithWriter() int {\n" +
		"\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n" +
		"}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func defaultHandleRecovery() int { return 503 }\n\n"+ // the real change
		"func CustomRecoveryWithWriter(handler func() int) int {\n"+
		"\treturn handler()\n"+
		"}\n\n"+
		"func RecoveryWithWriter() int {\n"+
		"\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed (defaultHandleRecovery, passed in by RecoveryWithWriter, changed)", req.State)
	}
	if got := req.Symbols[0].ChangedRefs; len(got) != 1 || got[0] != "x.defaultHandleRecovery" {
		t.Fatalf("got ChangedRefs %+v, want [x.defaultHandleRecovery]", got)
	}
}

// TestChangedReferencesDoesNotFlagARenamedReferenceWithSameBody is a
// real gin case a ninth field-test round found: a referenced function
// renamed elsewhere (no behavior change at all) still flagged every
// requirement that referenced it by its old name.
// CustomRecoveryWithWriter's own body never names
// defaultHandleRecovery at all (reached only via FuncArgReferences'
// own reverse scan), so this isolates changedReferences' own
// disappeared-reference handling from any change to the checked
// symbol's own text.
func TestChangedReferencesDoesNotFlagARenamedReferenceWithSameBody(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A panic recovers with a 500 response.", Quote: "A panic recovers with a 500 response."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.CustomRecoveryWithWriter","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func defaultHandleRecovery() int { return 500 }\n\n" +
		"func CustomRecoveryWithWriter(handler func() int) int {\n" +
		"\treturn handler()\n" +
		"}\n\n" +
		"func RecoveryWithWriter() int {\n" +
		"\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n" +
		"}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func defaultHandleRecoveryRenamed() int { return 500 }\n\n"+ // renamed, identical body
		"func CustomRecoveryWithWriter(handler func() int) int {\n"+
		"\treturn handler()\n"+
		"}\n\n"+
		"func RecoveryWithWriter() int {\n"+
		"\treturn CustomRecoveryWithWriter(defaultHandleRecoveryRenamed)\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("a renamed reference with an identical body should not flag: got %v, want ok", req.State)
	}
}

// TestChangedReferencesStillFlagsADisappearedReferenceWithADifferentBody
// is the control: a disappeared reference is only excused when a
// current symbol shares its exact old fingerprint. A genuine deletion
// (nothing left with that body) must still flag.
func TestChangedReferencesStillFlagsADisappearedReferenceWithADifferentBody(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A panic recovers with a 500 response.", Quote: "A panic recovers with a 500 response."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.CustomRecoveryWithWriter","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func defaultHandleRecovery() int { return 500 }\n\n" +
		"func CustomRecoveryWithWriter(handler func() int) int {\n" +
		"\treturn handler()\n" +
		"}\n\n" +
		"func RecoveryWithWriter() int {\n" +
		"\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n" +
		"}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func CustomRecoveryWithWriter(handler func() int) int {\n"+
		"\treturn handler()\n"+
		"}\n\n"+
		"func RecoveryWithWriter() int {\n"+
		"\treturn CustomRecoveryWithWriter(func() int { return 503 })\n"+ // defaultHandleRecovery genuinely removed
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("a genuinely deleted reference should still flag: got %v, want changed", req.State)
	}
}

// TestChangedReferencesSkipsADisappearedReferenceWhoseFileFailedToParse
// is a real gin case a ninth field-test round found: a syntax error
// in an unrelated file makes every OTHER requirement that merely
// referenced something in that same file report "changed" too, pure
// noise piled on top of the parse error already reported for the
// file itself. defaultHandleRecovery lives in its own file
// ("helper.go") specifically so breaking it never touches
// CustomRecoveryWithWriter's own file or text at all.
func TestChangedReferencesSkipsADisappearedReferenceWhoseFileFailedToParse(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("recovery.go", "package x\n\n"+
		"func CustomRecoveryWithWriter(handler func() int) int {\n\treturn handler()\n}\n\n"+
		"func RecoveryWithWriter() int {\n\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n}\n")
	r.Write("helper.go", "package x\n\nfunc defaultHandleRecovery() int { return 500 }\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A panic recovers with a 500 response.", Quote: "A panic recovers with a 500 response."},
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.CustomRecoveryWithWriter","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	// Break helper.go's syntax -- defaultHandleRecovery disappears
	// from the index entirely, but not because it was deleted.
	r.Write("helper.go", "package x\n\nfunc defaultHandleRecovery( {\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("a disappeared reference caused by a parse error elsewhere should not flag: got %v, want ok", req.State)
	}
}

// TestCheckSymbolFlagsChangedInitOverride is the real gin case a
// fourth field-test round found, end to end: a 404 response body var
// is declared once and linked directly; a new file's init() function
// later rewrites it. The var's own declaration never changes, but a
// requirement linked to it must still flag when the override's own
// value changes.
func TestCheckSymbolFlagsChangedInitOverride(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("body.go", "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A 404 response has a fixed body.", Quote: "A 404 response has a fixed body."},
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.NotFoundBody","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	// A new file's init() rewrites the var -- NotFoundBody's own
	// declaration is untouched.
	r.Write("extra.go", "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqChanged {
		t.Fatalf("got %v, want changed (a new init() now overrides NotFoundBody)", got)
	}
}

// TestExplainInputIncludesInitOverride closes explain's own gap in
// the same shape TestCheckSymbolFlagsChangedInitOverride already
// proves drift catches: the init() assignment, not NotFoundBody's own
// declaration, is what actually changed, so OldCode/NewCode must
// include it -- before this, NotFoundBody's own anchored source (the
// only thing buildExplainInput showed) was byte-identical on both
// sides, leaving the agent no way to see what had actually drifted.
func TestExplainInputIncludesInitOverride(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("body.go", "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n")
	r.Write("extra.go", "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A 404 response has a fixed body.", Quote: "A 404 response has a fixed body."},
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.NotFoundBody","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	r.Write("extra.go", "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"something else\")\n}\n")
	r.Commit("change the override")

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
	if !strings.Contains(in.OldCode, `NotFoundBody = []byte("rewritten")`) {
		t.Fatalf("old code should include the init() override statement, got %q", in.OldCode)
	}
	if !strings.Contains(in.NewCode, `NotFoundBody = []byte("something else")`) {
		t.Fatalf("new code should include the init() override statement, got %q", in.NewCode)
	}
}

// TestExplainInputIncludesNewlyReferencedSymbol is the other half of
// the same explain gap: a reference sr's own edit adds (a new callee,
// a const first used here) was never in RefFingerprints at link time,
// so ChangedRefs -- which only ever compares against that recorded
// set -- never names it, even though sr's own fingerprint mismatch
// already makes this symbol report changed. Without this, the agent
// sees the new call site's bare name in Login's own new text but
// never Helper's own body.
func TestExplainInputIncludesNewlyReferencedSymbol(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Login succeeds for a valid user.", Quote: "Login succeeds for a valid user."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Login","role":"implements"}]}]}`
	// Login's own original body must NOT share a fingerprint with
	// Helper's eventual one below -- otherwise this reads as a
	// rename-behind-a-wrapper (moved to Helper) instead of the
	// genuinely-changed-and-newly-referencing case this test means to
	// cover.
	src := "package x\n\nfunc Login() bool {\n\tname := \"login\"\n\treturn len(name) > 0\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Helper() bool {\n\treturn true\n}\n\nfunc Login() bool {\n\treturn Helper()\n}\n")
	r.Commit("call a new Helper")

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
	if !strings.Contains(in.NewCode, "func Helper") {
		t.Fatalf("new code should include the newly-referenced callee's own body, got %q", in.NewCode)
	}
}

// TestBuildExplainInputDropsUnchangedReferenceNotOnPathToChange is
// G56's own fix, end to end: logStuff, a direct reference of Bind
// just like decodeJSON, is also known and unchanged, but unlike
// decodeJSON it does not itself lead anywhere that changed -- showing
// it as "context" adds nothing a person could use to judge the actual
// drift, and real field-testing found this grows the prompt without
// bound on a symbol with many such unrelated references.
func TestBuildExplainInputDropsUnchangedReferenceNotOnPathToChange(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A request body binds to JSON.", Quote: "A request body binds to JSON."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Bind","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func validate() bool { return true }\n\n" +
		"func decodeJSON() bool { return validate() }\n\n" +
		"func logStuff() bool { return true }\n\n" +
		"func Bind() bool { decodeJSON(); return logStuff() }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func validate() bool { return false }\n\n"+
		"func decodeJSON() bool { return validate() }\n\n"+
		"func logStuff() bool { return true }\n\n"+
		"func Bind() bool { decodeJSON(); return logStuff() }\n")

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
	if !strings.Contains(in.NewCode, "func decodeJSON() bool { return validate() }") {
		t.Fatalf("decodeJSON (on the path to the actual change) should still be shown, got %q", in.NewCode)
	}
	if strings.Contains(in.NewCode, "func logStuff") {
		t.Fatalf("logStuff (unchanged, and not on the path to the actual change) should not be shown, got %q", in.NewCode)
	}
}

// TestBuildExplainInputSkipsTestFileReference is the other half of
// G56: a reference that happens to live in a _test.go file is never
// real production behavior, so it must never be shown as context (or
// as a newly referenced symbol) regardless of whether it would
// otherwise qualify.
func TestBuildExplainInputSkipsTestFileReference(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A request body binds to JSON.", Quote: "A request body binds to JSON."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Bind","role":"implements"}]}]}`

	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nfunc validate() bool { return true }\n\nfunc Bind() bool { return decodeJSON() }\n")
	r.Write("helper_test.go", "package x\n\nfunc decodeJSON() bool { return validate() }\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	r.Write("f.go", "package x\n\nfunc validate() bool { return false }\n\nfunc Bind() bool { return decodeJSON() }\n")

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
	if strings.Contains(in.NewCode, "func decodeJSON") {
		t.Fatalf("decodeJSON lives in a _test.go file and must never be shown, got %q", in.NewCode)
	}
}

// TestBuildExplainInputCapsContextBlocksAndNotesWhatWasOmitted is the
// third half of G56: four direct references all lead to the same
// actual change, each individually qualifying as on-path context --
// but showing all four grows the prompt without the bound
// maxContextBlocks exists to enforce. Only the first three (sorted by
// ID, same order referencedSymbolsFor already returns) are shown, and
// the one left out is noted, not silently dropped.
func TestBuildExplainInputCapsContextBlocksAndNotesWhatWasOmitted(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "The request succeeds end to end.", Quote: "The request succeeds end to end."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Bind","role":"implements"}]}]}`
	src := "package x\n\n" +
		"func checkOne() bool { return true }\n\n" +
		"func m1() bool { return checkOne() }\n\n" +
		"func m2() bool { return checkOne() }\n\n" +
		"func m3() bool { return checkOne() }\n\n" +
		"func m4() bool { return checkOne() }\n\n" +
		"func Bind() bool { m1(); m2(); m3(); m4(); return checkOne() }\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func checkOne() bool { return false }\n\n"+
		"func m1() bool { return checkOne() }\n\n"+
		"func m2() bool { return checkOne() }\n\n"+
		"func m3() bool { return checkOne() }\n\n"+
		"func m4() bool { return checkOne() }\n\n"+
		"func Bind() bool { m1(); m2(); m3(); m4(); return checkOne() }\n")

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
	shown := 0
	for _, name := range []string{"func m1() bool", "func m2() bool", "func m3() bool", "func m4() bool"} {
		if strings.Contains(in.NewCode, name) {
			shown++
		}
	}
	if shown != maxContextBlocks {
		t.Fatalf("want exactly %d of the four context functions shown, got %d in %q", maxContextBlocks, shown, in.NewCode)
	}
	if !strings.Contains(in.NewCode, "1 further unchanged reference") {
		t.Fatalf("want a note that 1 context block was omitted, got %q", in.NewCode)
	}
}

var combineHandlersReqs = []store.Requirement{
	{ID: "FR-4", Kind: "outcome", Text: "combineHandlers merges handlers up to a fixed limit.", Quote: "combineHandlers merges handlers up to a fixed limit."},
}

const combineHandlersReply = `{"items":[{"req":"FR-4","status":"implemented","how":"Merges via make().","symbols":[{"id":"x.combineHandlers","role":"implements","sub_stmts":[3,3]}]}]}`

const combineHandlersSrc = "package x\n\n" +
	"const abortLimit = 63\n\n" +
	"func assert1(ok bool, msg string) {}\n\n" +
	"func combineHandlers(n, m int) []int {\n" +
	"\tfinalSize := n + m\n" +
	"\tassert1(finalSize < abortLimit, \"too many handlers\")\n" +
	"\tmerged := make([]int, finalSize)\n" +
	"\treturn merged\n" +
	"}\n"

// TestCheckSymbolFlagsReferenceThroughCorrelatedSiblingStatement is
// the external validation pack's own tenth-round miss, D1, end to
// end: combineHandlers' own anchor (statement 3, make(...)) never
// itself mentions abortLimit -- only the limit check just before it
// (statement 2, assert1) does, correlated through the shared local
// variable finalSize. Lowering abortLimit must still flag FR-4, even
// though the anchored statement's own text never changes.
func TestCheckSymbolFlagsReferenceThroughCorrelatedSiblingStatement(t *testing.T) {
	st, r, _ := setup(t, combineHandlersSrc, combineHandlersReqs, combineHandlersReply)

	r.Write("f.go", "package x\n\n"+
		"const abortLimit = 31\n\n"+
		"func assert1(ok bool, msg string) {}\n\n"+
		"func combineHandlers(n, m int) []int {\n"+
		"\tfinalSize := n + m\n"+
		"\tassert1(finalSize < abortLimit, \"too many handlers\")\n"+
		"\tmerged := make([]int, finalSize)\n"+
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
}

// TestCheckSymbolIgnoresUnrelatedConstWhenAnchorSharesNoIdentifier is
// the control: TestReferencedSymbolsInRangeOnlyLooksAtThoseStatements's
// own shape, end to end -- two unrelated statements, sharing no
// identifier at all, must still never leak a reference across them.
func TestCheckSymbolIgnoresUnrelatedConstWhenAnchorSharesNoIdentifier(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Configure sets the redirect flag.", Quote: "Configure sets the redirect flag."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Configure","role":"implements","sub_stmts":[1,1]}]}]}`
	src := "package x\n\nconst MaxUpload = 32 << 20\n\n" +
		"func Configure() (bool, int64) {\n\tredirect := true\n\tmaxMem := MaxUpload\n\treturn redirect, maxMem\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\nconst MaxUpload = 64 << 20\n\n"+
		"func Configure() (bool, int64) {\n\tredirect := true\n\tmaxMem := MaxUpload\n\treturn redirect, maxMem\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("redirect's own statement shares no identifier with MaxUpload's: got %v, want ok", req.State)
	}
}

var loggerParamReqs = []store.Requirement{
	{ID: "FR-9", Kind: "outcome", Text: "The log line includes the path, the status, and the latency.", Quote: "The log line includes the path, the status, and the latency."},
}

const loggerParamReply = `{"items":[{"req":"FR-9","status":"implemented","how":"Builds the log param.","symbols":[{"id":"x.Build","role":"implements","sub_field":"Path"}]}]}`

const loggerParamSrc = "package x\n\n" +
	"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n" +
	"func statusOf() int { return 200 }\n\n" +
	"func Build(path string) Param {\n" +
	"\tparam := Param{}\n" +
	"\tparam.StatusCode = statusOf()\n" +
	"\tparam.Latency = 5\n" +
	"\tparam.Path = path\n" +
	"\treturn param\n" +
	"}\n"

// TestCheckSymbolFlagsSiblingOverrideDroppedOutsideNarrowedField is
// the external validation pack's own tenth-round miss, S14/S17, end
// to end: FR-9 narrows to sub_field "Path", but StatusCode is a
// further piece of the exact same struct, set elsewhere in the same
// function -- dropping it outright must still flag FR-9, even though
// Path's own statement never changes.
func TestCheckSymbolFlagsSiblingOverrideDroppedOutsideNarrowedField(t *testing.T) {
	st, r, _ := setup(t, loggerParamSrc, loggerParamReqs, loggerParamReply)

	r.Write("f.go", "package x\n\n"+
		"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n"+
		"func statusOf() int { return 200 }\n\n"+
		"func Build(path string) Param {\n"+
		"\tparam := Param{}\n"+
		"\tparam.Latency = 5\n"+ // StatusCode's own override dropped
		"\tparam.Path = path\n"+
		"\treturn param\n"+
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

// TestCheckSymbolFlagsSiblingOverrideEditedInPlaceOutsideNarrowedField
// is the external validation pack's own tenth-round miss, S18, end to
// end: Latency's own value expression edited in place, same
// statement, same field name -- still a further piece of the same
// struct FR-9's own text concerns.
func TestCheckSymbolFlagsSiblingOverrideEditedInPlaceOutsideNarrowedField(t *testing.T) {
	st, r, _ := setup(t, loggerParamSrc, loggerParamReqs, loggerParamReply)

	r.Write("f.go", "package x\n\n"+
		"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n"+
		"func statusOf() int { return 200 }\n\n"+
		"func Build(path string) Param {\n"+
		"\tparam := Param{}\n"+
		"\tparam.StatusCode = statusOf()\n"+
		"\tparam.Latency = 5 - 5\n"+ // Latency's own value edited in place
		"\tparam.Path = path\n"+
		"\treturn param\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "FR-9")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed", req.State)
	}
}

// TestCheckSymbolIgnoresUnrelatedEditWhenFieldIsAPureLiteralKey is
// the control, the exact shape
// TestSubFieldStableWhenUnrelatedFieldChanges already guards at the
// codeindex level: a field set only by a literal key (no receiver to
// correlate through at all) must stay exactly as narrow as before --
// this new mechanism must never engage for it.
func TestCheckSymbolIgnoresUnrelatedEditWhenFieldIsAPureLiteralKey(t *testing.T) {
	st, r, _ := setup(t, subFieldSrc, []store.Requirement{subFieldReqs[0]},
		`{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`)

	r.Write("f.go", "package x\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  false,\n\t}\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("a sibling LITERAL key changed, not an override; O-1 names a different field: got %v, want ok", got)
	}
}

// TestCheckSymbolBothSiblingOverrideFieldsFlagEachOthersEdit documents
// a deliberate, accepted tradeoff: unlike two sibling LITERAL-key
// fields (TestCheckSymbolScopesChangedReferenceToItsOwnSubField,
// which must stay fully independent -- a real, previously-fixed
// misattribution bug, G18), two requirements each narrowed via a
// SEPARATE OVERRIDE statement on the SAME receiver variable are now
// BOTH watching each other's own sibling-override set, so editing
// either one flags both. This mirrors the already-accepted
// combineHandlers shape (FR-4 and LIM-2 sharing one exact anchor, both
// correctly flagging together) rather than reopening G18: the two
// fields here are genuinely two pieces of the SAME struct being
// assembled in the SAME narrow code region, not two independent,
// cleanly-separable literal keys. If this ever needs to be split
// apart again, a sibling's own claim (another ref's SubField on the
// very same symbol) is the natural place to exclude it -- not
// attempted here since no real field-testing case has asked for it.
func TestCheckSymbolBothSiblingOverrideFieldsFlagEachOthersEdit(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "FR-A", Kind: "outcome", Text: "The log line includes the status.", Quote: "The log line includes the status."},
		{ID: "FR-B", Kind: "outcome", Text: "The log line includes the latency.", Quote: "The log line includes the latency."},
	}
	reply := `{"items":[
		{"req":"FR-A","status":"implemented","how":"x","symbols":[{"id":"x.Build","role":"implements","sub_field":"StatusCode"}]},
		{"req":"FR-B","status":"implemented","how":"x","symbols":[{"id":"x.Build","role":"implements","sub_field":"Latency"}]}
	]}`
	st, r, _ := setup(t, loggerParamSrc, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n"+
		"func statusOf() int { return 404 }\n\n"+ // StatusCode's own value changed
		"func Build(path string) Param {\n"+
		"\tparam := Param{}\n"+
		"\tparam.StatusCode = statusOf()\n"+
		"\tparam.Latency = 5\n"+
		"\tparam.Path = path\n"+
		"\treturn param\n"+
		"}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "FR-A").State; got != ReqChanged {
		t.Fatalf("FR-A's own field changed directly: got %v, want changed", got)
	}
	if got := reqByID(t, rep, "FR-B").State; got != ReqChanged {
		t.Fatalf("FR-B shares param with FR-A's own sibling override: got %v, want changed", got)
	}
}
