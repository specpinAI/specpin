package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
)

// FingerprintInitOverrides returns a fingerprint combining every
// init() function's own assignment(s) to varID, anywhere in varID's
// own package (across every file in it, not just the one varID is
// declared in), in file-then-source order -- "" (never an error, the
// ordinary case) when nothing writes to it this way.
//
// Only init() is tracked, deliberately: Go runs every init() function
// in a package before anything else, unconditionally, so a linked
// var's own declared initializer is not actually its effective
// starting value if some init() overwrites it -- a real gap a field-
// test round found (a 404 handler's body var, declared once, quietly
// rewritten by an init() in a different file added later). Tracking
// every function that might ever write to the var, not just init(),
// would be unbounded and noisy (an ordinary setter is not drift);
// init() is a narrow, well-defined, always-executed special case,
// the same spirit as everything else this package resolves by name
// rather than by full data-flow or go/types.
//
// Only meaningful for a var (a const cannot be reassigned at all);
// returns an error for any other Kind, the same restriction
// selectStmts already has for sub-ranges.
func (ix *Index) FingerprintInitOverrides(varID string) (string, error) {
	sym, ok := ix.byID[varID]
	if !ok {
		return "", fmt.Errorf("no such symbol: %q", varID)
	}
	if sym.Kind != KindVar {
		return "", fmt.Errorf("%s is a %s, not a var; only a var can be overridden by init()", varID, sym.Kind)
	}
	name := symbolName(varID)

	var files []string
	seen := map[string]bool{}
	for _, s := range ix.Symbols {
		if s.Package == sym.Package && !seen[s.File] {
			seen[s.File] = true
			files = append(files, s.File)
		}
	}
	sort.Strings(files) // deterministic regardless of ix.Symbols' own (ID-sorted) order

	var exprs []ast.Expr
	for _, file := range files {
		data, ok := ix.files[file]
		if !ok {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, data, parser.SkipObjectResolution)
		if err != nil {
			continue // best-effort: a file that fails to parse here is already reported elsewhere
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || fd.Name.Name != "init" || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				as, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for i, lhs := range as.Lhs {
					id, ok := lhs.(*ast.Ident)
					if ok && id.Name == name && i < len(as.Rhs) {
						exprs = append(exprs, as.Rhs[i])
					}
				}
				return true
			})
		}
	}

	if len(exprs) == 0 {
		return "", nil
	}
	stmts := make([]ast.Stmt, len(exprs))
	for i, e := range exprs {
		stmts[i] = &ast.ExprStmt{X: e}
	}
	return fingerprint(&ast.BlockStmt{List: stmts}), nil
}
