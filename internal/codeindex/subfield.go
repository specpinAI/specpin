package codeindex

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
)

// selectField re-parses symbolID's own file and returns the fset and
// the exactly one *ast.KeyValueExpr anywhere in its body whose key is
// field -- a struct-literal field anchor, naming a field by its key
// rather than by position, the real gap statement-indexed sub_stmts
// leaves: several fields set by one statement (gin's own New, a dozen
// Engine fields in one composite literal) cannot be told apart by
// statement index alone.
//
// Only composite literals with an explicit named or struct type count
// (Engine{...}, render.Delims{...}, struct{...}{...}) -- a map, slice
// or array literal never does, so a map entry keyed by a bare
// identifier constant is never mistaken for a struct field sharing
// that same name. A nested literal with an elided type
// ([]Engine{{Foo: 1}}) is a known v1 limit, not solved here: which
// kind of literal it is cannot be told without the enclosing
// literal's own element type.
//
// Errors (never a guess): symbolID is not a func/method; field is
// empty; no struct-literal field anywhere in the body has this key
// AND no plain assignment (fieldOverrideAssigns) sets it either; more
// than one literal key does (ambiguous -- which one was meant is not
// guessed).
//
// A zero-match, zero-override result is itself an error (nothing at
// all sets this field); a zero-match result WITH at least one
// override returns a nil *ast.KeyValueExpr and no error -- a real
// field-testing case: a field moved entirely out of its struct
// literal, kept only as a later `x.field = value` assignment, must
// still resolve, not error out and be reported as changed regardless
// of whether its effective value actually changed. Every caller here
// already tolerates a nil KeyValueExpr for exactly this reason.
func (ix *Index) selectField(symbolID, field string) (*token.FileSet, *ast.File, *ast.FuncDecl, *ast.KeyValueExpr, error) {
	if field == "" {
		return nil, nil, nil, nil, fmt.Errorf("%s: empty field name", symbolID)
	}
	fset, f, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	var matches []*ast.KeyValueExpr
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok || !isStructLitType(cl.Type) {
			return true
		}
		for _, elt := range cl.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			id, ok := kv.Key.(*ast.Ident)
			if !ok || id.Name != field {
				continue
			}
			matches = append(matches, kv)
		}
		return true
	})

	switch len(matches) {
	case 0:
		if len(fieldOverrideAssigns(fd, field)) > 0 {
			return fset, f, fd, nil, nil
		}
		return nil, nil, nil, nil, fmt.Errorf("%s: no struct-literal field named %q", symbolID, field)
	case 1:
		return fset, f, fd, matches[0], nil
	default:
		return nil, nil, nil, nil, fmt.Errorf("%s: %d fields named %q (ambiguous)", symbolID, len(matches), field)
	}
}

// fieldOverrideAssigns returns, in source order, every *ast.AssignStmt
// anywhere in fd's body that plainly assigns to field (x.field = ...)
// -- x can be any variable, not necessarily the one holding the
// struct literal selectField found: resolving that precisely is a
// data-flow question this project avoids throughout, and matching by
// field name alone, loosely, follows the same false-positive-over-
// false-negative rule sub_stmts and ReferencedSymbols already do. A
// real gin field-test case (New's own return value reassigning
// secureJsonPrefix in a later statement than the struct literal that
// first set it) was invisible to FingerprintField without this: the
// literal's own value never changed, so sub_field reported no drift
// while the symbol's *effective* field value did.
//
// Returns the whole statement, not just the assigned value, so a
// presentation layer (FieldOverrideSource/Lines) can show or
// attribute the real "x.field = value" text; fieldOverrideExprs below
// is the fingerprint-hashing callers' own narrower view onto the same
// statements.
func fieldOverrideAssigns(fd *ast.FuncDecl, field string) []*ast.AssignStmt {
	var out []*ast.AssignStmt
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range as.Lhs {
			if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == field {
				out = append(out, as)
				return true
			}
		}
		return true
	})
	return out
}

// fieldOverrideExprs returns, in source order, every expression
// assigned to field by fieldOverrideAssigns' own statements -- the
// value half only, what FingerprintField/ReferencedSymbolsInField
// actually hash or scan.
func fieldOverrideExprs(fd *ast.FuncDecl, field string) []ast.Expr {
	var exprs []ast.Expr
	for _, as := range fieldOverrideAssigns(fd, field) {
		for i, lhs := range as.Lhs {
			if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == field && i < len(as.Rhs) {
				exprs = append(exprs, as.Rhs[i])
			}
		}
	}
	return exprs
}

// isStructLitType reports whether t, a composite literal's own Type
// expression, is a struct's: a named type (a bare identifier, or a
// package-qualified name) or an explicit struct type -- never a map,
// slice or array, and never nil (an elided type on a nested literal;
// see selectField's own doc comment).
func isStructLitType(t ast.Expr) bool {
	switch t.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.StructType:
		return true
	default:
		return false
	}
}

