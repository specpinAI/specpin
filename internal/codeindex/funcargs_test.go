package codeindex

import "testing"

// TestFuncArgReferencesFindsFunctionPassedAsValue is the real gin
// case a field-testing round found: CustomRecoveryWithWriter's own
// body never names defaultHandleRecovery at all -- it only calls its
// own parameter -- but RecoveryWithWriter, elsewhere in the package,
// passes defaultHandleRecovery into a call to CustomRecoveryWithWriter.
func TestFuncArgReferencesFindsFunctionPassedAsValue(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"func defaultHandleRecovery() {}\n\n" +
			"func CustomRecoveryWithWriter(handler func()) func() {\n" +
			"\treturn handler\n" +
			"}\n\n" +
			"func RecoveryWithWriter() func() {\n" +
			"\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n" +
			"}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := ix.FuncArgReferences("x.CustomRecoveryWithWriter")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "x.defaultHandleRecovery" {
		t.Fatalf("want [x.defaultHandleRecovery], got %+v", refs)
	}
}

// TestFuncArgReferencesIgnoresNonFuncArgs checks that an ordinary
// (non-func) argument, even one that happens to share a name with a
// package-level symbol of a different kind, is never matched.
func TestFuncArgReferencesIgnoresNonFuncArgs(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"const Limit = 5\n\n" +
			"func F(n int) int { return n }\n\n" +
			"func G() int { return F(Limit) }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := ix.FuncArgReferences("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("want no refs (Limit is a const, not a func), got %+v", refs)
	}
}

// TestFuncArgReferencesRejectsMethod checks the documented limit: a
// method call site is a selector, not a bare callee name, so this
// mechanism does not apply to methods at all.
func TestFuncArgReferencesRejectsMethod(t *testing.T) {
	src := "package x\n\ntype T struct{}\nfunc (T) M() {}\n"
	ix, _ := buildOne(t, src, "x.T.M")
	if _, err := ix.FuncArgReferences("x.T.M"); err == nil {
		t.Fatal("want an error for a method symbol")
	}
}

// TestReferencedSymbolsIncludesFuncArgReferences is the integration
// point: ReferencedSymbols (what link.Fill/drift.Ack actually use to
// populate RefFingerprints) includes a function passed as a value to
// the linked symbol, not just FuncArgReferences in isolation.
func TestReferencedSymbolsIncludesFuncArgReferences(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"func defaultHandleRecovery() {}\n\n" +
			"func CustomRecoveryWithWriter(handler func()) func() {\n" +
			"\treturn handler\n" +
			"}\n\n" +
			"func RecoveryWithWriter() func() {\n" +
			"\treturn CustomRecoveryWithWriter(defaultHandleRecovery)\n" +
			"}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := ix.ReferencedSymbols("x.CustomRecoveryWithWriter")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range refs {
		if r.ID == "x.defaultHandleRecovery" {
			found = true
		}
	}
	if !found {
		t.Fatalf("want x.defaultHandleRecovery among ReferencedSymbols' own result, got %+v", refs)
	}
}
