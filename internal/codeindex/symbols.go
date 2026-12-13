package codeindex

import (
	"go/ast"
	"go/printer"
	"go/token"
	"strings"
)

// funcSymbolID returns fd's symbol ID and kind, or ("", "") for a
// receiver SpecPin cannot name (an unexported, unnamed, or otherwise
// unusual receiver type -- rare enough in practice to skip rather than
// guess at).
func funcSymbolID(importPath string, fd *ast.FuncDecl) (string, Kind) {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return importPath + "." + fd.Name.Name, KindFunc
	}
	recv := receiverTypeName(fd.Recv.List[0].Type)
	if recv == "" {
		return "", ""
	}
	return importPath + "." + recv + "." + fd.Name.Name, KindMethod
}

// receiverTypeName unwraps a pointer and any generic type arguments to
// find the receiver's bare type name, written without a leading "*" per
// the symbol ID format.
func receiverTypeName(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		default:
			return ""
		}
	}
}

// docOf returns a spec's own doc comment, or -- since a single
// (ungrouped) declaration's comment attaches to the surrounding GenDecl,
// not the one spec inside it, and a grouped declaration's leading
// comment does too when no individual line has its own -- its
// surrounding GenDecl's doc comment instead.
func docOf(specDoc, declDoc *ast.CommentGroup) *ast.CommentGroup {
	if specDoc != nil {
		return specDoc
	}
	return declDoc
}

func firstDocLine(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	text := strings.TrimSpace(cg.Text())
	if text == "" {
		return ""
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return text
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// printNode prints n (after stripping its positions and comments, so the
// result never depends on either) with go/printer.
func printNode(n ast.Node) string {
	clean := stripNode(n)
	var buf strings.Builder
	fset := token.NewFileSet()
	_ = printer.Fprint(&buf, fset, clean)
	return buf.String()
}

// funcSignature is fd's signature alone, with no body and no doc comment.
func funcSignature(fd *ast.FuncDecl) string {
	cp := &ast.FuncDecl{Recv: fd.Recv, Name: fd.Name, Type: fd.Type}
	return truncate(strings.TrimSpace(printNode(cp)), 200)
}

// typeSignature is ts's header: its name, type parameters and type, with
// no doc comment.
func typeSignature(ts *ast.TypeSpec) string {
	cp := &ast.TypeSpec{Name: ts.Name, TypeParams: ts.TypeParams, Type: ts.Type, Assign: ts.Assign}
	return truncate("type "+strings.TrimSpace(printNode(cp)), 200)
}
