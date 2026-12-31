// Package codeindex builds a deterministic list of every Go symbol in a
// repository, each with a fingerprint that changes only when the symbol's
// actual code changes -- never for a rename of something else, a
// reformat, or a comment edit. Drift detection (M3) compares these
// fingerprints over time; this package only produces them.
package codeindex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math/bits"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"specpin.dev/specpin/internal/gitx"
)

// Kind is the sort of declaration a Symbol represents.
type Kind string

const (
	KindFunc   Kind = "func"
	KindMethod Kind = "method"
	KindType   Kind = "type"
	KindConst  Kind = "const"
	KindVar    Kind = "var"
)

// Symbol is one indexed Go declaration.
type Symbol struct {
	ID          string `json:"id"`
	Kind        Kind   `json:"kind"`
	Package     string `json:"package"` // the symbol's import path, without its own name
	File        string `json:"file"`    // repo-relative, forward slashes
	StartLine   int    `json:"start_line"`
	EndLine     int    `json:"end_line"`
	IsTest      bool   `json:"is_test"`
	Signature   string `json:"signature"`
	Doc         string `json:"doc,omitempty"`
	Fingerprint string `json:"fingerprint"`

	// tokens is scoreSymbol's own tokenized words (ID's own name,
	// Signature and Doc), computed once in finalize rather than on
	// every scoring call. Unexported, so it never appears in JSON --
	// a pure in-memory speedup, found necessary by a real field test
	// against a 107,000-symbol repository (Kubernetes) where the same
	// per-symbol text was being re-tokenized from scratch on roughly
	// 39 separate scoring passes in a single `specpin link --stats`
	// run, accounting for the bulk of a 43-46 second total.
	tokens []string
}

// Options controls what Build indexes.
type Options struct {
	// Paths restricts indexing to these repo-relative directories (and
	// their subdirectories). Empty means the whole repository.
	Paths []string
}

// Index is the result of Build or BuildAt.
type Index struct {
	Symbols []Symbol
	// Errors holds one message per file that failed to parse; those
	// files contribute no symbols, but indexing continues past them.
	Errors []string

	byID map[string]*Symbol
	byFP map[string][]*Symbol
	src  map[string]string
	// files holds the exact bytes every indexed file was built from
	// (the live working tree for Build, or `git show` output for
	// BuildAt) -- kept so FingerprintRange can re-parse a symbol's own
	// file on demand without touching disk or git again, and so it
	// sees exactly what this Index was actually built from either way.
	files map[string][]byte
	// idf weights each word seen anywhere in this Index by how rare it
	// is across the whole repository: idf[w] is low for a word nearly
	// every symbol's doc comment shares, high for one that appears in
	// only a handful of symbols. scoreSymbol sums idf[w] per matching
	// word instead of counting 1 -- found necessary by a real
	// Kubernetes-scale field test, where a single requirement scored
	// "relevant" to up to 74% of the repository's packages, because
	// Kubernetes' hundreds of near-identical versioned API packages
	// share enough generic vocabulary ("resource", "object", "spec")
	// that plain word-overlap counting cannot tell them apart from a
	// genuine match. Computed once per Build, in finalize, the same
	// place Symbol.tokens is.
	idf map[string]int
	// methodsByName maps "package#methodName" to every method in that
	// package sharing that bare name (the text after a method ID's own
	// last dot) -- precomputed once in finalize, the same O(1)-lookup
	// pattern as byID/byFP, so ReferencedSymbols resolving a
	// `recv.Method()` call stays O(selectors in one body), never
	// O(repository size): a real Kubernetes-scale field test already
	// found exactly this shape of scan (K10/K11) dominating a run's
	// cost when it wasn't precomputed.
	methodsByName map[string][]*Symbol
	// initOverrideFP caches FingerprintInitOverrides' own result per
	// var ID, precomputed once in finalize -- the same O(1)-lookup
	// pattern as byID/byFP/methodsByName, found necessary by a real
	// field-testing regression (G61): initOverrideAssigns re-scans and
	// re-parses every file in a var's own package from scratch on
	// EVERY call, and ReferenceFingerprint (G59) calls it for every
	// referenced var on every single drift check, even when nothing
	// about that var changed -- measured at roughly 40% slower
	// `specpin verify` on a real repo before this existed. Precomputed
	// here (single-threaded, before any concurrent reader) rather
	// than cached lazily behind a mutex, since explain's own
	// parallel mode (ExplainReport) can call ReferenceFingerprint
	// from several goroutines against the same Index at once.
	initOverrideFP map[string]string
}

