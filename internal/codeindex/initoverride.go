package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strings"
)

// initOverrideAssign pairs one assignment to a var found inside a
// same-package init() function with the fset it was parsed with (so
// a caller can resolve its current line range) and the file it came
// from -- the file it is in is not necessarily varID's own file, so
// callers need it explicitly.
type initOverrideAssign struct {
	file string
	fset *token.FileSet
	stmt *ast.AssignStmt
	expr ast.Expr
}

// initOverrideAssigns is FingerprintInitOverrides/InitOverrideSource/
// InitOverrideLines's shared scan: every assignment to varID found
// inside a same-package init() function, in file-then-source order --
// files scanned directly rather than through the usual symbol-ID
// lookup, since Go allows any number of init() functions per package
// (even per file) and they all share the identical generated ID.
//
// The candidate file set is every file in varID's own directory, read
// straight from ix.files, not every file that happens to have a
// surviving entry in ix.Symbols. A real field-testing regression found
// the difference: a file holding nothing but one init() (no other
// declaration) has no symbol of its own once G26/G27's duplicate-ID
// dedup collapses every init() in a package down to one entry under
// the shared "pkg.init" ID -- so the file silently dropped out of the
// old ix.Symbols-derived list, and an init()-only file's own
// assignments went unseen. A Go package is exactly one directory
// (ignoring a same-directory external test package, which cannot
// write to a bare identifier in the main package anyway, so including
// its files here is harmless, never a false match), so matching by
// directory is exact, not a heuristic.
//
// Only meaningful for a var (a const cannot be reassigned at all);
// returns an error for any other Kind, the same restriction
// selectStmts already has for sub-ranges.
func (ix *Index) initOverrideAssigns(varID string) ([]initOverrideAssign, error) {
	sym, ok := ix.byID[varID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", varID)
	}
	if sym.Kind != KindVar {
		return nil, fmt.Errorf("%s is a %s, not a var; only a var can be overridden by init()", varID, sym.Kind)
	}
	name := symbolName(varID)

	dir := path.Dir(sym.File)
	if dir == "." {
		dir = ""
	}
	var files []string
	for f := range ix.files {
		fdir := path.Dir(f)
		if fdir == "." {
			fdir = ""
		}
		if fdir == dir && strings.HasSuffix(f, ".go") {
			files = append(files, f)
		}
	}
	sort.Strings(files) // deterministic regardless of ix.files' own map order

	var out []initOverrideAssign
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
					if id, ok := lhs.(*ast.Ident); ok && id.Name == name && i < len(as.Rhs) {
						out = append(out, initOverrideAssign{file: file, fset: fset, stmt: as, expr: as.Rhs[i]})
					}
				}
				return true
			})
		}
	}
	return out, nil
}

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
func (ix *Index) FingerprintInitOverrides(varID string) (string, error) {
	// G61: finalize precomputes this for every var, once, up front --
	// a real field-testing find showed this re-scanning and
	// re-parsing every file in varID's own package from scratch on
	// EVERY call (initOverrideAssigns, below) cost roughly 40% of a
	// real repo's own `specpin verify` time once ReferenceFingerprint
	// (G59) started calling it for every referenced var on every
	// check, even when nothing about that var had changed. The `ok`
	// check (not a bare map read) distinguishes "cached, no override"
	// (present, "") from "never cached at all" (varID is not a var,
	// or finalize's own precompute pass errored on it) -- only the
	// latter falls through to the real scan below.
	if fp, ok := ix.initOverrideFP[varID]; ok {
		return fp, nil
	}
	assigns, err := ix.initOverrideAssigns(varID)
	if err != nil {
		return "", err
	}
	if len(assigns) == 0 {
		return "", nil
	}
	stmts := make([]ast.Stmt, len(assigns))
	for i, a := range assigns {
		stmts[i] = &ast.ExprStmt{X: a.expr}
	}
	return fingerprint(&ast.BlockStmt{List: stmts}), nil
}

// InitOverrideSource returns the exact current source text of every
// assignment FingerprintInitOverrides folds in (the whole "name =
// value" statement, not just the value half), one per line -- for a
// presentation layer (explain's own NEW CODE block) to show what
// actually drifted when varID's own declaration text did not change
// at all.
func (ix *Index) InitOverrideSource(varID string) (string, error) {
	assigns, err := ix.initOverrideAssigns(varID)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, a := range assigns {
		if s := ix.sourceSpan(a.file, a.fset, a.stmt.Pos(), a.stmt.End()); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n"), nil
}

// InitOverrideLines returns the file and line range of each such
// assignment -- for blame to attribute drift to where the real edit
// is, not varID's own unchanged declaration, and possibly in a
// different file than varID's own.
func (ix *Index) InitOverrideLines(varID string) ([]OverrideLocation, error) {
	assigns, err := ix.initOverrideAssigns(varID)
	if err != nil {
		return nil, err
	}
	var out []OverrideLocation
	for _, a := range assigns {
		out = append(out, OverrideLocation{File: a.file, Lines: [2]int{a.fset.Position(a.stmt.Pos()).Line, a.fset.Position(a.stmt.End()).Line}})
	}
	return out, nil
}
