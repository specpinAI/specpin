package codeindex

import (
	"strings"
	"testing"
)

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

// threeStmtFunc has three top-level statements: 1 "a := 1", 2 "b := 2",
// 3 "return a + b".
const threeStmtFunc = "package x\n\nfunc F() int {\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"

// TestFingerprintRangeMatchesWholeStatements checks that the sub-range
// fingerprint depends only on the statements actually selected, not on
// anything else in the function: the same two statements, at the same
// statement indices, surrounded by different code in two separate
// functions, hash the same.
func TestFingerprintRangeMatchesWholeStatements(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc F() int {\n\tx := 0\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n", "x.F")
	fp1, err := ix.FingerprintRange("x.F", 2, 3) // "a := 1" and "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\nfunc G() int {\n\ty := 9\n\tz := 8\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n", "x.G")
	fp2, err := ix2.FingerprintRange("x.G", 3, 4) // same two statements, different surroundings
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
	base, err := ix.FingerprintRange("x.F", 1, 2) // "a := 1" and "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	commented := "package x\n\nfunc F() int {\n\ta := 1 // one\n\tb := 2 // two\n\treturn a + b\n}\n"
	ix2, _ := buildOne(t, commented, "x.F")
	fp2, err := ix2.FingerprintRange("x.F", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("a comment inside the range should not change the fingerprint: %s vs %s", base, fp2)
	}

	reformatted := "package x\n\nfunc F() int {\n\ta  :=  1\n\tb  :=  2\n\treturn a + b\n}\n"
	ix3, _ := buildOne(t, reformatted, "x.F")
	fp3, err := ix3.FingerprintRange("x.F", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp3 {
		t.Fatalf("reformatting inside the range should not change the fingerprint: %s vs %s", base, fp3)
	}
}

// TestFingerprintRangeImmuneToCommentsAndBlankLinesAbove is the exact
// false positive real field-testing found: addressing a sub-range by
// line number meant a comment or blank line added *above* it (anywhere
// in the function, not even touching the range itself) shifted which
// line the range pointed at, producing a false "changed". Addressing
// by statement index instead means a comment or blank line never
// shifts anything, because neither is a statement at all.
func TestFingerprintRangeImmuneToCommentsAndBlankLinesAbove(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 2, 2) // "b := 2", statement 2
	if err != nil {
		t.Fatal(err)
	}

	withCommentAndBlanksAbove := "package x\n\nfunc F() int {\n\t// a new comment\n\n\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"
	ix2, _ := buildOne(t, withCommentAndBlanksAbove, "x.F")
	fp2, err := ix2.FingerprintRange("x.F", 2, 2) // still statement 2
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("a comment and blank lines added above the range should not shift it: %s vs %s", base, fp2)
	}
}

// TestFingerprintRangeStillShiftsOnInsertedStatement documents the
// known, accepted residual limitation: unlike a comment or blank line,
// inserting a whole new *statement* before the range still shifts
// which statement index the range now names. Fully eliminating this
// would need identifier- or content-based matching, a bigger future
// change (0003); this test exists so that limit is asserted on
// purpose, not discovered by surprise.
func TestFingerprintRangeStillShiftsOnInsertedStatement(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 2, 2) // "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	withExtraStatement := "package x\n\nfunc F() int {\n\tx := 0\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"
	ix2, _ := buildOne(t, withExtraStatement, "x.F")
	fp2, err := ix2.FingerprintRange("x.F", 2, 2) // now "a := 1", not "b := 2"
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("inserting a new statement before the range is expected to shift it (a known limit)")
	}
}

