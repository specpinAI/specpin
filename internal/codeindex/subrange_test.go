package codeindex

import "testing"

// buildOne builds a one-file module and returns its index and the
// given symbol's current Symbol. t.Fatal's on any problem, since every
// test here assumes a clean build.
func buildOne(t *testing.T, src string, id string) (*Index, Symbol) {
	t.Helper()
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   src,
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %v", ix.Errors)
	}
	sym, ok := ix.Lookup(id)
	if !ok {
		t.Fatalf("missing symbol %q", id)
	}
	return ix, sym
}

const threeStmtFunc = "package x\n\nfunc F() int {\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"

// TestFingerprintRangeMatchesWholeStatements checks that the sub-range
// fingerprint depends only on the statements actually selected, not on
// anything else in the function: the same two statements, surrounded
// by different code in two separate functions, hash the same.
func TestFingerprintRangeMatchesWholeStatements(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc F() int {\n\tx := 0\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n", "x.F")
	fp1, err := ix.FingerprintRange("x.F", 3, 4) // "a := 1" and "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\nfunc G() int {\n\ty := 9\n\tz := 8\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n", "x.G")
	fp2, err := ix2.FingerprintRange("x.G", 4, 5) // same two statements, different surroundings
	if err != nil {
		t.Fatal(err)
	}
	if fp1 != fp2 {
		t.Fatalf("same selected statements should hash the same regardless of surrounding code: %s vs %s", fp1, fp2)
	}
}

// TestFingerprintRangeIgnoresCommentsAndFormatting mirrors
// TestFingerprintIgnoresComments/TestFingerprintIgnoresFormatting for a
// sub-range: a comment or reformat inside the range does not change it.
func TestFingerprintRangeIgnoresCommentsAndFormatting(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 2, 3) // "a := 1" and "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	// Trailing comments only, so no extra line is inserted -- an
	// own-line comment would shift every later statement's relative
	// line number, which is a different (and already documented)
	// limitation of a line-relative range, not what this test means to
	// isolate.
	commented := "package x\n\nfunc F() int {\n\ta := 1 // one\n\tb := 2 // two\n\treturn a + b\n}\n"
	ix2, _ := buildOne(t, commented, "x.F")
	fp2, err := ix2.FingerprintRange("x.F", 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("a comment inside the range should not change the fingerprint: %s vs %s", base, fp2)
	}

	reformatted := "package x\n\nfunc F() int {\n\ta  :=  1\n\tb  :=  2\n\treturn a + b\n}\n"
	ix3, _ := buildOne(t, reformatted, "x.F")
	fp3, err := ix3.FingerprintRange("x.F", 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp3 {
		t.Fatalf("reformatting inside the range should not change the fingerprint: %s vs %s", base, fp3)
	}
}

// TestFingerprintRangeChangesWithCode checks the two things that
// matter most: editing a line inside the range changes it, and editing
// a different statement in the same function, outside the range, does
// not.
func TestFingerprintRangeChangesWithCode(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 3, 3) // "b := 2" only
	if err != nil {
		t.Fatal(err)
	}

	insideChanged := "package x\n\nfunc F() int {\n\ta := 1\n\tb := 20\n\treturn a + b\n}\n"
	ix2, _ := buildOne(t, insideChanged, "x.F")
	fp2, err := ix2.FingerprintRange("x.F", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("editing the line inside the range should change its fingerprint")
	}

	outsideChanged := "package x\n\nfunc F() int {\n\ta := 100\n\tb := 2\n\treturn a + b\n}\n"
	ix3, _ := buildOne(t, outsideChanged, "x.F")
	fp3, err := ix3.FingerprintRange("x.F", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp3 {
		t.Fatal("editing a different statement outside the range should not change its fingerprint")
	}
}

func TestFingerprintRangeRejectsNonFunc(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nconst N = 5\n", "x.N")
	if _, err := ix.FingerprintRange("x.N", 1, 1); err == nil {
		t.Fatal("want an error for a non-func/method symbol")
	}
}

func TestFingerprintRangeRejectsOutOfBounds(t *testing.T) {
	ix, sym := buildOne(t, threeStmtFunc, "x.F")
	span := sym.EndLine - sym.StartLine + 1
	if _, err := ix.FingerprintRange("x.F", 1, span+5); err == nil {
		t.Fatal("want an error for a range beyond the symbol's own lines")
	}
}

func TestFingerprintRangeRejectsPartialStatement(t *testing.T) {
	src := "package x\n\nfunc F() int {\n\treturn 1 +\n\t\t2\n}\n"
	ix, _ := buildOne(t, src, "x.F")
	// Line 2 (rel) is "return 1 +", line 3 (rel) is "\t\t2" -- the single
	// return statement spans both; a range covering only the first line
	// cuts through it.
	if _, err := ix.FingerprintRange("x.F", 2, 2); err == nil {
		t.Fatal("want an error for a range cutting through a multi-line statement")
	}
}

func TestFingerprintRangeRejectsEmptySelection(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	// Relative line 1 is "func F() int {" itself -- no statement there.
	if _, err := ix.FingerprintRange("x.F", 1, 1); err == nil {
		t.Fatal("want an error for a range selecting no statement")
	}
}

// TestFingerprintRangeRelativeToCurrentStart checks the whole point of
// using a relative range: the same statements give the same
// fingerprint whether the function starts on line 3 of its file or
// much later, as long as nothing earlier in the function itself
// changed.
func TestFingerprintRangeRelativeToCurrentStart(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 3, 3) // "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	padded := "package x\n\n// padding above to push F further down the file.\nconst Unrelated = 1\n\nfunc F() int {\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"
	ix2, sym2 := buildOne(t, padded, "x.F")
	if sym2.StartLine == 1 {
		t.Fatal("test fixture did not actually move F")
	}
	fp2, err := ix2.FingerprintRange("x.F", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("the same relative range should hash the same regardless of the symbol's absolute position: %s vs %s", base, fp2)
	}
}
