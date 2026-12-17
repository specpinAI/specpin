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
// throughout and so never resolves recv's actual type) -- one level
// only: it never looks at what those symbols themselves reference.
// Only meaningful for a func or method; returns an error for any
// other Kind, the same restriction selectStmts already has.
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

// ReferencedSymbolsInRange is ReferencedSymbols scoped to just
// symbolID's stmtStart..stmtEnd'th statements (the same range
// sub_stmts addresses), plus any later plain assignment elsewhere in
// the function to a field the selected statements themselves set
// (the same two places FingerprintRange hashes together), instead of
// the whole function body -- so two requirements linked to different
// statements of the same function never share a reference that
// neither one's own statements actually name. Found necessary by a
// real field-testing round: a package-level constant referenced
// anywhere in a function's body was being attached to every
// requirement linked to any part of that function, including ones
// narrowed to a statement or field that never touched it, defeating
// the whole point of narrowing in the first place.
func (ix *Index) ReferencedSymbolsInRange(symbolID string, stmtStart, stmtEnd int) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	_, f, fd, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return nil, err
	}
	all := append(append([]ast.Stmt{}, stmts...), overrideStmtsFor(fd, stmts)...)
	return ix.referencedSymbolsIn(sym, symbolID, &ast.BlockStmt{List: all}, importedPackageNames(f)), nil
}

// ReferencedSymbolsInField is ReferencedSymbols scoped to field's own
// value expression within symbolID, plus any later plain assignment
// to that same field name elsewhere in the function (the same two
// places FingerprintField hashes together) -- the same reasoning as
// ReferencedSymbolsInRange, for the narrower field anchor.
func (ix *Index) ReferencedSymbolsInField(symbolID, field string) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	_, f, fd, kv, err := ix.selectField(symbolID, field)
	if err != nil {
		return nil, err
	}
	exprs := append([]ast.Expr{kv.Value}, fieldOverrideExprs(fd, field)...)
	stmts := make([]ast.Stmt, len(exprs))
	for i, e := range exprs {
		stmts[i] = &ast.ExprStmt{X: e}
	}
	return ix.referencedSymbolsIn(sym, symbolID, &ast.BlockStmt{List: stmts}, importedPackageNames(f)), nil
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