// TestFingerprintRangeChangesWithCode checks the two things that
// matter most: editing a statement inside the range changes it, and
// editing a different statement in the same function, outside the
// range, does not.
func TestFingerprintRangeChangesWithCode(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 2, 2) // "b := 2" only
	if err != nil {
		t.Fatal(err)
	}

	insideChanged := "package x\n\nfunc F() int {\n\ta := 1\n\tb := 20\n\treturn a + b\n}\n"
	ix2, _ := buildOne(t, insideChanged, "x.F")
	fp2, err := ix2.FingerprintRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("editing the statement inside the range should change its fingerprint")
	}

	outsideChanged := "package x\n\nfunc F() int {\n\ta := 100\n\tb := 2\n\treturn a + b\n}\n"
	ix3, _ := buildOne(t, outsideChanged, "x.F")
	fp3, err := ix3.FingerprintRange("x.F", 2, 2)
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
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	if _, err := ix.FingerprintRange("x.F", 1, 10); err == nil {
		t.Fatal("want an error for a statement range beyond the symbol's own statement count")
	}
}

// TestFingerprintRangeStableRegardlessOfPosition checks the whole
// point of addressing by statement index: the same statement, at the
// same index, gives the same fingerprint whether the function starts
// on line 3 of its file or much later, with unrelated code in between.
func TestFingerprintRangeStableRegardlessOfPosition(t *testing.T) {
	ix, _ := buildOne(t, threeStmtFunc, "x.F")
	base, err := ix.FingerprintRange("x.F", 2, 2) // "b := 2"
	if err != nil {
		t.Fatal(err)
	}

	padded := "package x\n\n// padding above to push F further down the file.\nconst Unrelated = 1\n\nfunc F() int {\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"
	ix2, sym2 := buildOne(t, padded, "x.F")
	if sym2.StartLine == 1 {
		t.Fatal("test fixture did not actually move F")
	}
	fp2, err := ix2.FingerprintRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("the same statement index should hash the same regardless of the symbol's absolute position: %s vs %s", base, fp2)
	}
}

// TestFingerprintRangeCatchesLaterReassignment is the real gin case a
// fifth field-test round found: a sub_stmts range selecting the
// statement that builds a struct literal, later overridden by a
// statement *outside* the selected range -- the selected statement's
// own text never changes, but the field's effective value does, and
// FingerprintRange must notice (the same fix FingerprintField already
// has for sub_field, now also applied to sub_stmts).
func TestFingerprintRangeCatchesLaterReassignment(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"something-else\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.New")
	base, err := ix.FingerprintRange("x.New", 1, 1) // just the struct-literal statement
	if err != nil {
		t.Fatal(err)
	}

	changed := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"yet-another-value\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix2, _ := buildOne(t, changed, "x.New")
	fp2, err := ix2.FingerprintRange("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("changing the later (out-of-range) reassignment's value should change the fingerprint even though the selected statement's own text did not")
	}
}

// TestFingerprintRangeIgnoresARemovedOverrideWithTheSameEffectiveValue
// is FingerprintField's own "last assignment wins" design, applied to
// sub_stmts' own override folding: the selected statement's own text
// is always part of the fingerprint (by design -- that is what
// sub_stmts anchors), but the OVERRIDES folded in beyond it now only
// count the last one per field, not every one combined. Removing an
// earlier override that an unconditional later one always overwrote
// anyway changes nothing about the symbol's actual behavior, so it
// must not change the fingerprint either, even though the selected
// statement's own text is identical in both versions.
func TestFingerprintRangeIgnoresARemovedOverrideWithTheSameEffectiveValue(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"something-else\"\n" + // a now-irrelevant earlier override
		"\tengine.SecureJSONPrefix = \"final\"\n" + // the one that actually governs
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.New")
	base, err := ix.FingerprintRange("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}

	withoutEarlierOverride := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"final\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix2, _ := buildOne(t, withoutEarlierOverride, "x.New")
	fp2, err := ix2.FingerprintRange("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatal("removing an override that the final, unconditional one always overwrote anyway should not change the fingerprint")
	}
}

// TestRangeOverrideSourceAndLinesFindTheReassignment is explain's own
// gap closed: FingerprintRange already folds a later reassignment
// into the fingerprint, but nothing showed its actual text or
// location -- the selected range's own lines never move, so a
// presentation layer had no way to show what had actually drifted.
func TestRangeOverrideSourceAndLinesFindTheReassignment(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"something-else\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.New")

	got, err := ix.RangeOverrideSource("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `engine.SecureJSONPrefix = "something-else"`) {
		t.Fatalf("want the override statement's own text, got %q", got)
	}

	lines, err := ix.RangeOverrideLines("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].File != "f.go" || lines[0].Lines[0] != 7 {
		t.Fatalf("want one override on line 7 of f.go, got %+v", lines)
	}

	// The selected range's own statements set no field at all: both
	// return cleanly empty, not an error.
	if got2, err := ix.RangeOverrideSource("x.New", 3, 3); err != nil || got2 != "" { // the "return engine" statement
		t.Fatalf("want empty, no error when the range sets no field, got %q, %v", got2, err)
	}
}

