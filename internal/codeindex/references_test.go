package codeindex

import "testing"

// TestReferencedSymbolsFindsPackageLevelConstVarFunc checks the basic
// case: a function that reads a package-level const, a package-level
// var and calls a package-level func all get reported, in ID order.
func TestReferencedSymbolsFindsPackageLevelConstVarFunc(t *testing.T) {
	src := "package x\n\n" +
		"const Limit = 5\n" +
		"var Counter = 0\n" +
		"func Helper() int { return 1 }\n" +
		"func F() int {\n" +
		"\tif Counter > Limit {\n" +
		"\t\treturn Helper()\n" +
		"\t}\n" +
		"\treturn 0\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"x.Counter", "x.Helper", "x.Limit"}
	if len(refs) != len(want) {
		t.Fatalf("got %d refs, want %d: %+v", len(refs), len(want), refs)
	}
	for i, w := range want {
		if refs[i].ID != w {
			t.Fatalf("refs[%d] = %q, want %q", i, refs[i].ID, w)
		}
	}
}

// TestDirectReferencesStopsAtDepthOne is G54's own motivating case:
// unlike ReferencedSymbols (which extends one further level,
// catching a depth-2 change), DirectReferences must return ONLY F's
// own depth-1 reference (G, not G's own depth-1 reference H) -- the
// drift package's own check-time bridge-shielding needs exactly this
// narrower view to avoid over-reaching past what a bridge's own
// owner actually tracks.
func TestDirectReferencesStopsAtDepthOne(t *testing.T) {
	src := "package x\n\n" +
		"func H() int { return 1 }\n\n" +
		"func G() int { return H() }\n\n" +
		"func F() int { return G() }\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.DirectReferences("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.G" {
		t.Fatalf("want only x.G (depth 1), got %+v", refs)
	}
}

// TestReferencedSymbolsIgnoresOtherPackages checks that a selector
// into an imported package reports nothing, regardless of whether
// this package's own type happens to have a same-named method --
// found necessary specifically because this project resolves a
// selector's method name without any receiver-type information: if
// strings.ToUpper were treated as a same-package method candidate
// purely because the selector shape looks the same, an import would
// collide with completely unrelated local code.
func TestReferencedSymbolsIgnoresOtherPackages(t *testing.T) {
	src := "package x\n\n" +
		"import \"strings\"\n\n" +
		"func F() string {\n" +
		"\treturn strings.ToUpper(\"hi\")\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("want no references, got %+v", refs)
	}
}

// TestReferencedSymbolsFindsMethodCall is 0003 Round 7's own finding:
// a method call (`t.Method()`) was invisible to ReferencedSymbols
// before this, missing real cases (gin's ClientIP, a two-level
// validate call) -- now resolved by matching the selector's own name
// against this package's methods, with no receiver-type resolution.
func TestReferencedSymbolsFindsMethodCall(t *testing.T) {
	src := "package x\n\n" +
		"type T struct{}\n\n" +
		"func (t T) Method() int { return 1 }\n\n" +
		"func F(t T) int {\n" +
		"\treturn t.Method()\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.T.Method" {
		t.Fatalf("want exactly [x.T.Method], got %+v", refs)
	}
}

// TestReferencedSymbolsFindsMethodValue checks that a method used as
// a value (never called), the other real case 0003 Round 7 named
// ("a function passed as a value"), resolves the same way a call
// does -- both are the identical AST shape (a SelectorExpr), called
// or not.
func TestReferencedSymbolsFindsMethodValue(t *testing.T) {
	src := "package x\n\n" +
		"type T struct{}\n\n" +
		"func (t T) Method() int { return 1 }\n\n" +
		"func F(t T) func() int {\n" +
		"\treturn t.Method\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.T.Method" {
		t.Fatalf("want exactly [x.T.Method], got %+v", refs)
	}
}

// TestReferencedSymbolsFindsTwoLevelMethodCall checks the "a two-
// level validate call" case named in 0003 Round 7: the selector's own
// base need not be a bare identifier at all (a.b.Method(), not just
// a.Method()) for the method name itself to still resolve.
func TestReferencedSymbolsFindsTwoLevelMethodCall(t *testing.T) {
	src := "package x\n\n" +
		"type Inner struct{}\n" +
		"func (i Inner) Validate() bool { return true }\n\n" +
		"type Outer struct{ Inner Inner }\n\n" +
		"func F(o Outer) bool {\n" +
		"\treturn o.Inner.Validate()\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.Inner.Validate" {
		t.Fatalf("want exactly [x.Inner.Validate], got %+v", refs)
	}
}

