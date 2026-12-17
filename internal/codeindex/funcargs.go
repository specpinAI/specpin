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

// FuncArgReferences returns, sorted by ID, every package-level func
// passed by bare name as an argument to any call, anywhere else in
// symbolID's own package, whose callee resolves (by bare name) to
// symbolID itself -- the reverse direction ReferencedSymbols does not
// cover: symbolID's own body never names a function some caller
// merely hands it as a value (gin's own RecoveryWithWriter passing
// defaultHandleRecovery into CustomRecoveryWithWriter, whose own body
// only ever calls its own parameter by the parameter's name, never
// defaultHandleRecovery itself). A real field-testing gap: a
// requirement linked to CustomRecoveryWithWriter never flagged when
// defaultHandleRecovery -- the function actually doing the work --
// changed, because nothing followed the connection backwards from
// the callee to whoever happened to supply it.
//
// Same-package call sites only, matched by bare callee name, the same
// resolution ReferencedSymbols itself uses for a same-package call --
// a cross-package caller passing a function into symbolID is a known
// limit, not attempted here. Every argument position is checked, not
// only ones whose declared parameter type is provably function-shaped
// (this project avoids go/types throughout, and a bare identifier
// that happens to name a package-level func, passed into any call to
// symbolID, is specific enough on its own -- the same false-positive-
// over-false-negative tradeoff ReferencedSymbols' own shadowing gap
// already accepts). Only meaningful for a plain func (not a method --
// a method call site is `recv.Method(...)`, a selector, not a bare
// callee name, a known limit not attempted here either); returns an
// error for any other Kind.
func (ix *Index) FuncArgReferences(symbolID string) ([]Symbol, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	if sym.Kind != KindFunc {
		return nil, fmt.Errorf("%s is a %s, not a plain func", symbolID, sym.Kind)
	}
	calleeName := symbolName(symbolID)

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

	seen := map[string]bool{symbolID: true}
	var out []Symbol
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
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			callee, ok := call.Fun.(*ast.Ident)
			if !ok || callee.Name != calleeName {
				return true
			}
			for _, arg := range call.Args {
				id, ok := arg.(*ast.Ident)
				if !ok {
					continue
				}
				candidate := sym.Package + "." + id.Name
				if candidate == symbolID || seen[candidate] {
					continue
				}
				other, ok := ix.byID[candidate]
				if !ok || other.Kind != KindFunc {
					continue
				}
				seen[candidate] = true
				out = append(out, *other)
			}
			return true
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
