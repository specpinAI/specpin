package codeindex

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"specpin.dev/specpin/internal/testrepo"
)

// TestBuildReusesCacheForUnchangedFile directly observes that a
// second Build reuses the cache rather than re-parsing: the cache
// entry for f.go's exact content is overwritten with a recognizable
// fake value after the first build, and the second build is checked
// to return that fake value -- a real re-parse could never produce it.
func TestBuildReusesCacheForUnchangedFile(t *testing.T) {
	src := "package x\n\nfunc F() {}\n"
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   src,
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	sym, ok := ix.Lookup("x.F")
	if !ok {
		t.Fatal("missing x.F")
	}

	blobHash := gitBlobHash([]byte(src))
	writeFileCache(root, blobHash, "x", cachedFile{
		Symbols: []Symbol{{
			ID: "x.F", Kind: KindFunc, Package: "x", File: "f.go",
			StartLine: sym.StartLine, EndLine: sym.EndLine,
			Signature: sym.Signature, Doc: "FAKE_FROM_CACHE", Fingerprint: sym.Fingerprint,
		}},
		Src: map[string]string{"x.F": "func F() {}"},
	})

	ix2, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	sym2, ok := ix2.Lookup("x.F")
	if !ok || sym2.Doc != "FAKE_FROM_CACHE" {
		t.Fatalf("want the cached (fake) entry reused instead of a fresh parse, got %+v", sym2)
	}
}

func TestBuildCacheMissForChangedContent(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   "package x\n\nfunc F() int { return 1 }\n",
	})
	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fp1, _ := ix.Lookup("x.F")

	if err := os.WriteFile(filepath.Join(root, "f.go"), []byte("package x\n\nfunc F() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ix2, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	fp2, ok := ix2.Lookup("x.F")
	if !ok {
		t.Fatal("missing x.F after edit")
	}
	if fp1.Fingerprint == fp2.Fingerprint {
		t.Fatalf("changed content must produce a cache miss and a fresh (different) fingerprint, got the same: %s", fp1.Fingerprint)
	}
}

// TestBuildAtReusesCacheAcrossCommitsWithIdenticalBlob checks cross-
// call sharing: the same file content at two different commits (only
// an unrelated file changed between them) hits the identical cache
// entry -- proven the same way, by poisoning it with a fake value
// between the two BuildAt calls.
func TestBuildAtReusesCacheAcrossCommitsWithIdenticalBlob(t *testing.T) {
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	src := "package x\n\nfunc F() {}\n"
	r.Write("f.go", src)
	first := r.Commit("first")

	r.Write("unrelated.go", "package x\n\nfunc Unrelated() {}\n")
	second := r.Commit("unrelated change")

	ix, err := BuildAt(r.Dir, first)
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
		Src: map[string]string{"x.F": "func F() {}"},
	})

	ix2, err := BuildAt(r.Dir, second)
	if err != nil {
		t.Fatal(err)
	}
	sym2, ok := ix2.Lookup("x.F")
	if !ok || sym2.Doc != "FAKE_FROM_CACHE" {
		t.Fatalf("want f.go's unchanged content to hit the same cache entry at a later commit, got %+v", sym2)
	}
}

func TestCacheCorruptionFallsBackToReparsing(t *testing.T) {
	src := "package x\n\nfunc F() {}\n"
	root := writeModule(t, map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go":   src,
	})
	blobHash := gitBlobHash([]byte(src))
	path := cachePath(root, cacheKey(blobHash, "x"))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not valid json at all"), 0o644); err != nil {
		t.Fatal(err)
	}

	ix, err := Build(root, Options{})
	if err != nil {
		t.Fatalf("a corrupted cache entry must never fail the build: %v", err)
	}
	sym, ok := ix.Lookup("x.F")
	if !ok || sym.Doc != "" {
		t.Fatalf("want a correct, freshly-parsed symbol despite the corrupted cache, got %+v (ok=%v)", sym, ok)
	}
}

// TestIndexFromCacheIdenticalToFreshBuild is the hard guarantee: a
// cold build (populating the cache) and a warm build (reading it
// back) must produce byte-identical Index.Symbols, never an
// approximation.
func TestIndexFromCacheIdenticalToFreshBuild(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":    "module x\n\ngo 1.22\n",
		"f.go":      "package x\n\n// F does a thing.\nfunc F(n int) int {\n\treturn n + 1\n}\n\nconst Limit = 5\n",
		"f_test.go": "package x\n\nfunc TestF(t *testing.T) {}\n",
	})
	cold, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	warm, err := Build(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cold.Symbols, warm.Symbols) {
		t.Fatalf("cold and warm builds must be byte-identical:\ncold: %+v\nwarm: %+v", cold.Symbols, warm.Symbols)
	}
	if !reflect.DeepEqual(cold.Errors, warm.Errors) {
		t.Fatalf("cold and warm builds' errors must match: %v vs %v", cold.Errors, warm.Errors)
	}
}
