package codeindex

import (
	"strings"
	"testing"
)

// engineDefaultsFunc is the real motivating case (0003 Round 9): one
// statement building one struct literal sets several fields at once,
// something sub_stmts (statement-indexed) cannot separate.
const engineDefaultsFunc = "package x\n\n" +
	"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
	"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n"

func TestFingerprintFieldMatchesNamedField(t *testing.T) {
	ix, _ := buildOne(t, engineDefaultsFunc, "x.New")
	if _, err := ix.FingerprintField("x.New", "RedirectTrailingSlash"); err != nil {
		t.Fatal(err)
	}
}

// TestFingerprintFieldIgnoresUnrelatedFieldChange is the whole point:
// changing a sibling field in the very same struct literal must not
// change this field's own fingerprint.
func TestFingerprintFieldIgnoresUnrelatedFieldChange(t *testing.T) {
	ix, _ := buildOne(t, engineDefaultsFunc, "x.New")
	base, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}

	siblingChanged := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  false,\n\t}\n}\n"
	ix2, _ := buildOne(t, siblingChanged, "x.New")
	fp2, err := ix2.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("an unrelated sibling field changing should not change this field's fingerprint: %s vs %s", base, fp2)
	}
}

func TestFingerprintFieldChangesWithValue(t *testing.T) {
	ix, _ := buildOne(t, engineDefaultsFunc, "x.New")
	base, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}

	changed := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n"
	ix2, _ := buildOne(t, changed, "x.New")
	fp2, err := ix2.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("changing the field's own value should change its fingerprint")
	}
}

// TestFingerprintFieldIgnoresCommentsAndFormatting mirrors the same
// check sub_stmts already has.
func TestFingerprintFieldIgnoresCommentsAndFormatting(t *testing.T) {
	ix, _ := buildOne(t, engineDefaultsFunc, "x.New")
	base, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}

	reformatted := "package x\n\n" +
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash:  true, // default on\n\t\tForwardedByClientIP: true,\n\t}\n}\n"
	ix2, _ := buildOne(t, reformatted, "x.New")
	fp2, err := ix2.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatalf("a comment or reformat should not change the fingerprint: %s vs %s", base, fp2)
	}
}

func TestFingerprintFieldRejectsNonFunc(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nconst N = 5\n", "x.N")
	if _, err := ix.FingerprintField("x.N", "Foo"); err == nil {
		t.Fatal("want an error for a non-func/method symbol")
	}
}

func TestFingerprintFieldErrorsWhenFieldNotFound(t *testing.T) {
	ix, _ := buildOne(t, engineDefaultsFunc, "x.New")
	if _, err := ix.FingerprintField("x.New", "NoSuchField"); err == nil {
		t.Fatal("want an error for a field that does not exist anywhere in the body")
	}
}

// TestFingerprintFieldErrorsWhenAmbiguous: two different struct
// literals in the same function sharing a field name is ambiguous --
// which one was meant is not guessed.
func TestFingerprintFieldErrorsWhenAmbiguous(t *testing.T) {
	src := "package x\n\n" +
		"type A struct{ Timeout int }\n" +
		"type B struct{ Timeout int }\n\n" +
		"func F() (*A, *B) {\n\treturn &A{Timeout: 1}, &B{Timeout: 2}\n}\n"
	ix, _ := buildOne(t, src, "x.F")
	if _, err := ix.FingerprintField("x.F", "Timeout"); err == nil {
		t.Fatal("want an error when more than one field shares this key")
	}
}

// TestFingerprintFieldIgnoresMapLiteralKeys is the real false-positive
// risk a struct-only filter avoids: a map literal keyed by a bare
// identifier constant looks, syntactically, just like a struct
// literal's own "Key: Value" -- without the type-shape check, a map
// entry keyed by "Foo" would be mistaken for a struct field named Foo.
func TestFingerprintFieldIgnoresMapLiteralKeys(t *testing.T) {
	src := "package x\n\n" +
		"const Foo = \"foo\"\n\n" +
		"func F() map[string]int {\n\treturn map[string]int{Foo: 1}\n}\n"
	ix, _ := buildOne(t, src, "x.F")
	if _, err := ix.FingerprintField("x.F", "Foo"); err == nil {
		t.Fatal("want an error: a map literal's key is never a struct-literal field")
	}
}