// OverrideLocation is one extra place, beyond a symbol's own anchored
// lines or sub-range, that its fingerprint folds in -- a later plain
// reassignment to a field it sets (FieldOverrideLines,
// RangeOverrideLines), or a same-package init() function's own
// assignment to a linked var (InitOverrideLines). A presentation
// layer (explain's own NEW CODE block, blame) uses these to show or
// attribute the real edit, since the symbol's own anchored text never
// changes when one of these is what actually drifted.
type OverrideLocation struct {
	File  string `json:"file"`
	Lines [2]int `json:"lines"`
}

// Lookup returns the symbol with this exact ID.
func (ix *Index) Lookup(id string) (Symbol, bool) {
	s, ok := ix.byID[id]
	if !ok {
		return Symbol{}, false
	}
	return *s, true
}

// ByFingerprint returns every symbol with this exact fingerprint, sorted
// by ID. Usually zero or one; more than one is ambiguous on purpose --
// callers (drift's "moved" detection) must not guess among them.
func (ix *Index) ByFingerprint(fp string) []Symbol {
	var out []Symbol
	for _, s := range ix.byFP[fp] {
		out = append(out, *s)
	}
	return out
}

// Source returns the exact text of id's declaration.
func (ix *Index) Source(id string) (string, error) {
	s, ok := ix.src[id]
	if !ok {
		return "", fmt.Errorf("no such symbol: %q", id)
	}
	return s, nil
}

// sourceSpan returns the exact current text of file's bytes between
// start and end, using fset to resolve the positions -- the same
// extraction parseFile's own text closure does, shared here so
// FieldOverrideSource/RangeOverrideSource/InitOverrideSource can show
// an override statement's real text rather than reprinting it from
// the AST, which would lose the symbol's own formatting.
func (ix *Index) sourceSpan(file string, fset *token.FileSet, start, end token.Pos) string {
	data, ok := ix.files[file]
	if !ok {
		return ""
	}
	sp, ep := fset.Position(start), fset.Position(end)
	if sp.Offset < 0 || ep.Offset > len(data) || sp.Offset > ep.Offset {
		return ""
	}
	return string(data[sp.Offset:ep.Offset])
}

func newIndex() *Index {
	return &Index{byID: map[string]*Symbol{}, byFP: map[string][]*Symbol{}, src: map[string]string{}, methodsByName: map[string][]*Symbol{}, initOverrideFP: map[string]string{}}
}