// TestReferencedSymbolsReportsAllAmbiguousMethodMatches: two
// different types in the same package both having a same-named
// method is a real, accepted ambiguity (no receiver-type resolution)
// -- resolved by reporting every match, never guessing, the same
// false-positive-over-false-negative tradeoff this package already
// makes elsewhere.
func TestReferencedSymbolsReportsAllAmbiguousMethodMatches(t *testing.T) {
	src := "package x\n\n" +
		"type A struct{}\n" +
		"func (a A) Close() {}\n\n" +
		"type B struct{}\n" +
		"func (b B) Close() {}\n\n" +
		"func F(a A) {\n" +
		"\ta.Close()\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].ID != "x.A.Close" || refs[1].ID != "x.B.Close" {
		t.Fatalf("want both x.A.Close and x.B.Close, got %+v", refs)
	}
}

// TestReferencedSymbolsMethodCallExcludesSelf: a method that calls
// itself recursively, or calls a same-named method on a different
// receiver, must not report its own ID back as a reference to itself.
func TestReferencedSymbolsMethodCallExcludesSelf(t *testing.T) {
	src := "package x\n\n" +
		"type T struct{}\n\n" +
		"func (t T) Recurse(n int) int {\n" +
		"\tif n <= 0 {\n" +
		"\t\treturn 0\n" +
		"\t}\n" +
		"\treturn t.Recurse(n - 1)\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.T.Recurse")
	refs, err := ix.ReferencedSymbols("x.T.Recurse")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("want no self-reference, got %+v", refs)
	}
}

// TestReferencedSymbolsErrorsOnNonFuncSymbol checks the same
// restriction selectStmts already has: only a func or method has
// references worth naming.
func TestReferencedSymbolsErrorsOnNonFuncSymbol(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nconst N = 5\n", "x.N")
	if _, err := ix.ReferencedSymbols("x.N"); err == nil {
		t.Fatal("want an error for a non-func/method symbol")
	}
}

// TestReferencedSymbolsNoFalseNegativeOnShadowedName documents the
// accepted tradeoff: a local variable that shadows a package-level
// name of the same type is still reported as a reference, since there
// is no scope tracking. This is a deliberate false positive, not a
// bug -- the alternative (full scope resolution) is the weight this
// project avoids.
func TestReferencedSymbolsNoFalseNegativeOnShadowedName(t *testing.T) {
	src := "package x\n\n" +
		"const Limit = 5\n\n" +
		"func F() int {\n" +
		"\tLimit := 10\n" + // shadows the package-level const
		"\treturn Limit\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.Limit" {
		t.Fatalf("want the shadowed name still reported as a reference, got %+v", refs)
	}
}

// TestReferencedSymbolsDeduplicatesAndSkipsSelf checks that a symbol
// referenced more than once is reported once, and that a recursive
// call to the function itself is never reported as a reference to
// itself.
func TestReferencedSymbolsDeduplicatesAndSkipsSelf(t *testing.T) {
	src := "package x\n\n" +
		"const Limit = 5\n\n" +
		"func F(n int) int {\n" +
		"\tif n > Limit {\n" +
		"\t\treturn Limit\n" +
		"\t}\n" +
		"\tif n == 0 {\n" +
		"\t\treturn 0\n" +
		"\t}\n" +
		"\treturn F(n - 1)\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.Limit" {
		t.Fatalf("want exactly one deduplicated reference and no self-reference, got %+v", refs)
	}
}

// TestReferencedSymbolsIgnoresSelectorRightHandName is the real false
// match found against gin: the symbol's own package happens to
// declare a top-level New, unrelated to a call to the standard
// library's log.New in the body -- log.New's Sel ("New") must not be
// treated as a reference to x.New just because the names collide.
func TestReferencedSymbolsIgnoresSelectorRightHandName(t *testing.T) {
	src := "package x\n\n" +
		"import \"log\"\n\n" +
		"func New() int { return 1 }\n\n" +
		"func F() {\n" +
		"\tlog.New(nil, \"\", 0)\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("log.New should never be mistaken for x.New, got %+v", refs)
	}
}

