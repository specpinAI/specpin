package codeindex

import "go/ast"

// StatementCallNames returns, for every one of symbolID's own
// top-level statements that is (or whose single expression/return/
// assignment value is) a call, every name relevant to that call --
// its own bare callee name, plus any of its own arguments that are
// themselves a bare identifier or a nested call ("Use", "Logger" and
// "Recovery" for `engine.Use(Logger(), Recovery())`, not just "Use":
// a real field-testing find, a "default middleware" requirement
// naming the middleware functions actually passed in, not the
// `Use` call that installs them) -- each mapped to the statement's
// 1-indexed position, but only when that name appears on exactly one
// statement; a name two different statements both use is ambiguous
// and excluded entirely, never a guess at which one is meant.
//
// For link validation's own whole-symbol auto-narrowing (the same
// unambiguous-match-only rule bestMatchingName already uses for
// sub_field): when a requirement's own text unambiguously names
// exactly one such name, a whole-symbol link narrows to just that one
// statement instead of the entire function -- a real field-testing
// find: a whole-function link on a constructor like New or Default
// flagged on any edit to it, not just the one statement the
// requirement actually concerns.
func (ix *Index) StatementCallNames(symbolID string) (map[string]int, error) {
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, err
	}
	positions := map[string][]int{}
	for i, stmt := range fd.Body.List {
		for _, name := range namesIn(stmt) {
			positions[name] = append(positions[name], i+1)
		}
	}
	names := map[string]int{}
	for name, pos := range positions {
		if len(pos) == 1 {
			names[name] = pos[0]
		}
	}
	return names, nil
}

// callIn returns stmt's own call -- a bare `Name(...)` or
// `recv.Name(...)` as the whole statement, as a function's return
// value, or as a plain assignment's right-hand side -- nil for
// anything else (not a call at all). Shared by namesIn (which also
// digs into the call's own arguments) and TopLevelCallStatementCount's
// own "is this a call at all" check (G55), so both agree on exactly
// the same shape.
func callIn(stmt ast.Stmt) *ast.CallExpr {
	switch s := stmt.(type) {
	case *ast.ExprStmt:
		call, _ := s.X.(*ast.CallExpr)
		return call
	case *ast.ReturnStmt:
		if len(s.Results) == 1 {
			call, _ := s.Results[0].(*ast.CallExpr)
			return call
		}
	case *ast.AssignStmt:
		if len(s.Rhs) == 1 {
			call, _ := s.Rhs[0].(*ast.CallExpr)
			return call
		}
	}
	return nil
}

// namesIn returns every name relevant to stmt's own call (callIn) --
// its own bare callee name, plus, for each of that call's own
// arguments, a nested call's own bare callee name or a bare
// identifier argument's own name. nil for anything else (not a call
// at all).
func namesIn(stmt ast.Stmt) []string {
	call := callIn(stmt)
	if call == nil {
		return nil
	}
	var names []string
	if n := calleeName(call); n != "" {
		names = append(names, n)
	}
	for _, arg := range call.Args {
		switch a := arg.(type) {
		case *ast.CallExpr:
			if n := calleeName(a); n != "" {
				names = append(names, n)
			}
		case *ast.Ident:
			names = append(names, a.Name)
		}
	}
	return names
}

// calleeName returns call's own bare callee name -- the function name
// itself for `Name(...)`, or the method name for `recv.Name(...)` --
// "" for anything else (a call through a func value, say).
func calleeName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}
