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

// TestStatementCallNamesIncludesCallArgumentNames is the real gin
// case a field-testing round found: a "default middleware"
// requirement names the middleware functions themselves (Logger,
// Recovery), not the Use call that installs them --
// `engine.Use(Logger(), Recovery())` must make Logger and Recovery
// available as candidate names for that same statement, not just
// Use.
func TestStatementCallNamesIncludesCallArgumentNames(t *testing.T) {
	src := "package x\n\n" +
		"type Engine struct{}\n" +
		"func (*Engine) Use(mw ...func()) {}\n\n" +
		"func Logger() func() { return func() {} }\n" +
		"func Recovery() func() { return func() {} }\n\n" +
		"func New() *Engine { return &Engine{} }\n\n" +
		"func Default() *Engine {\n" +
		"\tengine := New()\n" +
		"\tengine.Use(Logger(), Recovery())\n" +
		"\treturn engine\n" +
		"}\n"
	ix, _ := buildOne(t, src, "x.Default")
	names, err := ix.StatementCallNames("x.Default")
	if err != nil {
		t.Fatal(err)
	}
	if names["Use"] != 2 || names["Logger"] != 2 || names["Recovery"] != 2 {
		t.Fatalf("want Use, Logger and Recovery all at position 2, got %+v", names)
	}
}

// TestStatementCallNamesIncludesBareIdentifierArguments checks the
// other argument shape: a plain variable passed by name, not a
// nested call.
func TestStatementCallNamesIncludesBareIdentifierArguments(t *testing.T) {
	src := "package x\n\n" +
		"func Configure(limit int) {}\n\n" +
		"func Setup() {\n\tmaxRoutes := 10\n\tConfigure(maxRoutes)\n}\n"
	ix, _ := buildOne(t, src, "x.Setup")
	names, err := ix.StatementCallNames("x.Setup")
	if err != nil {
		t.Fatal(err)
	}
	if names["maxRoutes"] != 2 {
		t.Fatalf("want maxRoutes at position 2, got %+v", names)
	}
}
