package codeindex

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/testrepo"
)

const fixtureMod1 = "testdata/mod1"

// copyFixture copies a checked-in testdata directory into a fresh
// t.TempDir() and returns its root. Build now writes a cache under
// its root's .specpin/ dir, so any test that builds a committed
// fixture directly (instead of a throwaway writeModule tree) must
// build this copy instead -- never the tracked fixture itself.
func copyFixture(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// writeModule creates a temporary Go module with files, keyed by
// repo-relative path (forward slashes), and returns its root directory.
func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func symbolIDs(ix *Index) map[string]Symbol {
	m := map[string]Symbol{}
	for _, s := range ix.Symbols {
		m[s.ID] = s
	}
	return m
}

func TestSymbolIDs(t *testing.T) {
	ix, err := Build(copyFixture(t, fixtureMod1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %v", ix.Errors)
	}
	want := map[Kind]string{
		KindConst:  "example.com/app/otp.codeTTL",
		KindVar:    "example.com/app/otp.defaultRetries",
		KindType:   "example.com/app/otp.Service",
		KindMethod: "example.com/app/otp.Service.Verify",
		KindFunc:   "example.com/app/otp.NewService",
	}
	byID := symbolIDs(ix)
	for kind, id := range want {
		s, ok := byID[id]
		if !ok {
			t.Errorf("missing symbol %q", id)
			continue
		}
		if s.Kind != kind {
			t.Errorf("%s: got kind %s, want %s", id, s.Kind, kind)
		}
	}
	for _, id := range []string{
		"example.com/app/otp.maxAttempts",     // second const in the same group
		"example.com/app/otp.Service.Len",     // value-receiver method
		"example.com/app/otp.First",           // generic func
		"example.com/app/otp_test.TestExpiry", // test func in an external test package
	} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing symbol %q", id)
		}
	}
	if s, ok := byID["example.com/app/otp.Service.Verify"]; ok && !s.IsTest {
		// fine; Verify itself is not a test. Sanity on the flag instead:
		_ = s
	}
	if s, ok := byID["example.com/app/otp_test.TestExpiry"]; !ok || !s.IsTest {
		t.Errorf("TestExpiry should be marked IsTest: %+v", s)
	}
}

func TestFingerprintIgnoresComments(t *testing.T) {
	a := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\n// Original doc.\nfunc F() int { return 1 } // trailing\n",
	})
	b := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\n// Totally different doc comment, much longer.\nfunc F() int { return 1 } // a different trailing comment\n",
	})
	ixA, err := Build(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ixB, err := Build(b, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fa, _ := ixA.Lookup("x.F")
	fb, _ := ixB.Lookup("x.F")
	if fa.Fingerprint == "" || fa.Fingerprint != fb.Fingerprint {
		t.Fatalf("got %q and %q, want equal", fa.Fingerprint, fb.Fingerprint)
	}
}

func TestFingerprintIgnoresFormatting(t *testing.T) {
	a := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nfunc F(a, b int) int {\n\treturn a + b\n}\n",
	})
	b := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\n\nfunc F(a, b int) int {\n\n\treturn a + b\n\n}\n\n",
	})
	ixA, _ := Build(a, Options{})
	ixB, _ := Build(b, Options{})
	fa, _ := ixA.Lookup("x.F")
	fb, _ := ixB.Lookup("x.F")
	if fa.Fingerprint == "" || fa.Fingerprint != fb.Fingerprint {
		t.Fatalf("got %q and %q, want equal", fa.Fingerprint, fb.Fingerprint)
	}
}

func TestFingerprintChangesWithCode(t *testing.T) {
	a := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nimport \"time\"\n\nconst TTL = 5 * time.Minute\n",
	})
	b := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nimport \"time\"\n\nconst TTL = 10 * time.Minute\n",
	})
	ixA, _ := Build(a, Options{})
	ixB, _ := Build(b, Options{})
	fa, _ := ixA.Lookup("x.TTL")
	fb, _ := ixB.Lookup("x.TTL")
	if fa.Fingerprint == "" || fa.Fingerprint == fb.Fingerprint {
		t.Fatalf("got equal fingerprints %q, want different", fa.Fingerprint)
	}
}

func TestFingerprintStableAcrossFiles(t *testing.T) {
	a := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"a.go":   "package x\n\nfunc F() int { return 1 }\n",
	})
	b := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"b.go":   "package x\n\nfunc F() int { return 1 }\n",
	})
	ixA, _ := Build(a, Options{})
	ixB, _ := Build(b, Options{})
	fa, _ := ixA.Lookup("x.F")
	fb, _ := ixB.Lookup("x.F")
	if fa.Fingerprint != fb.Fingerprint {
		t.Fatalf("fingerprint changed when moved to another file: %q vs %q", fa.Fingerprint, fb.Fingerprint)
	}
	if fb.File != "b.go" {
		t.Fatalf("got file %q, want b.go", fb.File)
	}
}