func (ix *Index) finalize(symbols []Symbol, errs []string, src map[string]string) {
	sort.Slice(symbols, func(i, j int) bool {
		if symbols[i].ID != symbols[j].ID {
			return symbols[i].ID < symbols[j].ID
		}
		// Two symbols sharing the same ID is a real case, not a
		// bug: mutually-exclusive build-tag-gated files declaring
		// the same name (gin's own binding.JSON, present in both
		// binding.go, //go:build !nomsgpack, and
		// binding_nomsgpack.go, //go:build nomsgpack) -- this
		// project never evaluates build constraints, so both get
		// parsed. Breaking the tie by file path alone means which
		// copy wins is always the same regardless of what else is
		// in the index: before this, plain sort.Slice gave no
		// tiebreak at all, so Go's own unstable sort let an
		// unrelated file added elsewhere flip the winner -- a real
		// determinism violation (two runs over *unchanged* code
		// reporting different fingerprints) found by field-testing.
		return symbols[i].File < symbols[j].File
	})
	sort.Strings(errs)

	// Keep one Symbol per ID (the lowest file path, the same
	// deterministic tiebreak as the sort above) for every presentation
	// field -- File/StartLine/EndLine/Signature/Doc -- rather than
	// carrying two symbols under the identical ID through byID/byFP/
	// Outline/etc, each of which would otherwise need its own "which
	// one did I mean" answer. But its Fingerprint is *combined* across
	// every copy sharing the ID, not just the kept copy's own: hashing
	// only the kept copy would make the other copy's own edits
	// invisible to drift forever -- exactly the false-negative risk
	// this project treats as most severe, worse than showing the
	// "wrong" copy's own line numbers. Combining means either copy's
	// code changing changes the stored fingerprint, regardless of
	// which copy a real build would actually keep.
	deduped := symbols[:0]
	for i := 0; i < len(symbols); {
		j := i + 1
		for j < len(symbols) && symbols[j].ID == symbols[i].ID {
			j++
		}
		kept := symbols[i]
		if j-i > 1 {
			kept.Fingerprint = combineFingerprints(symbols[i:j])
		}
		deduped = append(deduped, kept)
		i = j
	}
	symbols = deduped

	ix.Symbols, ix.Errors, ix.src = symbols, errs, src
	df := map[string]int{}
	for i := range ix.Symbols {
		s := &ix.Symbols[i]
		s.tokens = symbolTokens(*s)
		ix.byID[s.ID] = s
		ix.byFP[s.Fingerprint] = append(ix.byFP[s.Fingerprint], s)
		if s.Kind == KindMethod {
			ix.methodsByName[s.Package+"#"+symbolName(s.ID)] = append(ix.methodsByName[s.Package+"#"+symbolName(s.ID)], s)
		}

		counted := map[string]bool{}
		for _, w := range s.tokens {
			if !counted[w] {
				counted[w] = true
				df[w]++
			}
		}
	}
	ix.idf = make(map[string]int, len(df))
	total := len(ix.Symbols)
	for w, d := range df {
		// bits.Len, not a straight ratio: a word in exactly one symbol
		// out of a hundred thousand would otherwise score tens of
		// thousands of points higher than one in a handful of symbols,
		// letting one coincidental rare-word match swamp every other
		// signal. The log2-ish scale keeps rarer words weighted higher
		// (monotonic in total/d) without that blowup, stays integer
		// (no float-determinism question), and degrades to the old
		// scoreSymbol's plain +1-per-match when every matching word
		// happens to be maximally common (d == total, so total/d == 1,
		// bits.Len(1) == 1).
		ix.idf[w] = bits.Len(uint(total / max(1, d)))
	}

	// initOverrideFP (G61): precomputed once, here, for every var --
	// ix.byID and ix.files are both already populated by this point
	// (ix.files is set by the caller before finalize runs). Doing this
	// here, single-threaded, rather than caching lazily on first call,
	// is what makes it safe for ReferenceFingerprint to be called from
	// several goroutines at once (ExplainReport's own parallel mode)
	// without a mutex.
	for i := range ix.Symbols {
		s := &ix.Symbols[i]
		if s.Kind != KindVar {
			continue
		}
		if fp, err := ix.FingerprintInitOverrides(s.ID); err == nil {
			ix.initOverrideFP[s.ID] = fp
		}
	}
}