// TestLiteralFieldStatementFindsTheSoleLiteralStatement is the real
// gin shape (G50): New's only top-level call is an irrelevant debug
// print, so StatementCallNames finds nothing to narrow by, but its
// one assignment sets a dozen Engine fields in a single composite
// literal -- the statement this is built to find.
func TestLiteralFieldStatementFindsTheSoleLiteralStatement(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"type Engine struct {\n\tUnescapePathValues bool\n\tRemoveExtraSlash bool\n}\n\n"+
		"func debugPrint() {}\n\n"+
		"func New() *Engine {\n"+
		"\tdebugPrint()\n"+
		"\tengine := &Engine{\n\t\tUnescapePathValues: true,\n\t\tRemoveExtraSlash: false,\n\t}\n"+
		"\treturn engine\n"+
		"}\n", "x.New")
	pos, err := ix.LiteralFieldStatement("x.New")
	if err != nil {
		t.Fatal(err)
	}
	if pos != 2 {
		t.Fatalf("want statement 2 (the composite literal assignment), got %d", pos)
	}
}

// TestLiteralFieldStatementErrorsWhenNoStatementQualifies is the
// control: a function with no struct-literal field at all (Default's
// own shape, a plain call chain) must error, not guess at a position.
func TestLiteralFieldStatementErrorsWhenNoStatementQualifies(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"type Engine struct{}\n"+
		"func (*Engine) Use() {}\n\n"+
		"func New() *Engine { return &Engine{} }\n\n"+
		"func Default() *Engine {\n"+
		"\tengine := New()\n"+
		"\tengine.Use()\n"+
		"\treturn engine\n"+
		"}\n", "x.Default")
	if _, err := ix.LiteralFieldStatement("x.Default"); err == nil {
		t.Fatal("want an error: Default sets no struct-literal field at all")
	}
}

// TestLiteralFieldStatementErrorsWhenTwoStatementsQualify is the
// other control: two different statements each setting their own
// struct-literal field is a genuine ambiguity, never guessed at.
func TestLiteralFieldStatementErrorsWhenTwoStatementsQualify(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"type A struct{ X bool }\n"+
		"type B struct{ Y bool }\n\n"+
		"func F() (*A, *B) {\n"+
		"\ta := &A{X: true}\n"+
		"\tb := &B{Y: true}\n"+
		"\treturn a, b\n"+
		"}\n", "x.F")
	if _, err := ix.LiteralFieldStatement("x.F"); err == nil {
		t.Fatal("want an error: two statements each set a struct-literal field")
	}
}

// TestCallStatementsOutsideRangeCountsOnlyCallStatements is G55's own
// direct check, carried forward to G66's own replacement: a plain,
// non-call statement (an if/for block, an increment, a bare-
// identifier return, a composite-literal assignment) never
// contributes to the set at all -- only a top-level CALL does.
// stmtStart 0 means "no range to exclude," the whole function.
func TestCallStatementsOutsideRangeCountsOnlyCallStatements(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func logIt() {}\n\n"+
		"func F(n int) int {\n"+
		"\tif n > 0 {\n"+ // a plain if, never counts on its own
		"\t\treturn n\n"+
		"\t}\n"+
		"\tn++\n"+ // a plain increment, never counts
		"\tlogIt()\n"+ // a real call: counts
		"\treturn n\n"+ // a bare-identifier return, never counts
		"}\n", "x.F")
	withCall, err := ix.CallStatementsOutsideRange("x.F", 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"func logIt() {}\n\n"+
		"func F(n int) int {\n"+
		"\tif n > 0 {\n"+
		"\t\treturn n\n"+
		"\t}\n"+
		"\tn++\n"+
		"\treturn n\n"+ // logIt() removed; nothing call-shaped left at all
		"}\n", "x.F")
	withoutCall, err := ix2.CallStatementsOutsideRange("x.F", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if withCall == withoutCall {
		t.Fatal("want the fingerprint to change when the only call statement is removed")
	}
}

