package codeindex

import "testing"

// TestValueTypeMethodsFindsMethodsOfComposteLitType is the real gin
// case a field-testing round found: an interface-typed var's value
// swapped from one implementation to another (gin's own
// JSON = laxJSONBinding{}) is detected as changed, but showing only
// the new value's own one-line construction names a type without
// showing any of its behavior.
func TestValueTypeMethodsFindsMethodsOfComposteLitType(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type laxJSONBinding struct{}\n\n" +
			"func (laxJSONBinding) Bind() error { return nil }\n\n" +
			"var JSON = laxJSONBinding{}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	methods, err := ix.ValueTypeMethods("x.JSON")
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 1 || methods[0].ID != "x.laxJSONBinding.Bind" {
		t.Fatalf("want laxJSONBinding's own Bind method, got %+v", methods)
	}
}

// TestValueTypeMethodsResolvesPointerLiteral checks the "&Type{}"
// case, the common one for an interface-typed var holding a pointer
// receiver's implementation.
func TestValueTypeMethodsResolvesPointerLiteral(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type impl struct{}\n\n" +
			"func (*impl) Bind() error { return nil }\n\n" +
			"var JSON = &impl{}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	methods, err := ix.ValueTypeMethods("x.JSON")
	if err != nil {
		t.Fatal(err)
	}
	if len(methods) != 1 || methods[0].ID != "x.impl.Bind" {
		t.Fatalf("want impl's own Bind method, got %+v", methods)
	}
}

// TestValueTypeMethodsEmptyForNonCompositeLiteral is the ordinary
// case: a bare identifier or a function call as a var's value has no
// type to resolve -- nil, not an error.
func TestValueTypeMethodsEmptyForNonCompositeLiteral(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc other() int { return 1 }\n\nvar X = other()\n", "x.X")
	methods, err := ix.ValueTypeMethods("x.X")
	if err != nil {
		t.Fatal(err)
	}
	if methods != nil {
		t.Fatalf("want nil, got %+v", methods)
	}
}

// TestValueTypeMethodsRejectsNonVar checks the Kind restriction, the
// same shape every other sub-mechanism in this package has.
func TestValueTypeMethodsRejectsNonVar(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc F() {}\n", "x.F")
	if _, err := ix.ValueTypeMethods("x.F"); err == nil {
		t.Fatal("want an error for a non-var symbol")
	}
}