func TestConstGroupFingerprintsPerName(t *testing.T) {
	a := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nconst (\n\tA = 1\n\tB = 2\n)\n",
	})
	b := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nconst (\n\tA = 1\n\tB = 20\n)\n",
	})
	ixA, _ := Build(a, Options{})
	ixB, _ := Build(b, Options{})
	aA, _ := ixA.Lookup("x.A")
	aB, _ := ixA.Lookup("x.B")
	bA, _ := ixB.Lookup("x.A")
	bB, _ := ixB.Lookup("x.B")
	if aA.Fingerprint != bA.Fingerprint {
		t.Errorf("A's fingerprint changed even though A did not: %q vs %q", aA.Fingerprint, bA.Fingerprint)
	}
	if aB.Fingerprint == bB.Fingerprint {
		t.Errorf("B's fingerprint did not change even though B did")
	}
}

func TestSkipsVendorTestdataGenerated(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":                  "module x\n\ngo 1.22\n",
		"real.go":                 "package x\n\nfunc Real() {}\n",
		"vendor/dep/dep.go":       "package dep\n\nfunc Vendored() {}\n",
		"testdata/fixture.go":     "package testdata\n\nfunc Fixture() {}\n",
		"node_modules/pkg/pkg.go": "package pkg\n\nfunc NodeModule() {}\n",
		".hidden/h.go":            "package hidden\n\nfunc Hidden() {}\n",
		"_underscore/u.go":        "package underscore\n\nfunc Underscored() {}\n",
		"gen.go":                  "// Code generated by some tool. DO NOT EDIT.\npackage x\n\nfunc Generated() {}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	byID := symbolIDs(ix)
	if _, ok := byID["x.Real"]; !ok {
		t.Error("Real should be indexed")
	}
	for _, id := range []string{"x.Vendored", "x.Fixture", "x.NodeModule", "x.Hidden", "x.Underscored", "x.Generated"} {
		if _, ok := byID[id]; ok {
			t.Errorf("%s should have been skipped", id)
		}
	}
}

func TestNestedModules(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":       "module root.example\n\ngo 1.22\n",
		"pkg/a.go":     "package pkg\n\nfunc A() {}\n",
		"sub/go.mod":   "module sub.example\n\ngo 1.22\n",
		"sub/pkg/b.go": "package pkg\n\nfunc B() {}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	byID := symbolIDs(ix)
	if _, ok := byID["root.example/pkg.A"]; !ok {
		t.Error("missing root.example/pkg.A")
	}
	if _, ok := byID["sub.example/pkg.B"]; !ok {
		t.Error("missing sub.example/pkg.B")
	}
	if _, ok := byID["root.example/sub/pkg.B"]; ok {
		t.Error("B should belong to the nested module, not the root module")
	}
}

func TestParseErrorsDoNotStopIndexing(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"ok.go":  "package x\n\nfunc OK() {}\n",
		"bad.go": "package x\n\nfunc broken( {\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Errors) != 1 {
		t.Fatalf("want exactly 1 parse error, got %v", ix.Errors)
	}
	if _, ok := symbolIDs(ix)["x.OK"]; !ok {
		t.Error("OK should still be indexed despite bad.go failing to parse")
	}
}

func TestDeterministicOrder(t *testing.T) {
	root := copyFixture(t, fixtureMod1)
	ixA, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ixB, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ja, err := json.Marshal(ixA.Symbols)
	if err != nil {
		t.Fatal(err)
	}
	jb, err := json.Marshal(ixB.Symbols)
	if err != nil {
		t.Fatal(err)
	}
	if string(ja) != string(jb) {
		t.Fatal("two builds of the same fixture produced different JSON")
	}
}

