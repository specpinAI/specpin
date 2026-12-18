package codeindex

import (
	"fmt"
	"go/ast"
	"sort"
	"strconv"
	"strings"
)

// ReferencedSymbols returns every package-level const, var, func or
// method in symbolID's own package that its body directly names --
// a bare identifier (a func or value passed around, or called
// directly), or a selector's method name (`recv.Method()`, or
// `recv.Method` passed as a value, matched against same-package
// methods purely by name, since this project avoids go/types
// throughout and so never resolves recv's actual type) -- plus every
// one of those own func/method references' own one further level of
// references (extendOneLevelDeeper): a real field-testing gap found a
// changed reference two calls below a linked symbol (gin's own
// jsonBinding.Bind -> decodeJSON -> validate) invisible when only one
// level was followed. Fingerprint tracking only, deliberately not
// extended to presentation: this widens what RefFingerprints/
// ChangedRefs follows, so detection catches a depth-2 change, but a
// presentation layer still narrows OldCode/NewCode to depth-1
// references, the same as before -- going two calls deep into WHY
// something changed would show the agent code several calls removed
// from the actual linked symbol, with diminishing relevance the
// deeper it goes. Only meaningful for a func or method; returns an
// error for any other Kind, the same restriction selectStmts already
// has.
//
// There is no scope or shadowing tracking: a local variable or
// parameter that happens to share a package-level name is still
// reported as a reference, even though the body may never actually
// touch the package-level one. That can occasionally over-report (a
// false positive -- drift might name a symbol that isn't really the
// cause) but never under-reports a genuine reference, the same
// false-positive-over-false-negative tradeoff sub_stmts already makes
// for an agent's own choice of statement range. A method-name match
// ambiguous between two different types in the same package (both
// happening to have a same-named method) reports every one of them,
// for the same reason.
func (ix *Index) ReferencedSymbols(symbolID string) ([]Symbol, error) {
	return ix.referencedSymbolsCore(symbolID, nil)
}

// ReferencedSymbolsFiltered is ReferencedSymbols, except
// extendOneLevelDeeper's own depth-2 expansion never follows through
// a level-1 bridge symbol whose ID is in exclude -- so a symbol some
// OTHER requirement in the same doc already links directly is never
// also duplicated two hops away from THIS one. A real field-testing
// case: handleHTTPRequest calls redirectTrailingSlash and
// redirectFixedPath (level 1), both of which call redirectRequest
// (level 2) -- but redirectTrailingSlash is itself FR-1's own direct
// link, so FR-2/FR-3/FR-5 (linked to handleHTTPRequest) following
// depth-2 through it to redirectRequest just duplicated a change
// FR-1 already correctly reports, on every redirect-related edit.
// Excluding the bridge, not the depth-2 symbol itself, means a
// genuinely different path to the same depth-2 symbol (through a
// bridge nobody else owns) still counts.
//
// Only ever used by link.Fill and drift.Ack's own RefFingerprints
// population, which have the whole doc's other links to build
// exclude from; a presentation layer (WrapperTarget-adjacent checks,
// the explain newly-referenced diff) has no such concept and keeps
// using the plain, unfiltered ReferencedSymbols.
func (ix *Index) ReferencedSymbolsFiltered(symbolID string, exclude map[string]bool) ([]Symbol, error) {
	return ix.referencedSymbolsCore(symbolID, exclude)
}

// DirectReferences returns ONLY symbolID's own depth-1 references
// (referencedSymbolsIn's own raw result) -- no depth-2 extension, no
// FuncArgReferences. For a caller (drift's own check-time bridge
// exclusion, G54) that needs to know which of a bridge's OWN
// references would already be covered by whoever directly implements
// that bridge, without pulling in that bridge's own depth-2 (which
// would over-reach past what the bridge's own owner actually tracks).
func (ix *Index) DirectReferences(symbolID string) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	_, f, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, err
	}
	return ix.referencedSymbolsIn(sym, symbolID, fd.Body, importedPackageNames(f)), nil
}