// combineFingerprints hashes every one of dups' own fingerprints
// together, in the same file-path order finalize already sorted them
// into -- deterministic regardless of what else is in the index (the
// order is fixed by file path, never by map or sort-tie luck), and
// changes if any single one of dups changes, even though only one of
// them is kept as the Symbol shown for presentation.
func combineFingerprints(dups []Symbol) string {
	h := sha256.New()
	for _, d := range dups {
		h.Write([]byte(d.Fingerprint))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ReferenceFingerprint returns sym's own comparable fingerprint for
// reference tracking (store.SymbolRef.RefFingerprints) -- sym's own
// declared Fingerprint, folded together with its CURRENT init()
// override fingerprint (FingerprintInitOverrides) when sym is a var
// with one, the same way a directly-linked var's own InitFingerprint
// already is. A real field-testing gap (gin's own "agent-view" X1,
// tenth round): G24 tracks a var's own init() override only when that
// var IS the linked ref itself; a var merely REFERENCED by some other
// linked function (read, never itself linked) had its own init()
// override tracked nowhere at all -- an agent that links a
// requirement to a function reading NotFoundBody, rather than to
// NotFoundBody directly, saw no drift at all when a later init()
// quietly rewrote it, since NotFoundBody's own DECLARED fingerprint
// never changed. sym.Fingerprint alone, unchanged, for anything that
// is not a var, or a var with no override -- the ordinary case.
func (ix *Index) ReferenceFingerprint(sym Symbol) string {
	if sym.Kind != KindVar {
		return sym.Fingerprint
	}
	initFP, err := ix.FingerprintInitOverrides(sym.ID)
	if err != nil || initFP == "" {
		return sym.Fingerprint
	}
	h := sha256.New()
	h.Write([]byte(sym.Fingerprint))
	h.Write([]byte{0})
	h.Write([]byte(initFP))
	return hex.EncodeToString(h.Sum(nil))
}

// BodyHashPrefix says how a body hash is made, so that can change later.
const BodyHashPrefix = "b1:"

// BodyHash is sym's fingerprint, in the form that leaves this machine. The
// same code has the same hash whatever its name and file, and however it is
// commented and laid out.
func (ix *Index) BodyHash(sym Symbol) string {
	return BodyHashPrefix + ix.ReferenceFingerprint(sym)
}

// Build indexes the live working tree rooted at root.
func Build(root string, opts Options) (*Index, error) {
	files, err := gatherLive(root)
	if err != nil {
		return nil, err
	}
	return buildFromFiles(root, files, opts)
}

// BuildAt indexes the repository as it was at commit, using git show
// rather than the working tree -- used by drift to compare today's code
// against the code at a doc's baseline commit.
func BuildAt(root, commit string) (*Index, error) {
	paths, err := gitx.ListFilesAt(root, commit)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, p := range paths {
		if !wantFile(p) {
			continue
		}
		data, err := gitx.ShowFileAt(root, commit, p)
		if err != nil {
			return nil, err
		}
		files[p] = data
	}
	return buildFromFiles(root, files, Options{})
}

// wantFile reports whether p (a repo-relative path with forward slashes)
// is a file this package ever indexes or reads for module resolution,
// before even considering its content.
func wantFile(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if skipDir(part) {
			return false
		}
	}
	return strings.HasSuffix(p, ".go") || path.Base(p) == "go.mod"
}

func skipDir(name string) bool {
	switch name {
	case "vendor", "testdata", "node_modules":
		return true
	}
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func gatherLive(root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !wantFile(rel) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	return files, err
}

type modRoot struct {
	dir  string // "" for the repo root, else a repo-relative directory
	path string
}

func resolveModules(files map[string][]byte) []modRoot {
	var roots []modRoot
	for p, data := range files {
		if path.Base(p) != "go.mod" {
			continue
		}
		mp, err := parseModulePath(bytes.NewReader(data))
		if err != nil || mp == "" {
			continue
		}
		dir := strings.TrimSuffix(p, "go.mod")
		dir = strings.TrimSuffix(dir, "/")
		roots = append(roots, modRoot{dir: dir, path: mp})
	}
	sort.Slice(roots, func(i, j int) bool { return len(roots[i].dir) > len(roots[j].dir) })
	return roots
}

func importPathFor(fileDir string, roots []modRoot) (modRoot, bool) {
	for _, r := range roots {
		if r.dir == "" || fileDir == r.dir || strings.HasPrefix(fileDir, r.dir+"/") {
			rel := strings.TrimPrefix(fileDir, r.dir)
			rel = strings.TrimPrefix(rel, "/")
			base := r.path
			if rel != "" {
				base = r.path + "/" + rel
			}
			return modRoot{dir: r.dir, path: base}, true
		}
	}
	return modRoot{}, false
}

// isGenerated reports whether the comment text before the package clause
// marks data as a generated file, per the standard convention.
func isGenerated(data []byte) bool {
	if i := bytes.Index(data, []byte("package ")); i >= 0 {
		data = data[:i]
	}
	return bytes.Contains(data, []byte("Code generated")) && bytes.Contains(data, []byte("DO NOT EDIT"))
}

type fileResult struct {
	path    string
	symbols []Symbol
	src     map[string]string
	err     string
}

func buildFromFiles(root string, files map[string][]byte, opts Options) (*Index, error) {
	roots := resolveModules(files)

	var goFiles []string
	for p := range files {
		if strings.HasSuffix(p, ".go") && pathAllowed(p, opts.Paths) {
			goFiles = append(goFiles, p)
		}
	}
	sort.Strings(goFiles)

	results := make([]fileResult, len(goFiles))
	sem := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)))
	var wg sync.WaitGroup
	for i, p := range goFiles {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = parseFileCached(root, p, files[p], roots)
		}(i, p)
	}
	wg.Wait()

	var symbols []Symbol
	var errs []string
	for _, r := range results {
		if r.err != "" {
			errs = append(errs, r.err)
			continue
		}
		symbols = append(symbols, r.symbols...)
	}
	// Merged highest file path first, lowest last, so the lowest path
	// wins any duplicate-ID collision (last write to the map wins) --
	// the same tiebreak finalize's own sort uses to pick which copy's
	// Symbol is kept, so the shown source text always matches the
	// shown file/line numbers instead of silently coming from whichever
	// file parsed last in goFiles' own ascending order.
	src := map[string]string{}
	for i := len(results) - 1; i >= 0; i-- {
		if results[i].err != "" {
			continue
		}
		for k, v := range results[i].src {
			src[k] = v
		}
	}

	ix := newIndex()
	ix.files = files
	ix.finalize(symbols, errs, src)
	return ix, nil
}

