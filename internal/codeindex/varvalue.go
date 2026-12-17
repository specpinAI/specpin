package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
)

// findVarValue re-parses varID's own file and returns the fset, the
// file (for importedPackageNames) and varID's own initializer
// expression.
func (ix *Index) findVarValue(varID string) (*token.FileSet, *ast.File, ast.Expr, error) {
	sym, ok := ix.byID[varID]
	if !ok {
		return nil, nil, nil, fmt.Errorf("no such symbol: %q", varID)
	}
	if sym.Kind != KindVar {
		return nil, nil, nil, fmt.Errorf("%s is a %s, not a var", varID, sym.Kind)
	}
	data, ok := ix.files[sym.File]
	if !ok {
		return nil, nil, nil, fmt.Errorf("%s: no source held for %s", varID, sym.File)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, sym.File, data, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", varID, err)
	}
	name := symbolName(varID)
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, n := range vs.Names {
				if n.Name == name && i < len(vs.Values) {
					return fset, f, vs.Values[i], nil
				}
			}
		}
	}
	return nil, nil, nil, fmt.Errorf("%s: could not re-locate this var's own value", varID)
}

// valueTypeName reports the type name e (a var's own initializer)
// constructs, if it is a composite literal (directly, or through one
// leading "&") with an explicit named type -- e.g. "laxJSONBinding"
// for `laxJSONBinding{}` or `&laxJSONBinding{}`, resolved against
// pkgPaths for a package-qualified literal (`otherpkg.Type{}`).
// Returns ok=false for anything else (a bare identifier, a function
// call, a map/slice/array literal, an elided-type literal) -- never a
// guess at a type this project cannot actually name.
func valueTypeName(e ast.Expr, pkgPaths map[string]string, ownPackage string) (importPath, name string, ok bool) {
	if u, isUnary := e.(*ast.UnaryExpr); isUnary && u.Op == token.AND {
		e = u.X
	}
	cl, isLit := e.(*ast.CompositeLit)
	if !isLit {
		return "", "", false
	}
	switch t := cl.Type.(type) {
	case *ast.Ident:
		return ownPackage, t.Name, true
	case *ast.SelectorExpr:
		if x, isIdent := t.X.(*ast.Ident); isIdent {
			if path, found := pkgPaths[x.Name]; found {
				return path, t.Sel.Name, true
			}
		}
	}
	return "", "", false
}

// ValueTypeMethods returns, sorted by ID, every method declared on
// the named type varID's own current value constructs --
// ValueTypeMethods("gin.JSON") for `var JSON BindingBody =
// laxJSONBinding{}` returns laxJSONBinding's own methods (Bind,
// Name, ...). For a presentation layer (explain's own NEW CODE
// block): a real field-testing gap found that showing only an
// interface-typed var's new one-line construction
// ("JSON = laxJSONBinding{}") names a type without showing any of
// what it actually does, leaving an agent unable to judge whether the
// swap changes behavior -- explain stayed "unsure" even though
// detection (ChangedRefs) already flagged the var as changed.
//
// Returns nil, no error, when the value is not a composite literal
// with an explicit named type (a bare identifier, a function call, an
// elided-type literal) -- nothing to resolve, not a failure -- or when
// the named type has no methods at all.
func (ix *Index) ValueTypeMethods(varID string) ([]Symbol, error) {
	sym, ok := ix.byID[varID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", varID)
	}
	_, f, val, err := ix.findVarValue(varID)
	if err != nil {
		return nil, err
	}
	path, typeName, ok := valueTypeName(val, importedPackageNames(f), sym.Package)
	if !ok {
		return nil, nil
	}
	prefix := path + "." + typeName + "."
	var methods []Symbol
	for _, s := range ix.Symbols {
		if s.Kind == KindMethod && strings.HasPrefix(s.ID, prefix) {
			methods = append(methods, s)
		}
	}
	sort.Slice(methods, func(i, j int) bool { return methods[i].ID < methods[j].ID })
	return methods, nil
}