func (ix *Index) referencedSymbolsCore(symbolID string, exclude map[string]bool) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	_, f, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, err
	}
	level1 := ix.referencedSymbolsIn(sym, symbolID, fd.Body, importedPackageNames(f))
	extended := ix.extendOneLevelDeeper(symbolID, level1, exclude)
	if sym.Kind == KindFunc {
		// FuncArgReferences' own reverse direction -- a same-package
		// caller passing symbolID a named function as a value -- only
		// makes sense for the whole symbol, never a narrower sub_field/
		// sub_stmts anchor (which calls symbolID, not which caller feeds
		// it, has no narrower meaning), so this is added here only, not
		// in ReferencedSymbolsInRange/InField below.
		if callerArgs, err := ix.FuncArgReferences(symbolID); err == nil {
			extended = mergeSymbolSets(symbolID, extended, callerArgs)
		}
	}
	return extended, nil
}

// mergeSymbolSets unions every one of sets into one, deduplicated by
// ID and sorted, excluding rootID even if one of the sets names it
// (the same self-reference exclusion referencedSymbolsIn and
// extendOneLevelDeeper already make).
func mergeSymbolSets(rootID string, sets ...[]Symbol) []Symbol {
	seen := map[string]bool{rootID: true}
	var out []Symbol
	for _, set := range sets {
		for _, s := range set {
			if !seen[s.ID] {
				seen[s.ID] = true
				out = append(out, s)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// extendOneLevelDeeper adds, to level1, every symbol each one of
// level1's own func/method members itself references one further
// level -- its own WHOLE body, via the raw one-level matcher
// (referencedSymbolsIn) directly, never through ReferencedSymbols
// itself, which would recursively re-expand its own result one more
// level every time and never terminate on a cyclic call graph. Always
// exactly depth 2 from rootID, regardless of how deep level1's own
// members' call graphs actually go. rootID is excluded from the
// result even if a depth-2 path cycles back to it (B calling back
// into A), the same self-reference exclusion referencedSymbolsIn
// already makes for its own direct argument. A level-1 bridge whose
// ID is in exclude (nil is fine -- a plain map lookup on it is just
// always false) is never expanded through at all; the bridge symbol
// itself is still included as an ordinary level-1 reference.
func (ix *Index) extendOneLevelDeeper(rootID string, level1 []Symbol, exclude map[string]bool) []Symbol {
	seen := map[string]bool{rootID: true}
	var out []Symbol
	add := func(s Symbol) {
		if !seen[s.ID] {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	for _, s := range level1 {
		add(s)
	}
	for _, s := range level1 {
		if s.Kind != KindFunc && s.Kind != KindMethod {
			continue
		}
		if exclude[s.ID] {
			continue
		}
		_, f, fd, err := ix.parseSymbolFuncDecl(s.ID)
		if err != nil {
			continue
		}
		for _, d := range ix.referencedSymbolsIn(&s, s.ID, fd.Body, importedPackageNames(f)) {
			add(d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ReferencedSymbolsInRange is ReferencedSymbols scoped to just
// symbolID's stmtStart..stmtEnd'th statements (the same range
// sub_stmts addresses), plus any later plain assignment elsewhere in
// the function to a field the selected statements themselves set
// (the same two places FingerprintRange hashes together), plus any
// sibling statement correlated through a shared local identifier
// used as one of the selected statements' own CALL arguments
// (callArgCorrelatedStmtsFor, G67 -- gin's own tenth round, D1: a limit
// check guarding the anchor's own call, sharing its own local
// variable, referencing a package-level const the anchor's own
// statement never mentions at all) -- instead of the whole function
// body, so two requirements linked to different, UNCORRELATED
// statements of the same function never share a reference that
// neither one's own statements actually name. Found necessary by a
// real field-testing round: a package-level constant referenced
// anywhere in a function's body was being attached to every
// requirement linked to any part of that function, including ones
// narrowed to a statement or field that never touched it, defeating
// the whole point of narrowing in the first place.
func (ix *Index) ReferencedSymbolsInRange(symbolID string, stmtStart, stmtEnd int) ([]Symbol, error) {
	return ix.referencedSymbolsInRangeCore(symbolID, stmtStart, stmtEnd, nil)
}

// ReferencedSymbolsInRangeFiltered is ReferencedSymbolsInRange with
// ReferencedSymbolsFiltered's own bridge-exclusion for depth-2
// expansion -- see its doc comment for why.
func (ix *Index) ReferencedSymbolsInRangeFiltered(symbolID string, stmtStart, stmtEnd int, exclude map[string]bool) ([]Symbol, error) {
	return ix.referencedSymbolsInRangeCore(symbolID, stmtStart, stmtEnd, exclude)
}

func (ix *Index) referencedSymbolsInRangeCore(symbolID string, stmtStart, stmtEnd int, exclude map[string]bool) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	_, f, fd, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return nil, err
	}
	all := append(append([]ast.Stmt{}, stmts...), overrideStmtsFor(fd, stmts)...)
	all = append(all, callArgCorrelatedStmtsFor(fd, stmts)...)
	level1 := ix.referencedSymbolsIn(sym, symbolID, &ast.BlockStmt{List: all}, importedPackageNames(f))
	return ix.extendOneLevelDeeper(symbolID, level1, exclude), nil
}

// ReferencedSymbolsInField is ReferencedSymbols scoped to field's own
// value expression within symbolID, plus any later plain assignment
// to that same field name elsewhere in the function (the same two
// places FingerprintField hashes together), plus any sibling
// override statement on the same receiver variable
// (siblingOverrideAssigns, G68 -- gin's own tenth round, FR-9) -- the same
// reasoning as ReferencedSymbolsInRange, for the narrower field
// anchor.
func (ix *Index) ReferencedSymbolsInField(symbolID, field string) ([]Symbol, error) {
	return ix.referencedSymbolsInFieldCore(symbolID, field, nil)
}

// ReferencedSymbolsInFieldFiltered is ReferencedSymbolsInField with
// ReferencedSymbolsFiltered's own bridge-exclusion for depth-2
// expansion -- see its doc comment for why.
func (ix *Index) ReferencedSymbolsInFieldFiltered(symbolID, field string, exclude map[string]bool) ([]Symbol, error) {
	return ix.referencedSymbolsInFieldCore(symbolID, field, exclude)
}

func (ix *Index) referencedSymbolsInFieldCore(symbolID, field string, exclude map[string]bool) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	_, f, fd, kv, err := ix.selectField(symbolID, field)
	if err != nil {
		return nil, err
	}
	var exprs []ast.Expr
	if kv != nil {
		exprs = append(exprs, kv.Value)
	}
	exprs = append(exprs, fieldOverrideExprs(fd, field)...)
	stmts := make([]ast.Stmt, len(exprs))
	for i, e := range exprs {
		stmts[i] = &ast.ExprStmt{X: e}
	}
	// Sibling override statements on the SAME receiver variable as
	// field's own override (siblingOverrideAssigns) -- gin's own
	// tenth round, FR-9: a `param.StatusCode = c.Writer.Status()`
	// override, sharing `param` with field's own `param.Path = path`
	// override, references something sub_field's own narrow anchor on
	// "Path" alone would otherwise never see. Only engages when field
	// is itself override-set at all; a pure struct-literal key has no
	// receiver to correlate through (see that function's own doc
	// comment), so the long-standing sibling-literal-key guarantee
	// below is unaffected.
	for _, as := range siblingOverrideAssigns(fd, field) {
		stmts = append(stmts, as)
	}
	level1 := ix.referencedSymbolsIn(sym, symbolID, &ast.BlockStmt{List: stmts}, importedPackageNames(f))
	return ix.extendOneLevelDeeper(symbolID, level1, exclude), nil
}

// referencedSymbolsIn is ReferencedSymbols' own matching logic,
// scoped to scanRoot rather than always the whole symbol's body --
// shared by ReferencedSymbols and its two narrower variants above.
// pkgPaths maps each name scanRoot's own file imports into scope to
// that import's full path (importedPackageNames).
func (ix *Index) referencedSymbolsIn(sym *Symbol, symbolID string, scanRoot ast.Node, pkgPaths map[string]string) []Symbol {
	// skip marks every *ast.Ident that is a selected member's name
	// (the Sel in x.Name) or a struct literal's field key (the Key in
	// a KeyValueExpr) -- neither is EVER a bare-identifier reference
	// to one of this package's own top-level declarations, even when
	// it happens to share a name with one. Without this, ast.Inspect's
	// generic traversal visits both the same way it visits a genuine
	// bare reference, which produced a real false match found against
	// a real repo: log.New, the standard library call, matched an
	// unrelated New in the symbol's own package purely by name.
	skip := map[*ast.Ident]bool{}
	var selectorNames []string
	var crossPkgRefs []Symbol
	ast.Inspect(scanRoot, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			skip[node.Sel] = true
			if x, ok := node.X.(*ast.Ident); ok {
				if path, ok := pkgPaths[x.Name]; ok {
					// pkg.Name: a cross-package reference to pkg's
					// own exported const/var/func, resolved by exact
					// import-path + name match -- a precise 1:1
					// lookup, not a fuzzy scorer, so this needs no
					// go/types to stay safe: an unrelated stdlib or
					// third-party call (http.Error) is never even in
					// ix (only this repository's own packages are
					// indexed at all), so it can never match by
					// accident. Found necessary by a real field-
					// testing case: an interface-typed package-level
					// var in a different (but same-repository)
					// package swapped for a different implementation
					// was invisible to anything that only ever looked
					// at the current package.
					if other, ok := ix.byID[path+"."+node.Sel.Name]; ok {
						switch other.Kind {
						case KindConst, KindVar, KindFunc:
							crossPkgRefs = append(crossPkgRefs, *other)
						}
					}
					return true // external-package access either way, never a same-package method reference
				}
			}
			selectorNames = append(selectorNames, node.Sel.Name)
		case *ast.KeyValueExpr:
			if id, ok := node.Key.(*ast.Ident); ok {
				skip[id] = true
			}
		}
		return true
	})

	seen := map[string]bool{}
	var refs []Symbol
	ast.Inspect(scanRoot, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || skip[id] {
			return true
		}
		candidate := sym.Package + "." + id.Name
		if candidate == symbolID || seen[candidate] {
			return true
		}
		other, ok := ix.byID[candidate]
		if !ok {
			return true
		}
		switch other.Kind {
		case KindConst, KindVar, KindFunc:
			seen[candidate] = true
			refs = append(refs, *other)
		}
		return true
	})

	for _, name := range selectorNames {
		for _, m := range ix.methodsByName[sym.Package+"#"+name] {
			if m.ID == symbolID || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			refs = append(refs, *m)
		}
	}

	for _, other := range crossPkgRefs {
		if other.ID == symbolID || seen[other.ID] {
			continue
		}
		seen[other.ID] = true
		refs = append(refs, other)
	}

	sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
	return refs
}

// importedPackageNames maps every name f's own file brings into scope
// through an import to that import's full path: an explicit alias,
// or (for a plain import) the import path's own last segment, the
// ordinary Go convention for a package's name when nothing says
// otherwise -- the name itself is a heuristic, not a resolved package
// name (the same spirit as everything else this project does without
// go/types), but the path is exact, read straight from the import
// spec, which is what makes resolving a cross-package `pkg.Name`
// reference by path+name a precise lookup rather than a guess. A
// blank (_) or dot (.) import contributes no name (a dot import's own
// exports are bare identifiers already handled elsewhere, never a
// selector at all).
func importedPackageNames(f *ast.File) map[string]string {
	paths := map[string]string{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name != "_" && imp.Name.Name != "." {
				paths[imp.Name.Name] = p
			}
			continue
		}
		name := p
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		paths[name] = p
	}
	return paths
}
