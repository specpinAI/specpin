package codeindex

import (
	"strings"
	"testing"
)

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

// TestInitOverrideSourceAndLinesFindTheAssignment is explain's own
// gap closed: FingerprintInitOverrides already folds the init()
// assignment into the var's own fingerprint, but nothing showed its
// actual text or location -- the var's own declaration line never
// moves, and the assignment can be in an entirely different file, so
// a presentation layer had no way to show or attribute what had
// actually drifted.
func TestInitOverrideSourceAndLinesFindTheAssignment(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"body.go":  "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
		"extra.go": "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := ix.InitOverrideSource("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `NotFoundBody = []byte("rewritten")`) {
		t.Fatalf("want the override statement's own text, got %q", got)
	}

	lines, err := ix.InitOverrideLines("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].File != "extra.go" || lines[0].Lines[0] != 4 {
		t.Fatalf("want one override on line 4 of extra.go, got %+v", lines)
	}

	// No init() at all: both return cleanly empty, not an error.
	root2 := writeModule(t, map[string]string{
		"go.mod":  "module x\n\ngo 1.22\n",
		"body.go": "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
	})
	ix2, err := Build(root2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got2, err := ix2.InitOverrideSource("x.NotFoundBody"); err != nil || got2 != "" {
		t.Fatalf("want empty, no error when there is no init() override, got %q, %v", got2, err)
	}
	if lines2, err := ix2.InitOverrideLines("x.NotFoundBody"); err != nil || len(lines2) != 0 {
		t.Fatalf("want no lines, no error when there is no init() override, got %+v, %v", lines2, err)
	}
}

// TestFingerprintInitOverridesFindsAssignmentInFileWithOnlyInit is a
// real regression a field-testing round found in G26/G27's own
// duplicate-ID dedup: every init() in a package shares the identical
// generated ID "pkg.init", so finalize's dedup collapses them all down
// to one surviving Symbol -- the one in whichever file sorts first by
// path. A file holding nothing BUT an init() (no other declaration)
// then has no symbol of its own left in ix.Symbols at all, and the
// old file list (derived from ix.Symbols) silently dropped it,
// missing its own assignment entirely. "aaa_mode.go" sorts before
// "zz_defaults.go", so aaa_mode.go's own (empty) init() is the one
// kept in ix.Symbols; zz_defaults.go's init(), the one that actually
// writes NotFoundBody, must still be found.
func TestFingerprintInitOverridesFindsAssignmentInFileWithOnlyInit(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":         "module x\n\ngo 1.22\n",
		"body.go":        "package x\n\nvar NotFoundBody = []byte(\"404 not found\")\n",
		"aaa_mode.go":    "package x\n\nfunc init() {}\n",
		"zz_defaults.go": "package x\n\nfunc init() {\n\tNotFoundBody = []byte(\"rewritten\")\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Confirm the premise: only one x.init symbol survives, and it is
	// the one in aaa_mode.go, exactly the colliding setup that caused
	// the regression.
	count := 0
	for _, s := range ix.Symbols {
		if s.ID == "x.init" {
			count++
			if s.File != "aaa_mode.go" {
				t.Fatalf("want aaa_mode.go to win the dedup tiebreak, got %q", s.File)
			}
		}
	}
	if count != 1 {
		t.Fatalf("want exactly one x.init symbol (deduplicated), got %d", count)
	}

	fp, err := ix.FingerprintInitOverrides("x.NotFoundBody")
	if err != nil {
		t.Fatal(err)
	}
	if fp == "" {
		t.Fatal("want zz_defaults.go's own init() override to be found even though its init() symbol lost the dedup tiebreak")
	}
}

// TestFingerprintInitOverridesPrecomputedAtBuildTime is G61's own
// fix: initOverrideAssigns re-scans and re-parses every file in a
// var's own package from scratch on EVERY call, which cost roughly
// 40% of a real repo's own `specpin verify` time once
// ReferenceFingerprint (G59) started calling it for every referenced
// var on every check. finalize now precomputes it once, for every
// var, up front -- confirmed here directly (white-box, same package)
// rather than only through FingerprintInitOverrides' own correctness,
// which would pass identically whether or not the cache exists.
func TestFingerprintInitOverridesPrecomputedAtBuildTime(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"body.go": "package x\n\n" +
			"var V = 1\n\n" +
			"func init() { V = 2 }\n\n" +
			"var W = 3\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fp, ok := ix.initOverrideFP["x.V"]
	if !ok || fp == "" {
		t.Fatalf("want x.V's override fingerprint precomputed by finalize, got ok=%v fp=%q", ok, fp)
	}
	wfp, ok := ix.initOverrideFP["x.W"]
	if !ok || wfp != "" {
		t.Fatalf("want x.W cached as no-override (present, empty), got ok=%v fp=%q", ok, wfp)
	}
}