func pathAllowed(p string, paths []string) bool {
	if len(paths) == 0 {
		return true
	}
	dir := path.Dir(p)
	for _, want := range paths {
		want = strings.Trim(filepath.ToSlash(want), "/")
		if dir == want || strings.HasPrefix(dir, want+"/") {
			return true
		}
	}
	return false
}

// parseFileCached is parseFile with a cache in front of it, keyed by
// the file's own content (gitBlobHash) and import path -- an
// unchanged file is never re-parsed, on this run or any later one,
// live working tree or a historical commit alike (both land on the
// same cache entry for identical content). A cache miss, including
// any read/write failure, always falls back to parseFile unchanged;
// this is a performance cache, never a correctness dependency.
//
// The import path -- needed for the cache key itself -- cannot
// always be known without parsing: an external test package
// ("package foo_test") adds a "_test" suffix that only the parsed
// package clause reveals. A full parse is too expensive to do just
// to find that out, so a cheap, package-clause-only parse resolves
// it first; only a _test.go file can possibly be an external test
// package, so every other file skips that step entirely.
func parseFileCached(root, p string, data []byte, roots []modRoot) fileResult {
	if isGenerated(data) {
		return fileResult{path: p}
	}
	dir := path.Dir(p)
	if dir == "." {
		dir = ""
	}
	mod, ok := importPathFor(dir, roots)
	if !ok {
		// Let parseFile produce the authoritative error -- never
		// hand-roll a second error message for the same failure.
		return parseFile(p, data, roots)
	}
	importPath := mod.path
	if strings.HasSuffix(p, "_test.go") {
		fset := token.NewFileSet()
		clause, err := parser.ParseFile(fset, p, data, parser.PackageClauseOnly)
		if err != nil {
			return parseFile(p, data, roots)
		}
		if strings.HasSuffix(clause.Name.Name, "_test") {
			importPath += "_test"
		}
	}

	blobHash := gitBlobHash(data)
	if cf, hit := readFileCache(root, blobHash, importPath); hit {
		// File and IsTest are the two Symbol fields derived from the
		// *path*, not the content -- a different path with byte-
		// identical content (a move or rename, exactly what
		// TestMoveToOtherFileIsOK exercises) must never leak the
		// cached entry's original path. Every other field (Kind,
		// Signature, Doc, Fingerprint, StartLine, EndLine) is purely
		// content-derived and safe to reuse as cached.
		isTest := strings.HasSuffix(p, "_test.go")
		symbols := make([]Symbol, len(cf.Symbols))
		for i, s := range cf.Symbols {
			s.File = p
			s.IsTest = isTest
			symbols[i] = s
		}
		src := cf.Src
		if src == nil {
			src = map[string]string{}
		}
		return fileResult{path: p, symbols: symbols, src: src}
	}

	res := parseFile(p, data, roots)
	if res.err == "" {
		writeFileCache(root, blobHash, importPath, cachedFile{Symbols: res.symbols, Src: res.src})
	}
	return res
}

