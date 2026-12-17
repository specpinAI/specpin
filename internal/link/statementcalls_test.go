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

// TestFillAutoNarrowsWholeSymbolLinkWhenTwoArgumentNamesShareOneStatement
// is the real gin case (G49): the requirement names BOTH Logger and
// Recovery, the two argument names Use(Logger(), Recovery()) collects
// for the SAME statement -- before this, scoring by name saw Logger
// and Recovery as two equally-scored, genuinely different candidates
// and rejected the match as an unresolvable tie, leaving Default a
// whole-symbol link that flagged on any edit to it at all, not just
// the one statement the requirement actually concerns.
func TestFillAutoNarrowsWholeSymbolLinkWhenTwoArgumentNamesShareOneStatement(t *testing.T) {
	ix := defaultWithMiddlewareIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Default", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Default installs the Logger and Recovery middleware.", Quote: "Default installs the Logger and Recovery middleware."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{2, 2} {
		t.Fatalf("want auto-narrowed to statement 2 (both Logger and Recovery name the same statement), got SubStmts %+v", got.SubStmts)
	}
}

// newWithUnescapePathValuesIndex builds an index mimicking gin's real
// New: its only top-level call is an irrelevant debug print
// (StatementCallNames finds nothing worth narrowing by), but its one
// assignment statement sets several Engine fields in a single
// composite literal -- the real shape behind the FR-5 regression
// (G50): sub_stmts/sub_field auto-narrowing never even got a chance
// to run, because nothing ever gave New() a sub_stmts anchor in the
// first place.
func newWithUnescapePathValuesIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct {\n" +
			"\tRedirectTrailingSlash bool\n" +
			"\tUnescapePathValues bool\n" +
			"\tRemoveExtraSlash bool\n" +
			"}\n\n" +
			"func debugPrintWARNINGNew() {}\n\n" +
			"func New() *Engine {\n" +
			"\tdebugPrintWARNINGNew()\n" +
			"\tengine := &Engine{\n" +
			"\t\tRedirectTrailingSlash: true,\n" +
			"\t\tUnescapePathValues:    true,\n" +
			"\t\tRemoveExtraSlash:      false,\n" +
			"\t}\n" +
			"\treturn engine\n" +
			"}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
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

// TestFillAutoNarrowsWholeSymbolLinkToFieldViaSoleLiteralStatement is
// the real gin case (FR-5, G50): a whole-symbol link on New, which
// makes no call worth narrowing by at all (StatementCallNames finds
// only the irrelevant debugPrintWARNINGNew), must still narrow all
// the way to UnescapePathValues when the requirement's own text
// unambiguously names it -- via the function's own sole struct-
// literal statement, not a call name.
func TestFillAutoNarrowsWholeSymbolLinkToFieldViaSoleLiteralStatement(t *testing.T) {
	ix := newWithUnescapePathValuesIndex(t)
	items := []store.LinkItem{
		{Req: "FR-5", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "FR-5", Kind: "outcome", Text: "Path segments are unescaped by default.", Quote: "Path segments are unescaped by default."},
	}
	filled, notes := Fill(items, reqs, ix)
	if len(notes) != 0 {
		t.Fatalf("auto-narrowing should not itself produce a note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubField != "UnescapePathValues" {
		t.Fatalf("want auto-narrowed to UnescapePathValues, got SubField %q, SubStmts %+v", got.SubField, got.SubStmts)
	}
	if got.SubStmts == nil || *got.SubStmts != [2]int{2, 2} {
		t.Fatalf("want SubStmts anchored to statement 2 (the struct literal), got %+v", got.SubStmts)
	}
}

// TestFillDoesNotNarrowWholeSymbolLinkWhenNoLiteralFieldMatches is the
// control: a requirement naming none of New's own fields must stay a
// whole-symbol link, not guess.
func TestFillDoesNotNarrowWholeSymbolLinkWhenNoLiteralFieldMatches(t *testing.T) {
	ix := newWithUnescapePathValuesIndex(t)
	items := []store.LinkItem{
		{Req: "O-2", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-2", Kind: "outcome", Text: "No middleware is attached by default.", Quote: "No middleware is attached by default."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts != nil || got.SubField != "" {
		t.Fatalf("want no auto-narrow (nothing in the text names a field), got SubStmts %+v, SubField %q", got.SubStmts, got.SubField)
	}
}

// handleRequestFixture builds an index mimicking the real gin shape
// behind the G48 regression (HARDER6): one function (handleRequest)
// with three behaviorally distinct statements, plus two unrelated
// symbols whose own doc comments repeat "status," "not" and "found"
// generically -- padding those three words' document frequency so
// they sit at idf's own floor, exactly like "http" did in gin's real
// repository (appearing in nearly every requirement's own text and
// nearly every HTTP-handling symbol's own name).
func handleRequestFixture(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"// unescapePath is not found to change request status here.\n" +
			"func unescapePath(s string) string { return s }\n\n" +
			"// checkMethod reports a status that is not found elsewhere.\n" +
			"func checkMethod() bool { return true }\n\n" +
			"// serveError reports a status that is not found elsewhere.\n" +
			"func serveError(code int) {}\n\n" +
			"var StatusNotFound = 404\n\n" +
			"func handleRequest() {\n" +
			"\tunescapePath(\"x\")\n" +
			"\tcheckMethod()\n" +
			"\tserveError(StatusNotFound)\n" +
			"}\n",
		"other.go": "package x\n\n" +
			"// Status reports whether the request is not yet found.\n" +
			"func unrelated1() {}\n\n" +
			"// The status was not found here either.\n" +
			"func unrelated2() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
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

// TestFillDoesNotNarrowToAGenericSharedWordAcrossStatements is G48's
// own end-to-end regression case (HARDER6): a requirement whose only
// overlap with any of handleRequest's own call/argument names is the
// generic "status"/"not"/"found" (from the StatusNotFound argument to
// serveError, itself a catch-all error path) must stay whole, not
// narrow to serveError's own statement -- the real gin bug, where
// three unrelated requirements (FR-2, FR-3, FR-5) all narrowed to the
// exact same wrong statement this way, silently dropping the real
// behavior (the 405 block, the unescape logic) each one actually
// concerned.
func TestFillDoesNotNarrowToAGenericSharedWordAcrossStatements(t *testing.T) {
	ix := handleRequestFixture(t)
	items := []store.LinkItem{
		{Req: "FR-2", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.handleRequest", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "FR-2", Kind: "outcome", Text: "The status is not found for an unmatched route.", Quote: "The status is not found for an unmatched route."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts != nil {
		t.Fatalf("want no auto-narrow (the only shared word, \"status\"/\"not\"/\"found,\" is generic), got SubStmts %+v", got.SubStmts)
	}
}

// TestFillStillNarrowsToASpecificStatementAmongTheSameCandidates is
// the positive control for the same fixture: a requirement naming the
// real, specific behavior (unescaping a path) must still narrow
// correctly -- the idf floor only excludes a GENERIC match, not every
// match.
func TestFillStillNarrowsToASpecificStatementAmongTheSameCandidates(t *testing.T) {
	ix := handleRequestFixture(t)
	items := []store.LinkItem{
		{Req: "FR-5", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.handleRequest", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "FR-5", Kind: "outcome", Text: "Path segments are unescaped before matching.", Quote: "Path segments are unescaped before matching."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{1, 1} {
		t.Fatalf("want auto-narrowed to statement 1 (unescapePath), got SubStmts %+v", got.SubStmts)
	}
}

// handleHTTPRequestFixtureG53 builds an index mimicking the exact
// shape behind the G53 regression (HARDER7): handleHTTPRequest's own
// parameter is named "c" (gin's own *Context), passed as a bare
// argument to redirectRequest -- "c" becomes a candidate name (G40's
// own argument-name collection) despite carrying zero real signal.
// "c" is deliberately given to only TWO of six symbols here (not
// checkMethod's own parameter, and not any of three unrelated
// padding funcs), so its own document frequency stays low enough to
// score an elevated idf under G48's OLD floor check alone -- gin's
// own real numbers ("their IDF is 4 and 5") -- reproducing the exact
// bug: a short, rare-in-the-corpus name can clear G48's specificity
// bar despite matching almost any text by coincidence.
func handleHTTPRequestFixtureG53(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"func checkMethod(req int) bool { return true }\n\n" +
			"func redirectRequest(c int) {}\n\n" +
			"func handleHTTPRequest(c int) {\n" +
			"\tcheckMethod(1)\n" +
			"\tredirectRequest(c)\n" +
			"}\n\n" +
			"func unrelated1() {}\n\n" +
			"func unrelated2() {}\n\n" +
			"func unrelated3() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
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

// TestFillDoesNotNarrowOnAOneLetterArgumentName is the real gin
// regression (G53, HARDER7): a one-letter receiver/argument name like
// "c" used to satisfy the word-count ratio on its own one-word
// candidate name by matching as a bare SUBSTRING anywhere in the
// requirement's text ("c" inside "matches"), even though G48's own
// idf floor did not stop it (a short, rare-in-the-corpus name can
// still score an artificially high idf). A word this short must
// never count as a candidate's own word at all.
func TestFillDoesNotNarrowOnAOneLetterArgumentName(t *testing.T) {
	ix := handleHTTPRequestFixtureG53(t)
	items := []store.LinkItem{
		{Req: "FR-2", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.handleHTTPRequest", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "FR-2", Kind: "outcome", Text: "The response matches what was expected.", Quote: "The response matches what was expected."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts != nil {
		t.Fatalf("want no auto-narrow (the only \"match\" is the single letter \"c\" buried inside \"matches\"), got SubStmts %+v", got.SubStmts)
	}
}

// redirectRenderFixtureG53 builds an index mimicking the real gin
// shape behind FR-12's own HARDER7 miss: a method named Render on a
// type named Redirect calls another type's own Redirect method
// (http.Redirect-shaped, a selector call whose own callee name is
// literally "Redirect") -- a candidate name that is nothing but the
// receiver type's own name, guaranteed to appear in almost any
// requirement describing it.
func redirectRenderFixtureG53(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Redirect struct{ Code int }\n\n" +
			"type Writer struct{}\n\n" +
			"func (Writer) Redirect(code int) {}\n\n" +
			"func logRender() {}\n\n" +
			"func checkStatusRange(code int) bool { return code >= 300 }\n\n" +
			"func (red Redirect) Render(w Writer) {\n" +
			"\tlogRender()\n" +
			"\tcheckStatusRange(red.Code)\n" +
			"\tw.Redirect(red.Code)\n" +
			"}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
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

// TestFillDoesNotNarrowOnAReceiverTypeNameOnlyCandidate is the real
// gin regression (G53, HARDER7, FR-12): "Redirect," a candidate call
// name collected from `w.Redirect(...)`, is nothing but the symbol's
// own receiver type's own name -- it will appear in nearly any
// requirement describing a Redirect, not because that ONE statement
// is specifically what the requirement means. The real match
// (checkStatusRange, naming the actual status-code check) must win
// instead.
func TestFillDoesNotNarrowOnAReceiverTypeNameOnlyCandidate(t *testing.T) {
	ix := redirectRenderFixtureG53(t)
	items := []store.LinkItem{
		{Req: "FR-12", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.Redirect.Render", Role: store.Implements},
		}},
	}
	reqs := []store.Requirement{
		{ID: "FR-12", Kind: "outcome", Text: "Redirect accepts only a status code in the 3xx range.", Quote: "Redirect accepts only a status code in the 3xx range."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{2, 2} {
		t.Fatalf("want auto-narrowed to statement 2 (checkStatusRange), not the Redirect call, got SubStmts %+v", got.SubStmts)
	}
}