func TestFingerprintFieldFindsLiteralAnywhereInBody(t *testing.T) {
	src := "package x\n\n" +
		"type Config struct{ Timeout int }\n\n" +
		"func F(ok bool) *Config {\n" +
		"\tif ok {\n" +
		"\t\treturn &Config{Timeout: 5}\n" +
		"\t}\n" +
		"\treturn &Config{Timeout: 10}\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.F")
	// Both branches have a Timeout field, so this is ambiguous -- but
	// the key point this test checks is that the nested one *inside*
	// the if-block is found at all (sub_stmts, by contrast, only ever
	// looks at top-level statements).
	if _, err := ix.FingerprintField("x.F", "Timeout"); err == nil {
		t.Fatal("want an error (ambiguous: both branches have a Timeout field)")
	}
}

func TestFieldLinesPointsAtTheKeyValueLine(t *testing.T) {
	ix, sym := buildOne(t, engineDefaultsFunc, "x.New")
	lines, err := ix.FieldLines("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if lines[0] <= sym.StartLine || lines[0] >= sym.EndLine {
		t.Fatalf("want the field's line strictly inside the symbol's own %d-%d, got %v", sym.StartLine, sym.EndLine, lines)
	}
}

// TestFingerprintFieldCatchesLaterReassignment is the real gin case a
// fourth field-test round found: New's struct literal sets a field,
// then a later statement in the same function reassigns it -- the
// literal's own value never changes, but the field's *effective*
// value does, and FingerprintField must notice.
func TestFingerprintFieldCatchesLaterReassignment(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"something-else\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.New")
	base, err := ix.FingerprintField("x.New", "SecureJSONPrefix")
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
	fp2, err := ix2.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("changing the later reassignment's value should change the fingerprint even though the literal's own value did not")
	}
}

// TestFingerprintFieldIgnoresLiteralValueWhenAnUnconditionalOverrideWins
// is the "last assignment wins" design itself (a sixth field-testing
// round's own fix): once an override unconditionally overwrites what
// the literal just set, the literal's own specific value has no
// effect on the symbol's actual behavior at all, so changing it alone
// must NOT change the fingerprint -- the opposite of this test's own
// name and assertion before this round, when every assignment was
// combined into one hash regardless of which one actually governed.
func TestFingerprintFieldIgnoresLiteralValueWhenAnUnconditionalOverrideWins(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"override\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.New")
	base, err := ix.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}

	changedLiteral := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"something-else-entirely\"}\n" +
		"\tengine.SecureJSONPrefix = \"override\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix2, _ := buildOne(t, changedLiteral, "x.New")
	fp2, err := ix2.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if base != fp2 {
		t.Fatal("the literal's own value should not matter once an unconditional override always wins")
	}
}

// TestFingerprintFieldChangesWithLiteralValueWhenNoOverride is the
// control: with no override at all, the literal's own value IS the
// effective value, and changing it must still change the fingerprint
// -- the "last assignment" is just the literal's own when nothing
// overrides it.
func TestFingerprintFieldChangesWithLiteralValueWhenNoOverride(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n\treturn &Engine{SecureJSONPrefix: \"while(1);\"}\n}\n"
	ix, _ := buildOne(t, src, "x.New")
	base, err := ix.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}

	changed := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n\treturn &Engine{SecureJSONPrefix: \"something-else\"}\n}\n"
	ix2, _ := buildOne(t, changed, "x.New")
	fp2, err := ix2.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("with no override, changing the literal's own value should still change the fingerprint")
	}
}

