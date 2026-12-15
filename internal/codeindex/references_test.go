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

// TestReferencedSymbolsIgnoresOtherPackagesAndMethodCalls checks that
// a selector into another package, and a method call on a value (no
// receiver-type resolution attempted), report nothing -- only a bare
// identifier matching this package's own top-level symbols counts.
func TestReferencedSymbolsIgnoresOtherPackagesAndMethodCalls(t *testing.T) {
	src := "package x\n\n" +
		"import \"strings\"\n\n" +
		"type T struct{}\n\n" +
		"func (t T) Method() int { return 1 }\n\n" +
		"func F(t T) int {\n" +
		"\tstrings.ToUpper(\"hi\")\n" +
		"\treturn t.Method()\n" +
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
