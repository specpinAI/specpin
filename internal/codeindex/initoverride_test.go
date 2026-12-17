package codeindex

import "testing"

// TestFingerprintInitOverridesFindsAssignmentInDifferentFile is the
// real gin case a fourth field-test round found: a var declared in
// one file, overwritten by an init() in a *different* file added
// later -- the var's own declared initializer never changes, so
// nothing comparing only that would ever notice.
func TestFingerprintInitOverridesFindsAssignmentInDifferentFile(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":  "module x\n\ngo 1.22\n",
		"body.go": "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	base, err := ix.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if base != "" {
		t.Fatalf("want no override yet, got %q", base)
	}

	root2 := writeModule(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"body.go":  "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
		"extra.go": "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n",
	})
	ix2, err := Build(root2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fp2, err := ix2.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if fp2 == "" {
		t.Fatal("want the init() override to be found")
	}
}

// TestFingerprintInitOverridesChangesWithOverrideValue checks that
// editing the override's own value changes the fingerprint.
func TestFingerprintInitOverridesChangesWithOverrideValue(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"body.go":  "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
		"extra.go": "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	base, err := ix.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}

	root2 := writeModule(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"body.go":  "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
		"extra.go": "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"something else\")\n}\n",
	})
	ix2, err := Build(root2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fp2, err := ix2.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if base == fp2 {
		t.Fatal("changing the override's own value should change the fingerprint")
	}
}

// TestFingerprintInitOverridesIgnoresUnrelatedInitAssignment checks
// that an init() assigning a *different* var does not affect this
// one's fingerprint.
func TestFingerprintInitOverridesIgnoresUnrelatedInitAssignment(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"body.go": "package x\n\n" +
			"var NotFoundBody = []byte(\"404 not found\")\n" +
			"var Other = 1\n\n" +
			"func init() {\n\tOther = 2\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fp, err := ix.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if fp != "" {
		t.Fatalf("want no override (init only writes to Other), got %q", fp)
	}
}

func TestFingerprintInitOverridesRejectsNonVar(t *testing.T) {
	ix, _ := buildOne(t, "package x\n\nfunc F() {}\n", "x.F")
	if _, err := ix.FingerprintInitOverrides("x.F"); err == nil {
		t.Fatal("want an error for a non-var symbol")
	}
}
