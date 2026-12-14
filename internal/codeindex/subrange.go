package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// FingerprintRange returns a fingerprint for the whole top-level
// statements of symbolID's body falling within relStart..relEnd
// (1-indexed, inclusive, relative to the symbol's own current
// StartLine -- so moving the symbol elsewhere in the file, or to a
// different file, does not itself invalidate the range, the same
// reason a whole symbol's own fingerprint hashes content rather than
// position). Uses the same position/comment-stripped hashing as a
// whole symbol's fingerprint, so a reformat or a comment edit inside
// the range does not change the result.
//
// Only funcs and methods have sub-ranges worth naming (a const/var/type
// declaration is already small); statements must come directly from the
// body, not from inside a nested if/for/switch -- a known v1 limit, not
// solved here. Errors (never a guess): symbolID is not a func/method;
// the range falls outside the symbol's own current body; the range
// selects zero statements; the range cuts through the middle of a
// statement without fully containing it.
func (ix *Index) FingerprintRange(symbolID string, relStart, relEnd int) (string, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return "", fmt.Errorf("no such symbol: %q", symbolID)
	}
	if sym.Kind != KindFunc && sym.Kind != KindMethod {
		return "", fmt.Errorf("%s is a %s, not a func or method; only a func or method can have a sub-range", symbolID, sym.Kind)
	}
	if relStart < 1 || relEnd < relStart {
		return "", fmt.Errorf("%s: invalid range %d-%d (relative lines are 1-indexed, start <= end)", symbolID, relStart, relEnd)
	}

	data, ok := ix.files[sym.File]
	if !ok {
		return "", fmt.Errorf("%s: no source held for %s", symbolID, sym.File)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, sym.File, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return "", fmt.Errorf("%s: %w", symbolID, err)
	}

	fd := findFuncDecl(f, sym.Package, symbolID)
	if fd == nil || fd.Body == nil {
		return "", fmt.Errorf("%s: could not re-locate this symbol's body", symbolID)
	}

	span := sym.EndLine - sym.StartLine + 1
	if relEnd > span {
		return "", fmt.Errorf("%s: range %d-%d is beyond this symbol's own %d lines", symbolID, relStart, relEnd, span)
	}
	absStart := sym.StartLine + relStart - 1
	absEnd := sym.StartLine + relEnd - 1

	var selected []ast.Stmt
	for _, stmt := range fd.Body.List {
		stmtStart := fset.Position(stmt.Pos()).Line
		stmtEnd := fset.Position(stmt.End()).Line
		switch {
		case stmtEnd < absStart || stmtStart > absEnd:
			continue // fully outside the range
		case stmtStart >= absStart && stmtEnd <= absEnd:
			selected = append(selected, stmt)
		default:
			return "", fmt.Errorf("%s: range %d-%d cuts through a statement at lines %d-%d; narrow or widen the range to cover whole statements",
				symbolID, relStart, relEnd, stmtStart-sym.StartLine+1, stmtEnd-sym.StartLine+1)
		}
	}
	if len(selected) == 0 {
		return "", fmt.Errorf("%s: range %d-%d selects no statement", symbolID, relStart, relEnd)
	}

	return fingerprint(&ast.BlockStmt{List: selected}), nil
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
