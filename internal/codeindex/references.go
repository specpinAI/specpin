package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
)

// ReferencedSymbols returns every package-level const, var or func in
// symbolID's own package that its body directly names with a bare
// identifier -- one level only: it never looks at what those symbols
// themselves reference, and never resolves a method call (that needs
// the receiver's own type, the exact weight full go/types resolution
// would add, which this project avoids throughout). Only meaningful
// for a func or method; returns an error for any other Kind, the same
// restriction selectStmts already has.
//
// There is no scope or shadowing tracking: a local variable or
// parameter that happens to share a package-level name is still
// reported as a reference, even though the body may never actually
// touch the package-level one. That can occasionally over-report (a
// false positive -- drift might name a symbol that isn't really the
// cause) but never under-reports a genuine reference, the same
// false-positive-over-false-negative tradeoff sub_stmts already makes
// for an agent's own choice of statement range.
func (ix *Index) ReferencedSymbols(symbolID string) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	if sym.Kind != KindFunc && sym.Kind != KindMethod {
		return nil, fmt.Errorf("%s is a %s, not a func or method; only a func or method can reference other symbols", symbolID, sym.Kind)
	}

	data, ok := ix.files[sym.File]
	if !ok {
		return nil, fmt.Errorf("%s: no source held for %s", symbolID, sym.File)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, sym.File, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", symbolID, err)
	}
	fd := findFuncDecl(f, sym.Package, symbolID)
	if fd == nil || fd.Body == nil {
		return nil, fmt.Errorf("%s: could not re-locate this symbol's body", symbolID)
	}

	// skip marks every *ast.Ident that is a selected member's name
	// (the Sel in x.Name) or a struct literal's field key (the Key in
	// a KeyValueExpr) -- neither is a reference to one of this
	// package's own top-level declarations, even when it happens to
	// share a name with one. Without this, ast.Inspect's generic
	// traversal visits both the same way it visits a genuine bare
	// reference, which produced a real false match found against a
	// real repo: log.New, the standard library call, matched an
	// unrelated New in the symbol's own package purely by name.
	skip := map[*ast.Ident]bool{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			skip[node.Sel] = true
		case *ast.KeyValueExpr:
			if id, ok := node.Key.(*ast.Ident); ok {
				skip[id] = true
			}
		}
		return true
	})

	seen := map[string]bool{}
	var refs []Symbol
	ast.Inspect(fd.Body, func(n ast.Node) bool {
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

	sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
	return refs, nil
}