// TestCallStatementsOutsideRangeExcludesTheRangeItself confirms a
// call INSIDE stmtStart..stmtEnd never contributes -- only calls
// OUTSIDE the given range do.
func TestCallStatementsOutsideRangeExcludesTheRangeItself(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func logIt() {}\n\n"+
		"func checkIt() bool { return true }\n\n"+
		"func F() bool {\n"+
		"\tlogIt()\n"+ // statement 1: inside the excluded range
		"\treturn checkIt()\n"+ // statement 2: outside
		"}\n", "x.F")
	excludingStmt1, err := ix.CallStatementsOutsideRange("x.F", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	excludingNothing, err := ix.CallStatementsOutsideRange("x.F", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if excludingStmt1 == excludingNothing {
		t.Fatal("want excluding statement 1 to change the result -- logIt() must drop out of the set")
	}
}

// TestCallStatementsOutsideRangeExcludesFieldOverrideAssignments is
// the real gin case (X7) G55 must not regress: a field refactored out
// of its struct literal into a plain assignment, same effective
// value, must not read as new code just because moving it added a
// statement -- a field-override assignment never counts, even if its
// own right-hand side happens to be a call.
func TestCallStatementsOutsideRangeExcludesFieldOverrideAssignments(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"type Engine struct{ Timeout int }\n\n"+
		"func defaultTimeout() int { return 5 }\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{}\n"+
		"\tengine.Timeout = defaultTimeout()\n"+ // a field override, even though its RHS is a call
		"\treturn engine\n"+
		"}\n", "x.New")
	withOverride, err := ix.CallStatementsOutsideRange("x.New", 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"type Engine struct{ Timeout int }\n\n"+
		"func defaultTimeout() int { return 5 }\n\n"+
		"func New() *Engine {\n"+
		"\tengine := &Engine{}\n"+
		"\treturn engine\n"+ // the field override removed entirely
		"}\n", "x.New")
	withoutOverride, err := ix2.CallStatementsOutsideRange("x.New", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if withOverride != withoutOverride {
		t.Fatal("want a field-override assignment, even with a call right-hand side, to never contribute to the set")
	}
}

// TestCallStatementsOutsideRangeChangesWhenACallsOwnContentIsEdited
// is G66's own motivating case (gin's tenth round, Y3): a limit
// check's own comparison operator edited in place, SAME call
// statement, SAME count -- invisible to a bare count, visible to a
// content fingerprint.
func TestCallStatementsOutsideRangeChangesWhenACallsOwnContentIsEdited(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func assert1(ok bool, msg string) {}\n\n"+
		"func F(n int) int {\n"+
		"\tassert1(n < 10, \"too many\")\n"+ // outside the anchor
		"\treturn n\n"+ // the anchor
		"}\n", "x.F")
	before, err := ix.CallStatementsOutsideRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"func assert1(ok bool, msg string) {}\n\n"+
		"func F(n int) int {\n"+
		"\tassert1(n <= 10, \"too many\")\n"+ // < changed to <=, same call, same count
		"\treturn n\n"+
		"}\n", "x.F")
	after, err := ix2.CallStatementsOutsideRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("want the fingerprint to change when a call's own argument is edited in place")
	}
}

