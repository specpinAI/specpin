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

	// pkgNames collects every package name this file's own imports
	// bring into scope -- a selector's base matching one of these
	// (http.Error, log.New) is a call into that external package, not
	// a local receiver, and must never be treated as a same-package
	// method reference. Without this, a common method name (String,
	// Close, Error -- the exact kind of name Go's own stdlib
	// interfaces encourage) would collide with an unrelated import,
	// the same shape of false match `log.New` produced for the
	// bare-identifier case below before that was excluded (G11).
	pkgNames := importedPackageNames(f)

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
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			skip[node.Sel] = true
			if x, ok := node.X.(*ast.Ident); ok && pkgNames[x.Name] {
				return true // an external package-qualified access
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

	for _, name := range selectorNames {
		for _, m := range ix.methodsByName[sym.Package+"#"+name] {
			if m.ID == symbolID || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			refs = append(refs, *m)
		}
	}

	sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
	return refs, nil
}

// importedPackageNames returns every name f brings into scope through
// an import: an explicit alias, or (for a plain import) the import
// path's own last segment, the ordinary Go convention for a
// package's name when nothing says otherwise -- a heuristic, not a
// resolved package name, the same spirit as everything else this
// project does without go/types. A blank (_) or dot (.) import
// contributes no name (a dot import's own exports are bare
// identifiers already handled elsewhere, never a selector at all).
func importedPackageNames(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, imp := range f.Imports {
		if imp.Name != nil {
			if imp.Name.Name != "_" && imp.Name.Name != "." {
				names[imp.Name.Name] = true
			}
			continue
		}
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if i := strings.LastIndexByte(p, '/'); i >= 0 {
			p = p[i+1:]
		}
		names[p] = true
	}
	return names
}
