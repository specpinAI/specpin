package codeindex

import (
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"

	"specpin.dev/specpin/internal/gitx"
)

// SymbolsAt returns every symbol in the repository as of commit,
// without ever holding any file's own source text -- a much cheaper
// alternative to BuildAt for a caller that only needs each symbol's
// own identity (ID, Kind, Fingerprint, location), never its source
// (drift's omission check, G16). BuildAt fetches every file's content
// with `git show` unconditionally, even when K9's parse cache already
// has that exact content cached by blob hash; against a large,
// previously-unseen commit that is one git subprocess per file,
// dwarfing everything else `specpin verify` does (found directly: a
// 5,000-file benchmark repository took over 20 extra seconds).
// SymbolsAt instead gets every file's blob hash straight from `git
// ls-tree` (gitx.ListFilesAtWithBlobHashes, the same call K9 already
// uses for the live tree) and only ever fetches a file's content when
// the cache itself needs it: a cache miss, or a _test.go file (whose
// cache key depends on a package-clause peek at its own content).
func SymbolsAt(root, commit string) ([]Symbol, error) {
	blobHashes, err := gitx.ListFilesAtWithBlobHashes(root, commit)
	if err != nil {
		return nil, err
	}

	var wanted []string
	for p := range blobHashes {
		if wantFile(p) {
			wanted = append(wanted, p)
		}
	}
	sort.Strings(wanted)

	fetch := func(p string) ([]byte, error) { return gitx.ShowFileAt(root, commit, p) }

	// go.mod content is needed up front to resolve module roots, which
	// every other file's own cache key (its import path) depends on --
	// cheap, since a repository has only a handful of go.mod files
	// regardless of its total size.
	modFiles := map[string][]byte{}
	for _, p := range wanted {
		if path.Base(p) == "go.mod" {
			data, err := fetch(p)
			if err != nil {
				return nil, err
			}
			modFiles[p] = data
		}
	}
	roots := resolveModules(modFiles)

	results := make([][]Symbol, len(wanted))
	sem := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)))
	var wg sync.WaitGroup
	for i, p := range wanted {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = symbolsAtFile(root, p, blobHashes[p], roots, fetch)
		}(i, p)
	}
	wg.Wait()

	var out []Symbol
	for _, syms := range results {
		out = append(out, syms...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// symbolsAtFile returns p's own symbols at blobHash, fetching p's
// content only when the parse cache can't already answer without it:
// a cache miss, or a _test.go file (its own cache key depends on a
// package-clause peek at its own content, same as parseFileCached).
// Any failure (fetch, parse) degrades to no symbols for this one
// file, never an error for the whole call -- missing one old file's
// symbols is a rare, acceptable false positive for the one caller
// this exists for (a symbol wrongly looking new), never worth failing
// `specpin verify` outright over.
func symbolsAtFile(root, p, blobHash string, roots []modRoot, fetch func(string) ([]byte, error)) []Symbol {
	dir := path.Dir(p)
	if dir == "." {
		dir = ""
	}
	if mod, ok := importPathFor(dir, roots); ok && !strings.HasSuffix(p, "_test.go") {
		if cf, hit := readFileCache(root, blobHash, mod.path); hit {
			syms := make([]Symbol, len(cf.Symbols))
			for i, s := range cf.Symbols {
				s.File = p
				s.IsTest = false
				syms[i] = s
			}
			return syms
		}
	}
	data, err := fetch(p)
	if err != nil {
		return nil
	}
	return parseFileCached(root, p, data, roots).symbols
}
