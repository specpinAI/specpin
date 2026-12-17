package codeindex

import "go/ast"

// WrapperTarget reports whether symbolID's own current body consists
// of exactly one statement that calls another same-package func or
// method -- directly (a bare `Helper()`) or as a return value
// (`return Helper()`) -- and if so, that callee's own symbol ID.
// Matched by bare name only (a plain identifier for a func, or a
// selector's method name against same-package methods, the same
// resolution ReferencedSymbols itself uses, ambiguous between two
// same-named methods treated as no match at all, never a guess); this
// project avoids go/types throughout, so a method call never resolves
// the receiver's actual type.
//
// A real field-testing case: a linked function renamed into a thin
// wrapper, with its real logic moved verbatim into a brand new
// function the wrapper now calls, should read as "moved" to that new
// function (the same as when a symbol's own ID disappears entirely),
// not "changed" with no visible content change behind it --
// `--explain` already judges this correctly ("still_matches"); only
// detection's own state needed to catch up. Only ever used from
// drift's own checkSymbol, when nothing narrower (sub_field/
// sub_stmts) is in play: a wrapper is a whole-symbol question, not a
// question about one field or one statement range.
func (ix *Index) WrapperTarget(symbolID string) (string, bool) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return "", false
	}
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil || len(fd.Body.List) != 1 {
		return "", false
	}

	var call *ast.CallExpr
	switch s := fd.Body.List[0].(type) {
	case *ast.ReturnStmt:
		if len(s.Results) == 1 {
			call, _ = s.Results[0].(*ast.CallExpr)
		}
	case *ast.ExprStmt:
		call, _ = s.X.(*ast.CallExpr)
	}
	if call == nil {
		return "", false
	}

	switch fn := call.Fun.(type) {
	case *ast.Ident:
		id := sym.Package + "." + fn.Name
		if id == symbolID {
			return "", false // a direct self-call is not a wrapper for anything else
		}
		if _, ok := ix.byID[id]; ok {
			return id, true
		}
	case *ast.SelectorExpr:
		if matches := ix.methodsByName[sym.Package+"#"+fn.Sel.Name]; len(matches) == 1 && matches[0].ID != symbolID {
			return matches[0].ID, true
		}
	}
	return "", false
}
