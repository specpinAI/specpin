package codeindex

import (
	"fmt"
	"go/ast"
	"go/parser"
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
		// A requirement can be about a field being ABSENT -- nothing
		// attached, no default set, a feature off by default (gin's
		// own New, never giving a key to its own Handlers field at
		// all) -- rather than about any field's own present value.
		// The agent can still name it via sub_field (G52): verified
		// here, never guessed at, by checking it is a genuine field
		// of the literal's OWN struct type, even though this literal
		// never sets it. A name that is not a real field of that type
		// at all still errors below, exactly as before.
		if sym, ok := ix.byID[symbolID]; ok && fieldsDeclaredOnLiteralType(ix, sym.Package, fd)[field] {
			return fset, f, fd, nil, nil
		}
		return nil, nil, nil, nil, fmt.Errorf("%s: no struct-literal field named %q", symbolID, field)
	case 1:
		return fset, f, fd, matches[0], nil
	default:
		return nil, nil, nil, nil, fmt.Errorf("%s: %d fields named %q (ambiguous)", symbolID, len(matches), field)
	}
}

// fieldsDeclaredOnLiteralType returns, as a set, every field name
// declared on the struct type any qualifying composite literal in
// fd's own body constructs -- not just the ones that particular
// literal gives a key, every field the TYPE itself declares (G52).
// Only resolves an inline anonymous struct type (struct{...}{...},
// read directly) or a same-package named type (pkg's own ix.byID,
// re-parsed the same way parseSymbolFuncDecl does); a cross-package
// type is left unresolved -- an empty set for it, never guessed at.
func fieldsDeclaredOnLiteralType(ix *Index, pkg string, fd *ast.FuncDecl) map[string]bool {
	fields := map[string]bool{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		switch t := cl.Type.(type) {
		case *ast.StructType:
			addStructFieldNames(t, fields)
		case *ast.Ident:
			addDeclaredTypeFieldNames(ix, pkg, t.Name, fields)
		}
		return true
	})
	return fields
}

// addStructFieldNames adds every field st itself declares to fields.
func addStructFieldNames(st *ast.StructType, fields map[string]bool) {
	if st.Fields == nil {
		return
	}
	for _, f := range st.Fields.List {
		for _, name := range f.Names {
			fields[name.Name] = true
		}
	}
}

// addDeclaredTypeFieldNames looks up pkg.typeName in ix, re-parses
// its own file, and adds every field its own struct type declaration
// has to fields -- a no-op (not an error) if the symbol is not a
// type, isn't a struct type, or its file can no longer be re-parsed;
// the caller already treats an empty result as "could not verify,"
// not as "confirmed absent."
func addDeclaredTypeFieldNames(ix *Index, pkg, typeName string, fields map[string]bool) {
	sym, ok := ix.byID[pkg+"."+typeName]
	if !ok || sym.Kind != KindType {
		return
	}
	data, ok := ix.files[sym.File]
	if !ok {
		return
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, sym.File, data, parser.SkipObjectResolution)
	if err != nil {
		return
	}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != typeName {
				continue
			}
			if st, ok := ts.Type.(*ast.StructType); ok {
				addStructFieldNames(st, fields)
			}
		}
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

// receiverIdentOf returns the base identifier name of as' own first
// selector left-hand side (the "param" in "param.Path = path"), ""
// and false when the LHS is not a plain `ident.field` selector (a
// map index, a nested selector, anything this project does not
// special-case elsewhere either).
func receiverIdentOf(as *ast.AssignStmt) (string, bool) {
	for _, lhs := range as.Lhs {
		if sel, ok := lhs.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				return id.Name, true
			}
		}
	}
	return "", false
}

// siblingOverrideAssigns (G68) returns every OTHER "x.OtherField = value"
// assignment anywhere in fd that overrides a DIFFERENT field on the
// SAME receiver variable as field's own override (fieldOverrideAssigns),
// if field is itself set that way at all -- gin's own tenth round,
// FR-9: LoggerWithConfig's closure builds one `param` struct across
// many override statements; sub_field narrowing to "Path" alone left
// `param.StatusCode = ...`/`param.Latency = ...`, two further pieces
// of the exact same struct being assembled right here, completely
// unwatched.
//
// nil when field has no override at all (set only by a struct
// literal's own key): a literal key has no receiver variable to
// correlate through -- the literal itself is anonymous -- so the
// long-standing sibling-literal-key guarantee
// (TestSubFieldStableWhenUnrelatedFieldChanges,
// TestCheckSymbolScopesChangedReferenceToItsOwnSubField) never even
// reaches this code path, let alone needs an exception carved into
// it.
func siblingOverrideAssigns(fd *ast.FuncDecl, field string) []*ast.AssignStmt {
	overrides := fieldOverrideAssigns(fd, field)
	if len(overrides) == 0 {
		return nil
	}
	recv, ok := receiverIdentOf(overrides[len(overrides)-1])
	if !ok {
		return nil
	}
	var siblings []*ast.AssignStmt
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range as.Lhs {
			sel, ok := lhs.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name == field {
				continue
			}
			if base, ok := sel.X.(*ast.Ident); ok && base.Name == recv {
				siblings = append(siblings, as)
			}
		}
		return true
	})
	return siblings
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
	switch {
	case len(overrides) > 0:
		return fingerprint(overrides[len(overrides)-1]), nil
	case kv != nil:
		return fingerprint(kv.Value), nil
	default:
		// The field is absent from the literal and has no override
		// either, but IS a genuine field of the literal's own struct
		// type (selectField's own G52 check) -- a sentinel fingerprint
		// instead of dereferencing a nil kv, so drift can still tell
		// an absent field staying absent (the same sentinel every
		// time) from one later given any real value (selectField
		// would then find exactly one match, taking the kv != nil
		// path above instead).
		return fingerprint(&ast.BasicLit{Kind: token.STRING, Value: `"specpin:absent:` + field + `"`}), nil
	}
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
	switch {
	case len(overrides) > 0:
		expr = overrides[len(overrides)-1]
	case kv != nil:
		expr = kv.Value
	default:
		// An absent-but-declared field (G52) has no literal text to
		// show at all -- not an error, just nothing to quote.
		return "", nil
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
		if len(overrides) == 0 {
			// An absent-but-declared field (G52) has no anchor at all
			// to show -- not an error, just nothing to point at.
			return [2]int{}, fmt.Errorf("%s: field %q is absent from the literal, with no override to show either", symbolID, field)
		}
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