// TestReferencedSymbolsIgnoresStructLiteralFieldKeys checks that a
// struct literal's field key is never treated as a reference, even
// when it happens to share a name with a real package-level symbol.
func TestReferencedSymbolsIgnoresStructLiteralFieldKeys(t *testing.T) {
	src := "package x\n\n" +
		"const Name = \"unrelated\"\n\n" +
		"type T struct{ Name string }\n\n" +
		"func F() T {\n" +
		"\treturn T{Name: \"hi\"}\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("a struct literal's field key should never be treated as a reference, got %+v", refs)
	}
}

// TestReferencedSymbolsStillFindsGenuineSamePackageReference is the
// regression guard for the two fixes above: a real bare reference
// elsewhere in the same function, alongside a selector and a struct
// literal, must still be found.
func TestReferencedSymbolsStillFindsGenuineSamePackageReference(t *testing.T) {
	src := "package x\n\n" +
		"import \"log\"\n\n" +
		"const Limit = 5\n\n" +
		"type T struct{ Name string }\n\n" +
		"func F() T {\n" +
		"\tlog.Println(Limit)\n" +
		"\treturn T{Name: \"hi\"}\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.Limit" {
		t.Fatalf("want exactly the genuine reference to x.Limit, got %+v", refs)
	}
}

// engineWithTwoFieldsSrc is the real bug a third gin field-test round
// found: New sets two fields in one composite literal, only one of
// which actually reads a package-level const -- the whole-body
// ReferencedSymbols (used unscoped by both Fill and Ack before this)
// attached that const to *either* field's own ref, regardless of
// which field actually touched it.
const engineWithTwoFieldsSrc = "package x\n\n" +
	"const MaxUpload = 32 << 20\n\n" +
	"type Engine struct {\n\tRedirectTrailingSlash bool\n\tMaxMultipartMemory int64\n}\n\n" +
	"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tMaxMultipartMemory: MaxUpload,\n\t}\n}\n"

func TestReferencedSymbolsInFieldOnlyLooksAtThatField(t *testing.T) {
	ix, _ := buildOne(t, engineWithTwoFieldsSrc, "x.New")

	refs, err := ix.ReferencedSymbolsInField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("RedirectTrailingSlash does not itself reference MaxUpload, want no refs, got %+v", refs)
	}

	refs2, err := ix.ReferencedSymbolsInField("x.New", "MaxMultipartMemory")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs2) != 1 || refs2[0].ID != "x.MaxUpload" {
		t.Fatalf("MaxMultipartMemory's own value is MaxUpload, want exactly [x.MaxUpload], got %+v", refs2)
	}
}

// engineWithTwoStmtsSrc is the same bug, for sub_stmts instead of
// sub_field: two statements in one function, only one references a
// package-level const.
const engineWithTwoStmtsSrc = "package x\n\n" +
	"const MaxUpload = 32 << 20\n\n" +
	"func Configure() (bool, int64) {\n\tredirect := true\n\tmaxMem := MaxUpload\n\treturn redirect, maxMem\n}\n"

func TestReferencedSymbolsInRangeOnlyLooksAtThoseStatements(t *testing.T) {
	ix, _ := buildOne(t, engineWithTwoStmtsSrc, "x.Configure")

	refs, err := ix.ReferencedSymbolsInRange("x.Configure", 1, 1) // "redirect := true"
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("statement 1 does not reference MaxUpload, want no refs, got %+v", refs)
	}

	refs2, err := ix.ReferencedSymbolsInRange("x.Configure", 2, 2) // "maxMem := MaxUpload"
	if err != nil {
		t.Fatal(err)
	}
	if len(refs2) != 1 || refs2[0].ID != "x.MaxUpload" {
		t.Fatalf("statement 2 references MaxUpload, want exactly [x.MaxUpload], got %+v", refs2)
	}
}

// combineHandlersCorrelatedSrc is gin's own tenth round, D1, shape:
// a limit check (assert1) guarding the anchor's own make() call,
// sharing the anchor's own local variable (finalSize) -- the only
// statement that references the package-level const abortLimit at
// all.
const combineHandlersCorrelatedSrc = "package x\n\n" +
	"const abortLimit = 63\n\n" +
	"func assert1(ok bool, msg string) {}\n\n" +
	"func combineHandlers(n, m int) []int {\n" +
	"\tfinalSize := n + m\n" +
	"\tassert1(finalSize < abortLimit, \"too many handlers\")\n" +
	"\tmerged := make([]int, finalSize)\n" +
	"\treturn merged\n" +
	"}\n"