// TestFingerprintFieldFollowsAFieldMovedEntirelyOutOfItsLiteral is the
// real gin case a sixth field-testing round found: the field is no
// longer a key in any struct literal at all, kept only by a plain
// assignment elsewhere -- selectField must resolve this (nil
// *ast.KeyValueExpr, not an error), and the fingerprint must track
// the override's own value, not treat the missing literal key as
// "changed" regardless of whether the effective value actually moved.
func TestFingerprintFieldFollowsAFieldMovedEntirelyOutOfItsLiteral(t *testing.T) {
	withLiteral := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, withLiteral, "x.New")
	base, err := ix.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}

	movedOutSameValue := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{}\n" +
		"\tengine.SecureJSONPrefix = \"while(1);\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix2, _ := buildOne(t, movedOutSameValue, "x.New")
	fp2, err := ix2.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatalf("moving the field out of the literal, same value, should still resolve cleanly: %v", err)
	}
	if base != fp2 {
		t.Fatal("the effective value did not change (still \"while(1);\"), so the fingerprint should not either")
	}

	movedOutDifferentValue := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{}\n" +
		"\tengine.SecureJSONPrefix = \"something-else\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix3, _ := buildOne(t, movedOutDifferentValue, "x.New")
	fp3, err := ix3.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if base == fp3 {
		t.Fatal("a genuinely different effective value should still change the fingerprint")
	}
}

// TestFingerprintFieldErrorsWhenFieldIsNotEvenDeclaredOnTheType is the
// real control (G52 narrowed this from "set nowhere at all" to "not
// even a real field of the type"): a name that is not a genuine field
// of the literal's own struct type at all is still an error, never a
// guess.
func TestFingerprintFieldErrorsWhenFieldIsNotEvenDeclaredOnTheType(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine { return &Engine{} }\n"
	ix, _ := buildOne(t, src, "x.New")
	if _, err := ix.FingerprintField("x.New", "NotARealField"); err == nil {
		t.Fatal("want an error: the field does not exist on Engine at all")
	}
}

// TestFingerprintFieldResolvesAFieldDeclaredButAbsentFromTheLiteral is
// G52's own motivating case (gin's own O-2: "no middleware attached
// by default" names the Handlers field by implication, but New's own
// literal never gives it a key at all). A field genuinely declared on
// the literal's own struct type, even though THIS literal never sets
// it, now resolves -- a sentinel fingerprint, not an error -- so drift
// can still tell an absent field staying absent from one later given
// any real value.
func TestFingerprintFieldResolvesAFieldDeclaredButAbsentFromTheLiteral(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine { return &Engine{} }\n"
	ix, _ := buildOne(t, src, "x.New")
	fp, err := ix.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if fp == "" {
		t.Fatal("want a real sentinel fingerprint, not empty")
	}
}

// TestFingerprintFieldChangesWhenAnAbsentFieldIsLaterSet is the real
// drift case: an absent field's own sentinel fingerprint must change
// the moment the field actually gets a value, the same as any other
// field's own drift.
func TestFingerprintFieldChangesWhenAnAbsentFieldIsLaterSet(t *testing.T) {
	srcAbsent := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine { return &Engine{} }\n"
	ixAbsent, _ := buildOne(t, srcAbsent, "x.New")
	absentFP, err := ixAbsent.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}

	srcSet := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine { return &Engine{SecureJSONPrefix: \"while(1);\"} }\n"
	ixSet, _ := buildOne(t, srcSet, "x.New")
	setFP, err := ixSet.FingerprintField("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if absentFP == setFP {
		t.Fatal("want a different fingerprint once the field actually gets a value")
	}
}

// TestFieldLinesErrorsForAnAbsentFieldWithNoOverride is the control:
// an absent-but-declared field with nothing to point at anywhere
// returns an error (never an index-out-of-range panic), consistent
// with every other "nothing to show" case in this file.
func TestFieldLinesErrorsForAnAbsentFieldWithNoOverride(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine { return &Engine{} }\n"
	ix, _ := buildOne(t, src, "x.New")
	if _, err := ix.FieldLines("x.New", "SecureJSONPrefix"); err == nil {
		t.Fatal("want an error: nothing anchors this field anywhere")
	}
}

// TestFieldValueEmptyForAnAbsentFieldWithNoOverride checks FieldValue
// degrades to an empty string, not a crash, for the same case.
func TestFieldValueEmptyForAnAbsentFieldWithNoOverride(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine { return &Engine{} }\n"
	ix, _ := buildOne(t, src, "x.New")
	val, err := ix.FieldValue("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if val != "" {
		t.Fatalf("want empty (nothing to quote), got %q", val)
	}
}

// TestFieldOverrideSourceAndLinesFindTheReassignment is explain's own
// gap closed: FingerprintField already folds a later reassignment
// into the fingerprint, but nothing showed its actual text or
// location -- FieldLines always points at the literal's own
// (unchanged) line, so a presentation layer had no way to show what
// had actually drifted.
func TestFieldOverrideSourceAndLinesFindTheReassignment(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"something-else\"\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.New")

	got, err := ix.FieldOverrideSource("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `engine.SecureJSONPrefix = "something-else"`) {
		t.Fatalf("want the override statement's own text, got %q", got)
	}

	lines, err := ix.FieldOverrideLines("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].File != "f.go" || lines[0].Lines[0] != 7 {
		t.Fatalf("want one override on line 7 of f.go, got %+v", lines)
	}

	// The field with no override at all: both return cleanly empty,
	// not an error -- "no override" is the ordinary case, not a
	// failure.
	noOverride := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\treturn &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"}\n"
	ix2, _ := buildOne(t, noOverride, "x.New")
	if got2, err := ix2.FieldOverrideSource("x.New", "SecureJSONPrefix"); err != nil || got2 != "" {
		t.Fatalf("want empty, no error when there is no override, got %q, %v", got2, err)
	}
	if lines2, err := ix2.FieldOverrideLines("x.New", "SecureJSONPrefix"); err != nil || len(lines2) != 0 {
		t.Fatalf("want no lines, no error when there is no override, got %+v, %v", lines2, err)
	}
}

