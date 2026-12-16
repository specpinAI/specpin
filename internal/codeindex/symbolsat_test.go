package codeindex

import (
	"reflect"
	"sort"
	"testing"

	"specpin.dev/specpin/internal/testrepo"
)

// TestSymbolsAtMatchesBuildSymbols checks that SymbolsAt (which never
// holds any file's content) returns exactly the same symbols as a
// plain Build of the identical commit.
func TestSymbolsAtMatchesBuildSymbols(t *testing.T) {
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\n// F does a thing.\nfunc F(n int) int {\n\treturn n + 1\n}\n\nconst Limit = 5\n")
	commit := r.Commit("first")

	want, err := Build(r.Dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := SymbolsAt(r.Dir, commit)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	// Build's own Symbols carry the unexported tokens field (K10/K11's
	// relevance cache), which SymbolsAt never populates -- irrelevant
	// to identity, so cleared on both sides before comparing.
	stripTokens(want.Symbols)
	stripTokens(got)
	if !reflect.DeepEqual(want.Symbols, got) {
		t.Fatalf("SymbolsAt should match Build's own symbols exactly:\nBuild: %+v\nSymbolsAt: %+v", want.Symbols, got)
	}
}

func stripTokens(syms []Symbol) {
	for i := range syms {
		syms[i].tokens = nil
	}
}

// TestSymbolsAtUsesCacheWithoutFetchingContent proves SymbolsAt
// actually consults the parse cache before fetching content, the
// same poisoning technique K9's own cache tests use: a cache entry
// poisoned with a fake Doc value surfaces in SymbolsAt's own result,
// which a real re-fetch-and-reparse could never produce.
func TestSymbolsAtUsesCacheWithoutFetchingContent(t *testing.T) {
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	src := "package x\n\nfunc F() {}\n"
	r.Write("f.go", src)
	commit := r.Commit("first")

	ix, err := Build(r.Dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	sym, ok := ix.Lookup("x.F")
	if !ok {
		t.Fatal("missing x.F")
	}

	blobHash := gitBlobHash([]byte(src))
	writeFileCache(r.Dir, blobHash, "x", cachedFile{
		Symbols: []Symbol{{
			ID: "x.F", Kind: KindFunc, Package: "x", File: "f.go",
			StartLine: sym.StartLine, EndLine: sym.EndLine,
			Signature: sym.Signature, Doc: "FAKE_FROM_CACHE", Fingerprint: sym.Fingerprint,
		}},
	})

	syms, err := SymbolsAt(r.Dir, commit)
	if err != nil {
		t.Fatal(err)
	}
	var got Symbol
	for _, s := range syms {
		if s.ID == "x.F" {
			got = s
		}
	}
	if got.Doc != "FAKE_FROM_CACHE" {
		t.Fatalf("want the cached (fake) entry reused instead of a fresh parse, got %+v", got)
	}
}

// TestSymbolsAtHandlesExternalTestPackage checks that a _test.go
// file's external-test-package suffix (which needs a peek at its own
// content, so it always fetches, unlike a non-test file) still
// resolves correctly.
func TestSymbolsAtHandlesExternalTestPackage(t *testing.T) {
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nfunc F() {}\n")
	r.Write("f_test.go", "package x_test\n\nfunc TestF(t *testing.T) {}\n")
	commit := r.Commit("first")

	syms, err := SymbolsAt(r.Dir, commit)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]bool{}
	for _, s := range syms {
		byID[s.ID] = true
	}
	if !byID["x_test.TestF"] {
		t.Fatalf("want x_test.TestF (external test package), got %v", byID)
	}
}

// TestSymbolsAtReflectsLaterContentChange: SymbolsAt must still see a
// genuine content change between two commits, not just reuse a stale
// cache entry forever.
func TestSymbolsAtReflectsLaterContentChange(t *testing.T) {
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nfunc F() int { return 1 }\n")
	first := r.Commit("first")

	r.Write("f.go", "package x\n\nfunc F() int { return 2 }\n")
	second := r.Commit("second")

	syms1, err := SymbolsAt(r.Dir, first)
	if err != nil {
		t.Fatal(err)
	}
	syms2, err := SymbolsAt(r.Dir, second)
	if err != nil {
		t.Fatal(err)
	}
	fp := func(syms []Symbol) string {
		for _, s := range syms {
			if s.ID == "x.F" {
				return s.Fingerprint
			}
		}
		return ""
	}
	if fp(syms1) == "" || fp(syms1) == fp(syms2) {
		t.Fatalf("changed content must produce a different fingerprint: %q vs %q", fp(syms1), fp(syms2))
	}
}