// TestReferencedSymbolsInRangeFindsReferenceThroughCorrelatedSiblingCall
// is G67 (gin's tenth round, D1): the anchor
// (statement 3, make([]int, finalSize)) does not itself mention
// abortLimit at all -- only the limit check just before it
// (statement 2) does. Sharing the local variable finalSize with the
// anchor's own call arguments is what correlates the two statements;
// without it, abortLimit would stay invisible to a ref narrowed to
// statement 3 alone, the exact miss the external validation pack's
// own harness found.
func TestReferencedSymbolsInRangeFindsReferenceThroughCorrelatedSiblingCall(t *testing.T) {
	ix, _ := buildOne(t, combineHandlersCorrelatedSrc, "x.combineHandlers")

	refs, err := ix.ReferencedSymbolsInRange("x.combineHandlers", 3, 3) // "merged := make([]int, finalSize)"
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"x.abortLimit", "x.assert1"}
	if len(refs) != len(want) {
		t.Fatalf("want exactly %v via the shared finalSize correlation, got %+v", want, refs)
	}
	for i, w := range want {
		if refs[i].ID != w {
			t.Fatalf("refs[%d] = %q, want %q (full: %+v)", i, refs[i].ID, w, refs)
		}
	}
}

// TestReferencedSymbolsInRangeIgnoresSiblingNotSharingACallArgument is
// the regression guard: a sibling statement that shares NO identifier
// with the anchor's own call arguments must not pull in anything,
// even when it is a call statement referencing a package-level
// symbol of its own -- correlation is required, proximity alone is
// not enough.
func TestReferencedSymbolsInRangeIgnoresSiblingNotSharingACallArgument(t *testing.T) {
	src := "package x\n\n" +
		"const Unrelated = 1\n\n" +
		"func logIt(x int) {}\n\n" +
		"func sum(a, b int) int { return a + b }\n\n" +
		"func F(n, m int) int {\n" +
		"\tlogIt(Unrelated)\n" + // shares no identifier with the anchor below
		"\treturn sum(n, m)\n" + // the anchor: a call, args n, m
		"}\n"
	ix, _ := buildOne(t, src, "x.F")

	refs, err := ix.ReferencedSymbolsInRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.sum" {
		t.Fatalf("want exactly [x.sum] (the anchor's own call), never x.Unrelated or x.logIt (no shared identifier), got %+v", refs)
	}
}

// TestReferencedSymbolsFindsCrossPackageVar is the real gap a fourth
// gin field-test round found (binding.JSON swapped for a different
// implementation): a package-qualified bare reference (pkg.Name) to
// another package's own exported const/var/func, in the *same*
// repository (never a stdlib or third-party import -- those are
// never indexed at all, so they can never match by accident), now
// resolves by exact import-path + name, no go/types involved.
func TestReferencedSymbolsFindsCrossPackageVar(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"binding/binding.go": "package binding\n\n" +
			"type Binding interface{ Bind() bool }\n\n" +
			"type jsonBinding struct{}\n" +
			"func (jsonBinding) Bind() bool { return true }\n\n" +
			"var JSON Binding = jsonBinding{}\n",
		"gin.go": "package x\n\n" +
			"import \"x/binding\"\n\n" +
			"func ShouldBindJSON() bool {\n\treturn binding.JSON.Bind()\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := ix.ReferencedSymbols("x.ShouldBindJSON")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x/binding.JSON" {
		t.Fatalf("want exactly [x/binding.JSON], got %+v", refs)
	}
}

// TestReferencedSymbolsIgnoresStdlibSelector checks that a stdlib (or
// any non-indexed) import's own selector still never matches anything
// -- it simply isn't in ix at all, so the lookup fails closed.
func TestReferencedSymbolsIgnoresStdlibSelector(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"import \"strings\"\n\n" +
			"var New = 5\n\n" +
			"func F() string {\n\treturn strings.ToUpper(\"hi\")\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := ix.ReferencedSymbols("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("want no references (strings.ToUpper is never indexed), got %+v", refs)
	}
}