// TestFieldValueReturnsTheLiteralsOwnValue is the ordinary case: no
// override, so the field's own effective value is just the struct
// literal's own value text.
func TestFieldValueReturnsTheLiteralsOwnValue(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n\treturn &Engine{SecureJSONPrefix: \"while(1);\"}\n}\n"
	ix, _ := buildOne(t, src, "x.New")
	got, err := ix.FieldValue("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if got != `"while(1);"` {
		t.Fatalf("got %q, want %q", got, `"while(1);"`)
	}
}

// TestFieldValueReturnsTheLastOverridesValue checks the override
// case: the effective value is the last override's own text, not the
// literal's.
func TestFieldValueReturnsTheLastOverridesValue(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{ SecureJSONPrefix string }\n\n" +
		"func New() *Engine {\n" +
		"\tengine := &Engine{SecureJSONPrefix: \"while(1);\"}\n" +
		"\tengine.SecureJSONPrefix = \"override\"\n" +
		"\treturn engine\n}\n"
	ix, _ := buildOne(t, src, "x.New")
	got, err := ix.FieldValue("x.New", "SecureJSONPrefix")
	if err != nil {
		t.Fatal(err)
	}
	if got != `"override"` {
		t.Fatalf("got %q, want %q", got, `"override"`)
	}
}

// loggerParamFieldSrc is gin's own tenth round shape (FR-9): a
// closure assembles one struct across several override statements on
// the same receiver (param); sub_field narrows to one of them
// ("Path") while "StatusCode" and "Latency" are two further pieces of
// the exact same struct, set elsewhere in the same function.
const loggerParamFieldSrc = "package x\n\n" +
	"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n" +
	"func statusOf() int { return 200 }\n\n" +
	"func Build(path string) Param {\n" +
	"\tparam := Param{}\n" +
	"\tparam.StatusCode = statusOf()\n" +
	"\tparam.Latency = 5\n" +
	"\tparam.Path = path\n" +
	"\treturn param\n" +
	"}\n"

// TestSiblingOverridesOutsideFieldChangesWhenASiblingOverrideIsDropped
// is gin's own tenth round, S14/S17: a sibling override statement
// (StatusCode) removed outright, on the same receiver (param) as
// field's own override (Path) -- G68, G66's own other half,
// SiblingOverridesOutsideField, must see this even though Path's own
// statement never changed at all.
func TestSiblingOverridesOutsideFieldChangesWhenASiblingOverrideIsDropped(t *testing.T) {
	ix, _ := buildOne(t, loggerParamFieldSrc, "x.Build")
	before, err := ix.SiblingOverridesOutsideField("x.Build", "Path")
	if err != nil {
		t.Fatal(err)
	}

	src2 := "package x\n\n" +
		"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n" +
		"func statusOf() int { return 200 }\n\n" +
		"func Build(path string) Param {\n" +
		"\tparam := Param{}\n" +
		"\tparam.Latency = 5\n" + // StatusCode's own override dropped
		"\tparam.Path = path\n" +
		"\treturn param\n" +
		"}\n"
	ix2, _ := buildOne(t, src2, "x.Build")
	after, err := ix2.SiblingOverridesOutsideField("x.Build", "Path")
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("want the fingerprint to change when a sibling override is dropped outright")
	}
}

