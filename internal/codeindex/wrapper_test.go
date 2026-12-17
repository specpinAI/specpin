package codeindex

import "testing"

// TestWrapperTargetFindsReturnedCall is the common shape: a function
// whose entire body is "return NewName(...)".
func TestWrapperTargetFindsReturnedCall(t *testing.T) {
	src := "package x\n\n" +
		"func NewName() bool { return true }\n\n" +
		"func OldName() bool { return NewName() }\n"
	ix, _ := buildOne(t, src, "x.OldName")
	id, ok := ix.WrapperTarget("x.OldName")
	if !ok || id != "x.NewName" {
		t.Fatalf("want (x.NewName, true), got (%q, %v)", id, ok)
	}
}

// TestWrapperTargetFindsBareCall checks the other shape: a body that
// is just "NewName()" (no return value), for a func with no result.
func TestWrapperTargetFindsBareCall(t *testing.T) {
	src := "package x\n\n" +
		"func NewName() { }\n\n" +
		"func OldName() { NewName() }\n"
	ix, _ := buildOne(t, src, "x.OldName")
	id, ok := ix.WrapperTarget("x.OldName")
	if !ok || id != "x.NewName" {
		t.Fatalf("want (x.NewName, true), got (%q, %v)", id, ok)
	}
}

// TestWrapperTargetFindsMethodCall checks a method-call wrapper,
// matched by bare method name the same way ReferencedSymbols' own
// method resolution works.
func TestWrapperTargetFindsMethodCall(t *testing.T) {
	src := "package x\n\n" +
		"type T struct{}\n" +
		"func (T) NewMethod() bool { return true }\n\n" +
		"func OldName(t T) bool { return t.NewMethod() }\n"
	ix, _ := buildOne(t, src, "x.OldName")
	id, ok := ix.WrapperTarget("x.OldName")
	if !ok || id != "x.T.NewMethod" {
		t.Fatalf("want (x.T.NewMethod, true), got (%q, %v)", id, ok)
	}
}

// TestWrapperTargetRejectsMoreThanOneStatement checks that a body
// with any statement beyond the delegating call does not count as a
// pure wrapper -- its own text carries more than just delegation.
func TestWrapperTargetRejectsMoreThanOneStatement(t *testing.T) {
	src := "package x\n\n" +
		"func NewName() bool { return true }\n\n" +
		"func OldName() bool {\n\tlog := 1\n\t_ = log\n\treturn NewName()\n}\n"
	ix, _ := buildOne(t, src, "x.OldName")
	if _, ok := ix.WrapperTarget("x.OldName"); ok {
		t.Fatal("want no wrapper target: more than one statement")
	}
}

// TestWrapperTargetRejectsNonCallBody checks the ordinary case: a
// body that is not a call at all.
func TestWrapperTargetRejectsNonCallBody(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc F() bool { return true }\n", "x.F")
	if _, ok := ix.WrapperTarget("x.F"); ok {
		t.Fatal("want no wrapper target: the body is not a call")
	}
}

// TestWrapperTargetRejectsAmbiguousMethodName checks that two
// same-package types sharing a method name never guesses which one
// is meant.
func TestWrapperTargetRejectsAmbiguousMethodName(t *testing.T) {
	src := "package x\n\n" +
		"type A struct{}\nfunc (A) M() bool { return true }\n\n" +
		"type B struct{}\nfunc (B) M() bool { return false }\n\n" +
		"func OldName(a A) bool { return a.M() }\n"
	ix, _ := buildOne(t, src, "x.OldName")
	if _, ok := ix.WrapperTarget("x.OldName"); ok {
		t.Fatal("want no wrapper target: ambiguous method name")
	}
}
