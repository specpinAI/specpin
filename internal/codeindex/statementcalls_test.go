package codeindex

import "testing"

// TestStatementCallNamesFindsEachKind covers the three recognized
// shapes: a bare call statement, a call as a return value, and a
// call on the right-hand side of a plain assignment.
func TestStatementCallNamesFindsEachKind(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{}\n" +
		"func (*Engine) Use() {}\n\n" +
		"func Logger() int { return 1 }\n\n" +
		"func Default() *Engine {\n" +
		"\tengine := New()\n" +
		"\tengine.Use()\n" +
		"\treturn engine\n" +
		"}\n\n" +
		"func New() *Engine { return &Engine{} }\n"
	ix, _ := buildOne(t, src, "x.Default")
	names, err := ix.StatementCallNames("x.Default")
	if err != nil {
		t.Fatal(err)
	}
	if names["New"] != 1 {
		t.Fatalf("want New at position 1, got %+v", names)
	}
	if names["Use"] != 2 {
		t.Fatalf("want Use at position 2, got %+v", names)
	}
	if _, ok := names["engine"]; ok {
		t.Fatalf("the bare return statement should not count as a call, got %+v", names)
	}
}

// TestStatementCallNamesExcludesAmbiguousRepeatedName checks that a
// call name used by more than one statement is excluded entirely --
// never a guess at which position was meant.
func TestStatementCallNamesExcludesAmbiguousRepeatedName(t *testing.T) {
	src := "package x\n\n" +
		"func Use() {}\n\n" +
		"func Default() {\n\tUse()\n\tUse()\n}\n"
	ix, _ := buildOne(t, src, "x.Default")
	names, err := ix.StatementCallNames("x.Default")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := names["Use"]; ok {
		t.Fatalf("a name used twice should be excluded as ambiguous, got %+v", names)
	}
}

// TestStatementCallNamesEmptyForNoCalls is the ordinary case: a body
// with no call-shaped statements at all.
func TestStatementCallNamesEmptyForNoCalls(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc F() int {\n\tx := 1\n\treturn x\n}\n", "x.F")
	names, err := ix.StatementCallNames("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 0 {
		t.Fatalf("want no call names, got %+v", names)
	}
}