func TestPackageField(t *testing.T) {
	ix, err := Build(copyFixture(t, fixtureMod1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := ix.Lookup("example.com/app/otp.Service.Verify")
	if !ok || s.Package != "example.com/app/otp" {
		t.Fatalf("got %+v", s)
	}
	s, ok = ix.Lookup("example.com/app/otp_test.TestExpiry")
	if !ok || s.Package != "example.com/app/otp_test" {
		t.Fatalf("got %+v", s)
	}
}

func TestByFingerprintAndSource(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nfunc F() int {\n\treturn 42\n}\n\nfunc G() int {\n\treturn 42\n}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := ix.Lookup("x.F")
	g, _ := ix.Lookup("x.G")
	if f.Fingerprint != g.Fingerprint {
		t.Fatalf("F and G should fingerprint identically (same code, different name): %q vs %q", f.Fingerprint, g.Fingerprint)
	}
	matches := ix.ByFingerprint(f.Fingerprint)
	if len(matches) != 2 {
		t.Fatalf("got %d matches, want 2 (F and G)", len(matches))
	}

	src, err := ix.Source("x.F")
	if err != nil {
		t.Fatal(err)
	}
	if src != "func F() int {\n\treturn 42\n}" {
		t.Fatalf("got %q", src)
	}

	if _, err := ix.Source("x.NoSuchSymbol"); err == nil {
		t.Fatal("want an error for an unknown symbol")
	}
}

// TestFingerprintIgnoresOwnNameForTypesAndConsts extends
// TestByFingerprintAndSource's func coverage to type and const: M3's
// drift detection finds a pure rename by matching an old fingerprint
// against a new ID, which only works if a symbol's own declared name
// never participates in its own fingerprint.
func TestFingerprintIgnoresOwnNameForTypesAndConsts(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Old struct {\n\tN int\n}\n\n" +
			"type New struct {\n\tN int\n}\n\n" +
			"const OldC = 5\nconst NewC = 5\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	oldT, _ := ix.Lookup("x.Old")
	newT, _ := ix.Lookup("x.New")
	if oldT.Fingerprint != newT.Fingerprint {
		t.Errorf("a renamed type's fingerprint changed: %q vs %q", oldT.Fingerprint, newT.Fingerprint)
	}
	oldC, _ := ix.Lookup("x.OldC")
	newC, _ := ix.Lookup("x.NewC")
	if oldC.Fingerprint != newC.Fingerprint {
		t.Errorf("a renamed const's fingerprint changed: %q vs %q", oldC.Fingerprint, newC.Fingerprint)
	}
}

func TestOptionsPathsFiltersIndexing(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":   "module x\n\ngo 1.22\n",
		"a/a.go":   "package a\n\nfunc A() {}\n",
		"b/b.go":   "package b\n\nfunc B() {}\n",
		"b/c/c.go": "package c\n\nfunc C() {}\n",
	})
	ix, err := Build(root, Options{Paths: []string{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	byID := symbolIDs(ix)
	if _, ok := byID["x/a.A"]; ok {
		t.Error("x/a.A should have been excluded by Options.Paths")
	}
	if _, ok := byID["x/b.B"]; !ok {
		t.Error("x/b.B should have been included")
	}
	if _, ok := byID["x/b/c.C"]; !ok {
		t.Error("x/b/c.C (a subdirectory of an allowed path) should have been included")
	}
}

func TestOutlineRespectsBudget(t *testing.T) {
	ix, err := Build(copyFixture(t, fixtureMod1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int{50, 500, 5000} {
		out := Outline(ix, OutlineOptions{Budget: budget})
		if n := len([]rune(out)); n > budget {
			t.Errorf("budget %d: got %d runes", budget, n)
		}
	}
}

func TestOutlineRanksRelevantSymbolsFirst(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"// codeTTL sets how long a code stays valid before it must expire.\n" +
			"const codeTTL = 5\n\n" +
			"// Verify checks whether a code is about to expire.\n" +
			"func Verify() bool { return true }\n\n" +
			"// Unrelated does something else entirely.\n" +
			"func Unrelated() bool { return false }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := Outline(ix, OutlineOptions{Requirements: []string{"codes expire after 5 minutes"}})

	idx := func(id string) int {
		i := strings.Index(out, "\n"+id+":\n")
		if i < 0 {
			t.Fatalf("body for %s not found in outline:\n%s", id, out)
		}
		return i
	}
	unrelated := idx("x.Unrelated")
	if got := idx("x.codeTTL"); got >= unrelated {
		t.Errorf("codeTTL's body should rank before Unrelated's")
	}
	if got := idx("x.Verify"); got >= unrelated {
		t.Errorf("Verify's body should rank before Unrelated's")
	}
}

func TestOutlineDeterministic(t *testing.T) {
	ix, err := Build(copyFixture(t, fixtureMod1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	opts := OutlineOptions{Requirements: []string{"code expires after 5 minutes"}}
	a := Outline(ix, opts)
	b := Outline(ix, opts)
	if a != b {
		t.Fatal("two calls with the same input produced different output")
	}
}

// multiPkgOutlineFixture builds a two-package module: x/aaa (sorts
// first alphabetically, but irrelevant to the requirement) and
// x/zzz (sorts last, but relevant) -- so any test using it can tell
// relevance-ordering apart from alphabetical ordering.
func multiPkgOutlineFixture(t *testing.T) *Index {
	t.Helper()
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"aaa/aaa.go": "package aaa\n\n" +
			"// Unrelated does something else entirely.\n" +
			"func Unrelated() bool { return false }\n\n" +
			"// AlsoUnrelated does yet another unrelated thing.\n" +
			"func AlsoUnrelated() bool { return false }\n",
		"zzz/zzz.go": "package zzz\n\n" +
			"// codeTTL sets how long a code stays valid before it must expire.\n" +
			"const codeTTL = 5\n\n" +
			"// Verify checks whether a code is about to expire.\n" +
			"func Verify() bool { return true }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

var outlineReqWords = []string{"codes expire after 5 minutes and can be verified"}

func TestOutlineRanksPackagesByRelevanceInSummary(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	// A budget whose summary half is big enough for exactly one
	// package's block, not both.
	out := Outline(ix, OutlineOptions{Budget: 450, Requirements: outlineReqWords})
	if !strings.Contains(out, "## package x/zzz") {
		t.Fatalf("the relevant package (x/zzz) should survive the cut:\n%s", out)
	}
	if strings.Contains(out, "## package x/aaa") {
		t.Fatalf("the irrelevant package (x/aaa) sorts first alphabetically but should be the one cut:\n%s", out)
	}
}

func TestOutlineSummaryTruncatesAtLineBoundary(t *testing.T) {
	s := "x.A | func | func A() | \nx.B | func | func B() | \n"
	firstLineLen := strings.Index(s, "\n") + 1

	if got := truncateAtLine(s, firstLineLen-1); got != "" {
		t.Fatalf("a budget shorter than the first line should yield nothing, not a partial line: got %q", got)
	}
	if got := truncateAtLine(s, firstLineLen+5); got != s[:firstLineLen] {
		t.Fatalf("got %q, want exactly the first whole line %q", got, s[:firstLineLen])
	}
	if got := truncateAtLine(s, 1000); got != s {
		t.Fatalf("a budget bigger than s should return s unchanged, got %q", got)
	}
}

func TestOutlineReservesBodyBudgetWhenSummaryIsLarge(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	// A budget just big enough for one package's summary block to
	// consume nearly all of it under the old (uncapped) design --
	// codeTTL's own body must still appear.
	out := Outline(ix, OutlineOptions{Budget: 400, Requirements: outlineReqWords})
	if !strings.Contains(out, "\nx/zzz.codeTTL:\n") {
		t.Fatalf("the body must still get space even with a relatively large summary:\n%s", out)
	}
}

// bigPkgFixture builds one package with three symbols: two unrelated
// to oversizedPkgReqWords, named so they sort *before* the relevant
// one alphabetically (AVeryUnrelated, BAlsoUnrelated), and ZRelevant,
// which sorts last but is the one that actually matters -- so a test
// proving relevance-ranked survival can't pass by accident of natural
// ID order.
func bigPkgFixture(t *testing.T) *Index {
	t.Helper()
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"big/big.go": "package big\n\n" +
			"// AVeryUnrelated does something else entirely.\n" +
			"func AVeryUnrelated() bool { return false }\n\n" +
			"// BAlsoUnrelated does yet another unrelated thing.\n" +
			"func BAlsoUnrelated() bool { return false }\n\n" +
			"// ZRelevant checks whether a code is about to expire.\n" +
			"func ZRelevant() bool { return true }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

var oversizedPkgReqWords = map[string]bool{"code": true, "expire": true}

// TestWriteSummaryFallsBackToPartialLinesForOversizedPackage is the
// real fix for the "gin's main package vanishes entirely" bug: a
// package whose whole block doesn't fit still shows as many of its
// own symbol lines as do, rather than nothing at all.
func TestWriteSummaryFallsBackToPartialLinesForOversizedPackage(t *testing.T) {
	ix := bigPkgFixture(t)
	out, omittedPkgs, omittedLines := writeSummary(ix.Symbols, []string{"x/big"}, oversizedPkgReqWords, ix.idf, 120)
	if omittedPkgs != 0 {
		t.Fatalf("the package itself should not be omitted (it's partially shown), got omittedPkgs=%d:\n%q", omittedPkgs, out)
	}
	if !strings.Contains(out, "## package x/big") {
		t.Fatalf("want the package header present, got %q", out)
	}
	if omittedLines != 2 {
		t.Fatalf("want 2 lines omitted (3 symbols, 1 kept), got %d", omittedLines)
	}
}

// TestWriteSummaryPartialLinesRankedByRelevance checks that when a
// package can't show all its symbols, the one that survives is the
// one actually relevant to the requirements -- not whichever sorts
// first naturally.
func TestWriteSummaryPartialLinesRankedByRelevance(t *testing.T) {
	ix := bigPkgFixture(t)
	out, _, _ := writeSummary(ix.Symbols, []string{"x/big"}, oversizedPkgReqWords, ix.idf, 120)
	if !strings.Contains(out, "x/big.ZRelevant") {
		t.Fatalf("the relevant symbol (sorts last alphabetically) should be the one kept, got %q", out)
	}
	if strings.Contains(out, "x/big.AVeryUnrelated") || strings.Contains(out, "x/big.BAlsoUnrelated") {
		t.Fatalf("the unrelated symbols (sort first alphabetically) should have been cut instead, got %q", out)
	}
}

func TestWriteSummaryOmitsPackageWhenHeaderAloneDoesNotFit(t *testing.T) {
	ix := bigPkgFixture(t)
	out, omittedPkgs, omittedLines := writeSummary(ix.Symbols, []string{"x/big"}, oversizedPkgReqWords, ix.idf, 18)
	if out != "" || omittedPkgs != 1 || omittedLines != 0 {
		t.Fatalf("want nothing shown and the whole package counted as omitted, got out=%q omittedPkgs=%d omittedLines=%d", out, omittedPkgs, omittedLines)
	}
}

func TestWriteSummaryOmitsPackageWhenNoLinesFitAfterHeader(t *testing.T) {
	ix := bigPkgFixture(t)
	// The header alone fits in 50 runes, but not even the shortest
	// symbol line does -- an empty-looking header helps no one, so
	// the whole package is omitted instead of showing just a header.
	out, omittedPkgs, omittedLines := writeSummary(ix.Symbols, []string{"x/big"}, oversizedPkgReqWords, ix.idf, 50)
	if out != "" || omittedPkgs != 1 || omittedLines != 0 {
		t.Fatalf("want nothing shown and the whole package counted as omitted, got out=%q omittedPkgs=%d omittedLines=%d", out, omittedPkgs, omittedLines)
	}
}

// TestOutlineNotesOmittedSummaryLinesSeparatelyFromOmittedPackages
// checks that Outline's two omission notes are independent: a doc can
// have both a package omitted entirely and, separately, lines omitted
// from a package that was only partially shown.
func TestOutlineNotesOmittedSummaryLinesSeparatelyFromOmittedPackages(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	out := Outline(ix, OutlineOptions{Budget: 350, Requirements: outlineReqWords})
	if !strings.Contains(out, "package(s) omitted from the summary above") {
		t.Fatalf("want a whole-package omission note, got:\n%s", out)
	}
	if !strings.Contains(out, "symbol summary line(s) omitted from large packages above") {
		t.Fatalf("want a separate omitted-lines note, got:\n%s", out)
	}
}

// relevancePkgFixture builds three packages with controlled, distinct
// relevance to "a code is about to expire soon": alpha overlaps the
// most, beta overlaps a little, gamma not at all.
func relevancePkgFixture(t *testing.T) *Index {
	t.Helper()
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"alpha/alpha.go": "package alpha\n\n" +
			"// Expire checks whether a code is about to expire soon.\n" +
			"func Expire() bool { return true }\n",
		"beta/beta.go": "package beta\n\n" +
			"// Check checks whether a code is valid.\n" +
			"func Check() bool { return true }\n",
		"gamma/gamma.go": "package gamma\n\n" +
			"// Unrelated does something else entirely.\n" +
			"func Unrelated() bool { return false }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestRelevantPackagesOrdersByScoreDescending(t *testing.T) {
	ix := relevancePkgFixture(t)
	got := RelevantPackages(ix, "a code is about to expire soon")
	if len(got) != 2 || got[0] != "x/alpha" || got[1] != "x/beta" {
		t.Fatalf("got %v, want [x/alpha x/beta] in that order (alpha overlaps more)", got)
	}
}

func TestRelevantPackagesEmptyWhenNoOverlap(t *testing.T) {
	ix := relevancePkgFixture(t)
	got := RelevantPackages(ix, "zebra quantum hologram flux capacitor")
	if len(got) != 0 {
		t.Fatalf("want no packages (no real lexical overlap at all), got %v", got)
	}
}

func TestRelevantPackagesIgnoresZeroScoringPackages(t *testing.T) {
	ix := relevancePkgFixture(t)
	got := RelevantPackages(ix, "a code is about to expire soon")
	for _, p := range got {
		if p == "x/gamma" {
			t.Fatalf("x/gamma has zero overlap and should never appear, got %v", got)
		}
	}
}

// TestSymbolRelevanceScoresOverlapWithFreeText is G44's own
// motivating case: a single symbol scored against one piece of free
// text (a non-goal's own text, not a requirement set), the same
// idf-weighted overlap RelevantPackages already uses per-package.
func TestSymbolRelevanceScoresOverlapWithFreeText(t *testing.T) {
	ix := relevancePkgFixture(t)
	var expire Symbol
	for _, s := range ix.Symbols {
		if s.ID == "x/alpha.Expire" {
			expire = s
		}
	}
	if expire.ID == "" {
		t.Fatal("x/alpha.Expire not found in fixture")
	}
	if got := SymbolRelevance(ix, expire, "a code is about to expire soon"); got <= 0 {
		t.Fatalf("want a positive score (real word overlap), got %d", got)
	}
	if got := SymbolRelevance(ix, expire, "zebra quantum hologram flux capacitor"); got != 0 {
		t.Fatalf("want 0 (no overlap at all), got %d", got)
	}
}

// TestRelevantPackagesIgnoresStopwordOnlyOverlap is a real bug found
// against an actual 23-package repository (M7, K6): two packages
// sharing nothing but common English words like "a" scored as
// "relevant" to every requirement, since any overlap at all passed
// the > 0 cutoff -- 15 of 20 genuinely unrelated packages matched
// this way before stopwords were excluded from tokenize.
func TestRelevantPackagesIgnoresStopwordOnlyOverlap(t *testing.T) {
	ix := relevancePkgFixture(t)
	// Shares only "a", "is", "to" with alpha/beta/gamma's own doc
	// text -- no real content word in common with any of them.
	got := RelevantPackages(ix, "a cat is here to stay")
	if len(got) != 0 {
		t.Fatalf("stopword-only overlap should never count as relevant, got %v", got)
	}
}

// TestRelevantPackagesIgnoresContractionArtifacts is the second half
// of the same real bug: splitting a possessive ("user's") on its
// apostrophe leaves a bare "s" token, which then matched any other
// doc with a possessive or plural ending in "'s" in it, purely by
// tokenizer accident.
func TestRelevantPackagesIgnoresContractionArtifacts(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"audio/audio.go": "package audio\n\n" +
			"// Resample changes an audio stream's sample rate.\n" +
			"func Resample() bool { return true }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := RelevantPackages(ix, "a user's credentials are validated at login")
	if len(got) != 0 {
		t.Fatalf("want no overlap (the only shared token was the bare 's' from each side's own possessive), got %v", got)
	}
}

// TestRelevantPackagesWeighsRareWordsOverCommonOnes is the real fix
// behind K11: plain word-overlap counting gives a match on "resource"
// (shared by four packages' doc comments) the same score as a match
// on "zephyr" (found in only one), so a requirement using both words
// used to rank them as ties. idf weighting (K11) scores the rare word
// far higher, so the specific match wins -- exactly the failure a
// real Kubernetes-scale field test found, where hundreds of
// near-identical versioned API packages shared enough generic
// vocabulary to swamp any genuine match.
func TestRelevantPackagesWeighsRareWordsOverCommonOnes(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"common1/a.go": "package common1\n\n" +
			"// Uses a shared resource.\nfunc A() {}\n",
		"common2/a.go": "package common2\n\n" +
			"// Uses a shared resource.\nfunc A() {}\n",
		"common3/a.go": "package common3\n\n" +
			"// Uses a shared resource.\nfunc A() {}\n",
		"common4/a.go": "package common4\n\n" +
			"// Uses a shared resource.\nfunc A() {}\n",
		"rare/a.go": "package rare\n\n" +
			"// Handles the zephyr protocol.\nfunc A() {}\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := RelevantPackages(ix, "a shared resource and the zephyr protocol")
	if len(got) == 0 || got[0] != "x/rare" {
		t.Fatalf("want x/rare (the rare-word match) ranked first, got %v", got)
	}
}

// TestRelevantPackagesCapsAtMaxRelevantPackages is the real fix for
// the other half of K11: without a cap, every package sharing even
// one generic word scored as "relevant" -- up to 74% of a real
// Kubernetes repository's packages for a single requirement. Here, 40
// packages all share the same single word, so without a cap all 40
// would come back; the cap keeps the result at a bounded, meaningful
// size instead.
func TestRelevantPackagesCapsAtMaxRelevantPackages(t *testing.T) {
	files := map[string]string{"go.mod": "module x\n\ngo 1.22\n"}
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("pkg%02d", i)
		files[name+"/a.go"] = fmt.Sprintf("package %s\n\n// Uses a shared resource.\nfunc A() {}\n", name)
	}
	root := writeModule(t, files)
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := RelevantPackages(ix, "a shared resource")
	if len(got) != maxRelevantPackages {
		t.Fatalf("want exactly %d packages (capped), got %d: %v", maxRelevantPackages, len(got), got)
	}
	// Every package ties on score (the same single shared word), so
	// the cap must keep the first maxRelevantPackages in the existing
	// tie-break order (ascending package path), not an arbitrary
	// subset.
	if got[0] != "x/pkg00" || got[len(got)-1] != fmt.Sprintf("x/pkg%02d", maxRelevantPackages-1) {
		t.Fatalf("want the first %d packages by path, got %v", maxRelevantPackages, got)
	}
}

func TestOutlinePackagesFilterRestrictsSummaryAndBody(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	out := Outline(ix, OutlineOptions{Packages: []string{"x/zzz"}})
	if !strings.Contains(out, "x/zzz") {
		t.Fatalf("want x/zzz present, got:\n%s", out)
	}
	if strings.Contains(out, "x/aaa") {
		t.Fatalf("want x/aaa entirely excluded by the Packages filter, got:\n%s", out)
	}
}

func TestOutlinePackagesFilterEmptyMeansWholeRepo(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	withNilFilter := Outline(ix, OutlineOptions{Packages: nil})
	noFilterAtAll := Outline(ix, OutlineOptions{})
	if withNilFilter != noFilterAtAll {
		t.Fatalf("an empty Packages filter should behave identically to no filter at all:\n%q\nvs\n%q", withNilFilter, noFilterAtAll)
	}
}

func TestOutlineNoNotesWhenNothingOmitted(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	out := Outline(ix, OutlineOptions{Requirements: outlineReqWords}) // default budget, everything fits
	if strings.Contains(out, "omitted") {
		t.Fatalf("nothing should be reported omitted when everything fit:\n%s", out)
	}
}

func TestOutlineNotesOmittedPackages(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	out := Outline(ix, OutlineOptions{Budget: 450, Requirements: outlineReqWords})
	if !strings.Contains(out, "1 package(s) omitted from the summary above") {
		t.Fatalf("expected a note naming the omitted package, got:\n%s", out)
	}
}

func TestOutlineNotesOmittedSymbols(t *testing.T) {
	// One large function (C) next to two tiny ones (A, B), so there is
	// a budget wide enough for A and B's bodies plus the note, but not
	// for C's too.
	src := "package x\n\n" +
		"func A() int { return 1 }\n\n" +
		"func B() int { return 2 }\n\n" +
		"func C() int {\n" + strings.Repeat("\t_ = 1\n", 60) + "\treturn 3\n}\n"
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   src,
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := Outline(ix, OutlineOptions{Budget: 300})
	if !strings.Contains(out, "1 symbol(s)' full source omitted above") {
		t.Fatalf("expected a note naming the omitted symbol body, got:\n%s", out)
	}
	if strings.Contains(out, "\nx.C:\n") {
		t.Fatalf("x.C's body should be exactly what got omitted:\n%s", out)
	}
}

func TestOutlineNeverExceedsBudgetEvenWithNotes(t *testing.T) {
	ix := multiPkgOutlineFixture(t)
	for _, budget := range []int{5, 10, 20, 30, 50, 80, 150, 260, 300, 400} {
		out := Outline(ix, OutlineOptions{Budget: budget, Requirements: outlineReqWords})
		if n := len([]rune(out)); n > budget {
			t.Errorf("budget %d: got %d runes (including any omission notes)", budget, n)
		}
	}
}

func TestBuildAtCommit(t *testing.T) {
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nimport \"time\"\n\nconst TTL = 5 * time.Minute\n")
	old := r.Commit("first")

	r.Write("f.go", "package x\n\nimport \"time\"\n\nconst TTL = 10 * time.Minute\n")
	r.Commit("second")

	ixOld, err := BuildAt(r.Dir, old)
	if err != nil {
		t.Fatal(err)
	}
	ixNew, err := Build(r.Dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fOld, ok := ixOld.Lookup("x.TTL")
	if !ok {
		t.Fatal("TTL missing from the old index")
	}
	fNew, ok := ixNew.Lookup("x.TTL")
	if !ok {
		t.Fatal("TTL missing from the new index")
	}
	if fOld.Fingerprint == fNew.Fingerprint {
		t.Fatal("BuildAt should show the old fingerprint, not today's")
	}
}

func BenchmarkBuild(b *testing.B) {
	files := map[string]string{"go.mod": "module bench\n\ngo 1.22\n"}
	for i := 0; i < 2000; i++ {
		files[fmt.Sprintf("pkg%d/f.go", i)] = fmt.Sprintf("package pkg%d\n\nfunc F%d() int { return %d }\n", i, i, i)
	}
	root := b.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(content), 0o644)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Build(root, Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

// FuzzBuildSingleFile is not in the plan's named test list, but after
// deepCopy stack-overflowed on a real self-referential AST produced by
// go/parser's legacy object resolution (fixed by parsing with
// parser.SkipObjectResolution, plus a seen-pointer guard in deepCopy as
// a second layer), it is worth stress-testing the actual parse-and-index
// path itself, not just go.mod parsing, for any other crash on unusual
// but syntactically-parseable Go source.
func FuzzBuildSingleFile(f *testing.F) {
	for _, s := range []string{
		"func F() {}\n",
		"const (\n\tA = iota\n\tB\n)\n",
		"type T[K comparable, V any] struct {\n\tm map[K]V\n}\n",
		"type T struct{}\nfunc (t *T) M() {}\n",
		"var _ = struct{ A, B int }{}\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		root := writeModule(t, map[string]string{
			"go.mod": "module x\n\ngo 1.22\n",
			"f.go":   "package x\n\n" + src,
		})
		_, _ = Build(root, Options{}) // must never panic, whatever the error
	})
}

func FuzzParseGoMod(f *testing.F) {
	for _, s := range []string{
		"module example.com/app\n\ngo 1.22\n",
		"module \"example.com/app\"\n",
		"// a comment\nmodule x\n",
		"", "module", "module\n", "modulex\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = parseModulePath(strings.NewReader(s))
	})
}

// TestDuplicateSymbolIDResolvesDeterministically is a real gin field-
// test case: mutually-exclusive build-tag-gated files (this project
// never evaluates build constraints, so both are parsed) declaring
// the same name -- gin's own binding.JSON, in both binding.go
// (//go:build !nomsgpack) and binding_nomsgpack.go (//go:build
// nomsgpack). Before a deterministic tiebreak, which copy won
// depended on Go's own unstable sort, which depended on what else
// was in the index -- adding an unrelated file could flip the
// winner, a real determinism violation this test guards against.
func TestDuplicateSymbolIDResolvesDeterministically(t *testing.T) {
	base := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"a.go":   "package x\n\nfunc Dup() int { return 1 }\n",
		"b.go":   "package x\n\nfunc Dup() int { return 2 }\n",
	}
	root := writeModule(t, base)
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, s := range ix.Symbols {
		if s.ID == "x.Dup" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("want exactly one x.Dup symbol (deduplicated), got %d", count)
	}
	sym, ok := ix.Lookup("x.Dup")
	if !ok || sym.File != "a.go" {
		t.Fatalf("want the alphabetically-first file (a.go) to win, got %+v", sym)
	}

	// Add an unrelated file and confirm the winner does not flip.
	withExtra := map[string]string{}
	for k, v := range base {
		withExtra[k] = v
	}
	withExtra["z_unrelated.go"] = "package x\n\nfunc Unrelated() {}\n"
	root2 := writeModule(t, withExtra)
	ix2, err := Build(root2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	sym2, ok := ix2.Lookup("x.Dup")
	if !ok || sym2.File != "a.go" {
		t.Fatalf("an unrelated file being added should not flip which copy wins, got %+v", sym2)
	}
}

// TestDuplicateSymbolIDCombinesFingerprintAcrossBothCopies is the real
// gap left by a deterministic tiebreak alone: knowing which copy wins
// does not help if the LOSING copy's own edits are then invisible to
// drift forever. A real field-test round on gin confirmed this is
// exactly how the build-tag duplicate caused new false alarms: an
// edit to whichever copy lost the tiebreak produced no fingerprint
// change at all. The fix is to hash every copy sharing an ID
// together, so either one's own code changing changes the result,
// regardless of which copy's File/line numbers are shown.
func TestDuplicateSymbolIDCombinesFingerprintAcrossBothCopies(t *testing.T) {
	base := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"a.go":   "package x\n\nfunc Dup() int { return 1 }\n",
		"b.go":   "package x\n\nfunc Dup() int { return 2 }\n",
	}
	root := writeModule(t, base)
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	base0, ok := ix.Lookup("x.Dup")
	if !ok {
		t.Fatal("x.Dup not found")
	}

	editA := map[string]string{}
	for k, v := range base {
		editA[k] = v
	}
	editA["a.go"] = "package x\n\nfunc Dup() int { return 99 }\n" // a.go is the tiebreak winner
	rootA := writeModule(t, editA)
	ixA, err := Build(rootA, Options{})
	if err != nil {
		t.Fatal(err)
	}
	symA, ok := ixA.Lookup("x.Dup")
	if !ok {
		t.Fatal("x.Dup not found")
	}
	if symA.Fingerprint == base0.Fingerprint {
		t.Fatal("editing the winning copy (a.go) should change the combined fingerprint")
	}

	editB := map[string]string{}
	for k, v := range base {
		editB[k] = v
	}
	editB["b.go"] = "package x\n\nfunc Dup() int { return 99 }\n" // b.go LOSES the tiebreak
	rootB := writeModule(t, editB)
	ixB, err := Build(rootB, Options{})
	if err != nil {
		t.Fatal(err)
	}
	symB, ok := ixB.Lookup("x.Dup")
	if !ok {
		t.Fatal("x.Dup not found")
	}
	if symB.Fingerprint == base0.Fingerprint {
		t.Fatal("editing the LOSING copy (b.go) should still change the combined fingerprint -- this is the false negative the fix closes")
	}
	if symB.File != "a.go" {
		t.Fatalf("the shown File should still be the tiebreak winner regardless, got %q", symB.File)
	}
}
