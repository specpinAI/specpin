package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// parseSymbolFuncDecl re-parses symbolID's own file (fresh, with
// comments and without the legacy object-resolution pass that can
// introduce AST cycles) and returns the whole file along with its
// *ast.FuncDecl -- shared by selectStmts, selectField and
// ReferencedSymbols. Only funcs and methods have anything to narrow
// into or reference from (a const/var/type declaration is already
// small). Errors (never a guess): symbolID is not a func/method, its
// file's source is not held, it fails to parse, or its body cannot be
// re-located.
func (ix *Index) parseSymbolFuncDecl(symbolID string) (*token.FileSet, *ast.File, *ast.FuncDecl, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, nil, nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	if sym.Kind != KindFunc && sym.Kind != KindMethod {
		return nil, nil, nil, fmt.Errorf("%s is a %s, not a func or method; only a func or method can have a sub-range", symbolID, sym.Kind)
	}

	data, ok := ix.files[sym.File]
	if !ok {
		return nil, nil, nil, fmt.Errorf("%s: no source held for %s", symbolID, sym.File)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, sym.File, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", symbolID, err)
	}

	fd := findFuncDecl(f, sym.Package, symbolID)
	if fd == nil || fd.Body == nil {
		return nil, nil, nil, fmt.Errorf("%s: could not re-locate this symbol's body", symbolID)
	}
	return fset, f, fd, nil
}

// selectStmts re-parses symbolID's own file and returns the fset it was
// parsed with and its stmtStart..stmtEnd'th top-level statements
// (1-indexed, inclusive, counting only entries in the func/method
// body's own statement list -- never a nested if/for/switch, a known
// v1 limit, not solved here). Addressing by statement index rather
// than by line number means a comment, blank line, or reformat
// anywhere in the function never shifts which statements this names;
// only inserting or removing a whole statement before this range does
// -- a narrower, real limit, not eliminated here either, but a strictly
// smaller blast radius than line-based addressing had.
//
// Errors (never a guess): symbolID is not a func/method; the range is
// invalid (start < 1, or end < start); the range is beyond the body's
// own statement count.
func (ix *Index) selectStmts(symbolID string, stmtStart, stmtEnd int) (*token.FileSet, *ast.File, []ast.Stmt, error) {
	if stmtStart < 1 || stmtEnd < stmtStart {
		return nil, nil, nil, fmt.Errorf("%s: invalid statement range %d-%d (1-indexed, start <= end)", symbolID, stmtStart, stmtEnd)
	}
	fset, f, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, nil, nil, err
	}
	n := len(fd.Body.List)
	if stmtEnd > n {
		return nil, nil, nil, fmt.Errorf("%s: statement range %d-%d is beyond this symbol's own %d statements", symbolID, stmtStart, stmtEnd, n)
	}
	return fset, f, fd.Body.List[stmtStart-1 : stmtEnd], nil
}

// FingerprintRange returns a fingerprint for symbolID's stmtStart..
// stmtEnd'th top-level statements, using the same position/comment-
// stripped hashing as a whole symbol's fingerprint, so a reformat or a
// comment edit anywhere in the function does not change the result.
func (ix *Index) FingerprintRange(symbolID string, stmtStart, stmtEnd int) (string, error) {
	_, _, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return "", err
	}
	return fingerprint(&ast.BlockStmt{List: stmts}), nil
}

// SubRangeLines returns the current absolute file lines spanned by
// symbolID's stmtStart..stmtEnd'th statements -- for a presentation
// layer to show a person real file:line, not a statement index.
func (ix *Index) SubRangeLines(symbolID string, stmtStart, stmtEnd int) ([2]int, error) {
	fset, _, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return [2]int{}, err
	}
	return [2]int{fset.Position(stmts[0].Pos()).Line, fset.Position(stmts[len(stmts)-1].End()).Line}, nil
}

// SourceLines returns the exact text of file's lines from..to
// (1-indexed, inclusive), from the same bytes this Index was built
// from -- verbatim, not reprinted from an AST, so a presentation
// layer shows exactly what is in the file, comments and formatting
// included.
func (ix *Index) SourceLines(file string, from, to int) (string, error) {
	data, ok := ix.files[file]
	if !ok {
		return "", fmt.Errorf("no source held for %s", file)
	}
	lines := strings.Split(string(data), "\n")
	if from < 1 || to < from || to > len(lines) {
		return "", fmt.Errorf("%s: lines %d-%d out of range (file has %d lines)", file, from, to, len(lines))
	}
	return strings.Join(lines[from-1:to], "\n"), nil
}

// findFuncDecl returns the *ast.FuncDecl in f whose computed symbol ID
// (under importPath) matches want, or nil if none does.
func findFuncDecl(f *ast.File, importPath, want string) *ast.FuncDecl {
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if id, _ := funcSymbolID(importPath, fd); id == want {
			return fd
		}
	}
	return nil
}