func parseFile(p string, data []byte, roots []modRoot) fileResult {
	if isGenerated(data) {
		return fileResult{path: p}
	}
	fset := token.NewFileSet()
	// SkipObjectResolution: the legacy Ident.Obj resolution creates a
	// self-referential cycle (a declaring node's name Ident points at an
	// Object whose Decl points back at the same node), which sends a
	// generic AST deep-copy like stripNode's into infinite recursion.
	// SpecPin never needs identifier resolution, only structural printing.
	f, err := parser.ParseFile(fset, p, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return fileResult{path: p, err: fmt.Sprintf("%s: %v", p, err)}
	}

	dir := path.Dir(p)
	if dir == "." {
		dir = ""
	}
	mod, ok := importPathFor(dir, roots)
	if !ok {
		return fileResult{path: p, err: fmt.Sprintf("%s: no go.mod found for this file's module", p)}
	}
	importPath := mod.path
	if strings.HasSuffix(f.Name.Name, "_test") {
		importPath += "_test"
	}
	isTest := strings.HasSuffix(p, "_test.go")

	var symbols []Symbol
	src := map[string]string{}
	text := func(start, end token.Pos) string {
		sp, ep := fset.Position(start), fset.Position(end)
		if sp.Offset < 0 || ep.Offset > len(data) || sp.Offset > ep.Offset {
			return ""
		}
		return string(data[sp.Offset:ep.Offset])
	}
	lines := func(start, end token.Pos) (int, int) {
		return fset.Position(start).Line, fset.Position(end).Line
	}
	add := func(id string, kind Kind, start, end token.Pos, sig, doc, fp string) {
		s := Symbol{ID: id, Kind: kind, Package: importPath, File: p, IsTest: isTest, Signature: sig, Doc: doc, Fingerprint: fp}
		s.StartLine, s.EndLine = lines(start, end)
		symbols = append(symbols, s)
		src[id] = text(start, end)
	}

	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			id, kind := funcSymbolID(importPath, d)
			if id == "" {
				continue
			}
			add(id, kind, d.Pos(), d.End(), funcSignature(d), firstDocLine(d.Doc), fingerprintFunc(d))

		case *ast.GenDecl:
			switch d.Tok {
			case token.TYPE:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || ts.Name.Name == "_" {
						continue
					}
					id := importPath + "." + ts.Name.Name
					add(id, KindType, ts.Pos(), ts.End(), typeSignature(ts), firstDocLine(docOf(ts.Doc, d.Doc)), fingerprintType(ts))
				}
			case token.CONST, token.VAR:
				kind := KindConst
				if d.Tok == token.VAR {
					kind = KindVar
				}
				var lastType ast.Expr
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					if vs.Type != nil {
						lastType = vs.Type
					}
					fpSpec := vs
					if vs.Type == nil && lastType != nil {
						cp := *vs
						cp.Type = lastType
						fpSpec = &cp
					}
					sig := truncate(strings.TrimSpace(printNode(fpSpec)), 200)
					doc := firstDocLine(docOf(vs.Doc, d.Doc))
					for _, name := range vs.Names {
						if name.Name == "_" {
							continue
						}
						id := importPath + "." + name.Name
						add(id, kind, vs.Pos(), vs.End(), sig, doc, fingerprintValue(fpSpec, name))
					}
				}
			}
		}
	}

	return fileResult{path: p, symbols: symbols, src: src}
}
