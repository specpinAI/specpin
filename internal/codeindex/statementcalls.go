package codeindex

import "go/ast"

// StatementCallNames returns, for every one of symbolID's own
// top-level statements that is (or whose single expression/return/
// assignment value is) a call, that call's own bare callee name
// mapped to the statement's 1-indexed position -- but only when that
// name appears on exactly one statement; a name two different
// statements both use is ambiguous and excluded entirely, never a
// guess at which one is meant.
//
// For link validation's own whole-symbol auto-narrowing (the same
// unambiguous-match-only rule bestMatchingName already uses for
// sub_field): when a requirement's own text unambiguously names
// exactly one such call (gin's own Default calling engine.Use(...),
// the "default middleware" requirement naming "Use"), a whole-symbol
// link narrows to just that one statement instead of the entire
// function -- a real field-testing find: a whole-function link on a
// constructor like New or Default flagged on any edit to it, not just
// the one statement the requirement actually concerns.
func (ix *Index) StatementCallNames(symbolID string) (map[string]int, error) {
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, err
	}
	positions := map[string][]int{}
	for i, stmt := range fd.Body.List {
		if name := callNameIn(stmt); name != "" {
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

// callNameIn returns stmt's own call's bare callee name -- a bare
// `Name(...)` or `recv.Name(...)` as the whole statement, as a
// function's return value, or as a plain assignment's right-hand
// side -- "" for anything else.
func callNameIn(stmt ast.Stmt) string {
	var call *ast.CallExpr
	switch s := stmt.(type) {
	case *ast.ExprStmt:
		call, _ = s.X.(*ast.CallExpr)
	case *ast.ReturnStmt:
		if len(s.Results) == 1 {
			call, _ = s.Results[0].(*ast.CallExpr)
		}
	case *ast.AssignStmt:
		if len(s.Rhs) == 1 {
			call, _ = s.Rhs[0].(*ast.CallExpr)
		}
	}
	if call == nil {
		return ""
	}
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}