// TestCallStatementsOutsideRangeChangesWhenACallIsReplacedByANoOp is
// G66's other motivating case (Y4/Y5): a call replaced outright by a
// harmless non-call statement, the TOTAL statement count UNCHANGED --
// invisible to drift's own total-count removal check (G63), visible
// here since the call itself disappears from the set.
func TestCallStatementsOutsideRangeChangesWhenACallIsReplacedByANoOp(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func abort() {}\n\n"+
		"func F(code int) int {\n"+
		"\tabort()\n"+ // outside the anchor
		"\treturn code\n"+ // the anchor
		"}\n", "x.F")
	before, err := ix.CallStatementsOutsideRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"func abort() {}\n\n"+
		"func F(code int) int {\n"+
		"\t_ = code\n"+ // abort() replaced by a no-op; same statement COUNT
		"\treturn code\n"+
		"}\n", "x.F")
	after, err := ix2.CallStatementsOutsideRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("want the fingerprint to change when a call is replaced by a non-call statement, even with the total count unchanged")
	}
}

// TestCallStatementsOutsideRangeIgnoresHarmlessNonCallInsertion is
// the regression guard for the FULL content-fingerprint design this
// project tried and rejected: a harmless NON-call statement inserted
// outside the anchor (the exact shape of gin's own S1) must not
// change the result at all.
func TestCallStatementsOutsideRangeIgnoresHarmlessNonCallInsertion(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func logIt() {}\n\n"+
		"func F(n int) int {\n"+
		"\tlogIt()\n"+
		"\treturn n\n"+
		"}\n", "x.F")
	before, err := ix.CallStatementsOutsideRange("x.F", 2, 2)
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"func logIt() {}\n\n"+
		"func F(n int) int {\n"+
		"\tlogIt()\n"+
		"\t_ = 1\n"+ // a harmless, non-call insertion
		"\treturn n\n"+
		"}\n", "x.F")
	after, err := ix2.CallStatementsOutsideRange("x.F", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("want a harmless non-call insertion to leave the fingerprint unchanged")
	}
}

// TestCallStatementsOutsideRangeIgnoresReordering confirms the set is
// order-independent: two calls outside the anchor merely swapped,
// with nothing added, removed or edited, must not read as changed.
func TestCallStatementsOutsideRangeIgnoresReordering(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func a() {}\nfunc b() {}\n\n"+
		"func F(n int) int {\n"+
		"\ta()\n"+
		"\tb()\n"+
		"\treturn n\n"+ // the anchor
		"}\n", "x.F")
	before, err := ix.CallStatementsOutsideRange("x.F", 3, 3)
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"func a() {}\nfunc b() {}\n\n"+
		"func F(n int) int {\n"+
		"\tb()\n"+
		"\ta()\n"+
		"\treturn n\n"+
		"}\n", "x.F")
	after, err := ix2.CallStatementsOutsideRange("x.F", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("want reordering two calls, nothing added or removed, to leave the fingerprint unchanged")
	}
}

// TestTopLevelStatementCountDropsWhenANonCallStatementIsRemoved is
// G63's own motivating case (gin's tenth round, S7/S10): the
// too-many-handlers check removed from a real combineHandlers-shaped
// function is an IF block, not call-shaped at all, so
// TopLevelCallStatementCount's own metric can never see it appear or
// disappear. The TOTAL count, blind to shape, catches the removal.
func TestTopLevelStatementCountDropsWhenANonCallStatementIsRemoved(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\n"+
		"func F(n int) int {\n"+
		"\tif n > 100 {\n"+ // the "too many handlers" check
		"\t\tpanic(\"too many\")\n"+
		"\t}\n"+
		"\treturn n\n"+ // the anchor
		"}\n", "x.F")
	before, err := ix.TopLevelStatementCount("x.F")
	if err != nil {
		t.Fatal(err)
	}

	ix2, _ := buildOne(t, "package x\n\n"+
		"func F(n int) int {\n"+
		"\treturn n\n"+ // the check removed; the anchor itself untouched
		"}\n", "x.F")
	after, err := ix2.TopLevelStatementCount("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if after >= before {
		t.Fatalf("want the total to drop when a non-call statement outside the anchor is removed, got %d then %d", before, after)
	}
}