// FingerprintField returns a fingerprint for field's own *effective*
// current value within symbolID: the last plain assignment to that
// field name anywhere else in the same function (fieldOverrideExprs,
// in source order), if any, else the struct literal's own value.
// Hashed the same comment/position-stripped way a whole symbol's
// fingerprint is, so a reformat or a comment edit anywhere in the
// function does not change the result, and neither does any other
// field in the same (or a different) literal changing. Only values
// are hashed, never the key: a renamed key is a different field
// entirely, which selectField simply fails to find again (reported
// as changed by the caller, not guessed at here).
//
// Only the LAST assignment's own value counts, not every one of them
// combined: a real field-testing case found a field moved out of its
// struct literal, kept at the very same effective value by a single
// `x.field = value` assignment elsewhere, still flagged as changed --
// combining the literal's own (now absent) value with the override's
// changed how many expressions got hashed together even though the
// effective value never did. An earlier override whose own value
// changes, but which a later, unconditional override always
// overwrites anyway, is not itself a behavior change -- the same
// false-positive-over-false-negative tradeoff this project already
// accepts for not tracing actual control flow.
func (ix *Index) FingerprintField(symbolID, field string) (string, error) {
	_, _, fd, kv, err := ix.selectField(symbolID, field)
	if err != nil {
		return "", err
	}
	overrides := fieldOverrideExprs(fd, field)
	if len(overrides) > 0 {
		return fingerprint(overrides[len(overrides)-1]), nil
	}
	return fingerprint(kv.Value), nil
}

// FieldValue returns the exact current source text of field's own
// effective value within symbolID -- the same expression
// FingerprintField hashes (the last override, if any, else the
// literal's own value), but as real text, not a hash. For link
// validation's own auto-narrow: a requirement's text can quote a
// field's actual default value (gin's own `"while(1);"` for
// `secureJSONPrefix`) without ever naming the field itself, so
// matching the value's own text is a second way to find which field a
// requirement means, independent of the field's own name.
func (ix *Index) FieldValue(symbolID, field string) (string, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return "", fmt.Errorf("no such symbol: %q", symbolID)
	}
	fset, _, fd, kv, err := ix.selectField(symbolID, field)
	if err != nil {
		return "", err
	}
	overrides := fieldOverrideExprs(fd, field)
	var expr ast.Expr
	if len(overrides) > 0 {
		expr = overrides[len(overrides)-1]
	} else {
		expr = kv.Value // kv is nil only when overrides is non-empty (selectField's own invariant)
	}
	return ix.sourceSpan(sym.File, fset, expr.Pos(), expr.End()), nil
}

// FieldLines returns the current absolute file lines spanning
// field's key and value together within symbolID -- for a
// presentation layer to show a person real file:line. The struct
// literal's own location, even when a later override (folded into
// FingerprintField above) is what actually drifted -- showing the
// field's original anchor rather than guessing which override
// statement a person should look at instead -- except when the field
// has no literal at all (selectField's own nil-kv case, the field
// kept only by assignment), where the last override's own location is
// the only anchor there is.
func (ix *Index) FieldLines(symbolID, field string) ([2]int, error) {
	fset, _, fd, kv, err := ix.selectField(symbolID, field)
	if err != nil {
		return [2]int{}, err
	}
	if kv == nil {
		overrides := fieldOverrideAssigns(fd, field)
		last := overrides[len(overrides)-1]
		return [2]int{fset.Position(last.Pos()).Line, fset.Position(last.End()).Line}, nil
	}
	return [2]int{fset.Position(kv.Pos()).Line, fset.Position(kv.End()).Line}, nil
}

// FieldOverrideSource returns the exact current source text of every
// later plain assignment FingerprintField folds in (fieldOverrideAssigns'
// own "x.field = value" statements, not just the value half), one per
// line -- for a presentation layer (explain's own NEW CODE block) to
// show what actually drifted when the field's own anchored line
// (FieldLines) did not change at all.
func (ix *Index) FieldOverrideSource(symbolID, field string) (string, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return "", fmt.Errorf("no such symbol: %q", symbolID)
	}
	fset, _, fd, _, err := ix.selectField(symbolID, field)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, as := range fieldOverrideAssigns(fd, field) {
		if s := ix.sourceSpan(sym.File, fset, as.Pos(), as.End()); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n"), nil
}

// FieldOverrideLines returns the current line range of each such
// override statement -- for blame to attribute drift to where the
// real edit is, not the field's own unchanged anchor.
func (ix *Index) FieldOverrideLines(symbolID, field string) ([]OverrideLocation, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	fset, _, fd, _, err := ix.selectField(symbolID, field)
	if err != nil {
		return nil, err
	}
	var out []OverrideLocation
	for _, as := range fieldOverrideAssigns(fd, field) {
		out = append(out, OverrideLocation{File: sym.File, Lines: [2]int{fset.Position(as.Pos()).Line, fset.Position(as.End()).Line}})
	}
	return out, nil
}