// TestReferencedSymbolsFollowsOneMoreLevel is the real gin case a
// field-testing round found: a changed reference two calls below a
// linked symbol (Bind -> decodeJSON -> validate) was invisible when
// ReferencedSymbols only ever followed one level. Bind's own body
// never mentions validate at all -- only decodeJSON does.
func TestReferencedSymbolsFollowsOneMoreLevel(t *testing.T) {
	src := "package x\n\n" +
		"func validate() bool { return true }\n\n" +
		"func decodeJSON() bool { return validate() }\n\n" +
		"func Bind() bool { return decodeJSON() }\n"
	ix, _ := buildOne(t, src, "x.Bind")
	refs, err := ix.ReferencedSymbols("x.Bind")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range refs {
		ids = append(ids, r.ID)
	}
	if len(refs) != 2 || ids[0] != "x.decodeJSON" || ids[1] != "x.validate" {
		t.Fatalf("want [x.decodeJSON x.validate], got %+v", ids)
	}
}

// TestReferencedSymbolsStopsAtTwoLevels is the control: a third level
// (decodeJSON -> validate -> helper) is NOT followed -- fingerprint
// tracking this project explicitly scopes to depth 2, not full
// transitive closure, to keep it bounded.
func TestReferencedSymbolsStopsAtTwoLevels(t *testing.T) {
	src := "package x\n\n" +
		"func helper() bool { return true }\n\n" +
		"func validate() bool { return helper() }\n\n" +
		"func decodeJSON() bool { return validate() }\n\n" +
		"func Bind() bool { return decodeJSON() }\n"
	ix, _ := buildOne(t, src, "x.Bind")
	refs, err := ix.ReferencedSymbols("x.Bind")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		if r.ID == "x.helper" {
			t.Fatalf("want depth capped at 2, but x.helper (depth 3) was included: %+v", refs)
		}
	}
}

// TestReferencedSymbolsDepthTwoExcludesCycleBackToRoot checks that a
// depth-2 path cycling back to the root symbol itself (A -> B -> A)
// does not make A appear as its own reference.
func TestReferencedSymbolsDepthTwoExcludesCycleBackToRoot(t *testing.T) {
	src := "package x\n\n" +
		"func B() bool { return A() }\n\n" +
		"func A() bool { return B() }\n"
	ix, _ := buildOne(t, src, "x.A")
	refs, err := ix.ReferencedSymbols("x.A")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.B" {
		t.Fatalf("want exactly [x.B], got %+v", refs)
	}
}

// TestReferencedSymbolsFilteredExcludesOwnedBridge is the real gin
// case an eighth field-test round found: handleHTTPRequest calls
// redirectTrailingSlash (level 1), which calls redirectRequest
// (level 2) -- but redirectTrailingSlash is itself FR-1's own direct
// link, so every OTHER requirement linked to handleHTTPRequest
// following depth-2 through it just duplicated a change FR-1 already
// correctly reports, on every redirect-related edit. Excluding the
// bridge (not the depth-2 symbol itself) means redirectTrailingSlash
// still counts as an ordinary level-1 reference -- only expansion
// through it stops.
func TestReferencedSymbolsFilteredExcludesOwnedBridge(t *testing.T) {
	src := "package x\n\n" +
		"func redirectRequest() bool { return true }\n\n" +
		"func redirectTrailingSlash() bool { return redirectRequest() }\n\n" +
		"func handleHTTPRequest() bool { return redirectTrailingSlash() }\n"
	ix, _ := buildOne(t, src, "x.handleHTTPRequest")

	unfiltered, err := ix.ReferencedSymbols("x.handleHTTPRequest")
	if err != nil {
		t.Fatal(err)
	}
	foundUnfiltered := false
	for _, r := range unfiltered {
		if r.ID == "x.redirectRequest" {
			foundUnfiltered = true
		}
	}
	if !foundUnfiltered {
		t.Fatalf("want x.redirectRequest reachable without filtering, got %+v", unfiltered)
	}

	filtered, err := ix.ReferencedSymbolsFiltered("x.handleHTTPRequest", map[string]bool{"x.redirectTrailingSlash": true})
	if err != nil {
		t.Fatal(err)
	}
	foundBridge, foundDepth2 := false, false
	for _, r := range filtered {
		switch r.ID {
		case "x.redirectTrailingSlash":
			foundBridge = true
		case "x.redirectRequest":
			foundDepth2 = true
		}
	}
	if !foundBridge {
		t.Fatalf("want the excluded bridge still present as a level-1 reference, got %+v", filtered)
	}
	if foundDepth2 {
		t.Fatalf("want redirectRequest excluded (only reachable through the excluded bridge), got %+v", filtered)
	}
}