// TestSiblingOverridesOutsideFieldChangesWhenASiblingOverrideIsEditedInPlace
// is gin's own tenth round, S18: a sibling override's own value
// expression edited in place, same statement, same field name --
// invisible to a bare presence/absence check, visible to a content
// fingerprint.
func TestSiblingOverridesOutsideFieldChangesWhenASiblingOverrideIsEditedInPlace(t *testing.T) {
	ix, _ := buildOne(t, loggerParamFieldSrc, "x.Build")
	before, err := ix.SiblingOverridesOutsideField("x.Build", "Path")
	if err != nil {
		t.Fatal(err)
	}

	src2 := "package x\n\n" +
		"type Param struct {\n\tPath string\n\tStatusCode int\n\tLatency int\n}\n\n" +
		"func statusOf() int { return 200 }\n\n" +
		"func Build(path string) Param {\n" +
		"\tparam := Param{}\n" +
		"\tparam.StatusCode = statusOf()\n" +
		"\tparam.Latency = 5 - 5\n" + // Latency's own value edited in place
		"\tparam.Path = path\n" +
		"\treturn param\n" +
		"}\n"
	ix2, _ := buildOne(t, src2, "x.Build")
	after, err := ix2.SiblingOverridesOutsideField("x.Build", "Path")
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("want the fingerprint to change when a sibling override's own value is edited in place")
	}
}

// TestSiblingOverridesOutsideFieldEmptyForAPureLiteralKey confirms
// the safe boundary: a field set only by a struct literal's own key,
// never an override assignment, has no receiver variable to
// correlate through at all, so this is never trackable for it --
// "", not a hash of zero siblings. This is exactly the shape
// TestSubFieldStableWhenUnrelatedFieldChanges and
// TestCheckSymbolScopesChangedReferenceToItsOwnSubField already
// guard, so this new mechanism must never engage there.
func TestSiblingOverridesOutsideFieldEmptyForAPureLiteralKey(t *testing.T) {
	ix, _ := buildOne(t, engineDefaultsFunc, "x.New")
	got, err := ix.SiblingOverridesOutsideField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("want \"\" (not trackable for a pure literal key), got %q", got)
	}
}

// TestSiblingOverridesOutsideFieldIgnoresOverrideOnADifferentReceiver
// confirms the correlation is scoped to the SAME receiver variable --
// an override on a DIFFERENT local variable, even to a same-named
// field, must not count as a sibling.
func TestSiblingOverridesOutsideFieldIgnoresOverrideOnADifferentReceiver(t *testing.T) {
	src := "package x\n\n" +
		"type Param struct{ Path string }\n\n" +
		"func Build(path, other string) Param {\n" +
		"\tparam := Param{}\n" +
		"\tparam.Path = path\n" +
		"\tunrelated := Param{}\n" +
		"\tunrelated.Path = other\n" +
		"\t_ = unrelated\n" +
		"\treturn param\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.Build")
	// "unrelated.Path = other" shares the field name "Path" but a
	// DIFFERENT receiver -- siblingOverrideAssigns also excludes any
	// assignment to the SAME field name, so the only candidate here
	// is correctly excluded for two independent reasons at once.
	got, err := ix.SiblingOverridesOutsideField("x.Build", "Path")
	if err != nil {
		t.Fatal(err)
	}

	// Compare against a fixture with no "unrelated" statement at all
	// -- if the different-receiver override truly contributed
	// nothing, both must hash to the exact same zero-sibling value.
	srcNoSibling := "package x\n\n" +
		"type Param struct{ Path string }\n\n" +
		"func Build(path, other string) Param {\n" +
		"\tparam := Param{}\n" +
		"\tparam.Path = path\n" +
		"\treturn param\n" +
		"}\n"
	ix2, _ := buildOne(t, srcNoSibling, "x.Build")
	want, err := ix2.SiblingOverridesOutsideField("x.Build", "Path")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("want the different-receiver override to contribute nothing, got %q, want %q", got, want)
	}
}
