package codeindex

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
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
func (ix *Index) selectStmts(symbolID string, stmtStart, stmtEnd int) (*token.FileSet, *ast.File, *ast.FuncDecl, []ast.Stmt, error) {
	if stmtStart < 1 || stmtEnd < stmtStart {
		return nil, nil, nil, nil, fmt.Errorf("%s: invalid statement range %d-%d (1-indexed, start <= end)", symbolID, stmtStart, stmtEnd)
	}
	fset, f, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	n := len(fd.Body.List)
	if stmtEnd > n {
		return nil, nil, nil, nil, fmt.Errorf("%s: statement range %d-%d is beyond this symbol's own %d statements", symbolID, stmtStart, stmtEnd, n)
	}
	return fset, f, fd, fd.Body.List[stmtStart-1 : stmtEnd], nil
}

// FingerprintRange returns a fingerprint for symbolID's stmtStart..
// stmtEnd'th top-level statements, using the same position/comment-
// stripped hashing as a whole symbol's fingerprint, so a reformat or a
// comment edit anywhere in the function does not change the result.
// Also folds in, for every struct field the selected statements
// themselves set, the *last* later plain assignment to that same
// field anywhere else in the function (lastOverrideStmtsFor, the same
// effective-value reasoning FingerprintField already uses for its own
// one named field) -- a real gap field-testing found: a sub_stmts
// range selecting a struct literal construction, later overridden by
// a statement *outside* the selected range, was invisible, since the
// selected statements' own text never changed. Only the last override
// per field counts, not every one combined: an earlier override's
// own text changing, when a later, unconditional one always
// overwrites it anyway, is not itself a behavior change, and
// combining every one meant a field moving between an unchanged
// number of overrides could spuriously flip the result even at the
// same effective value.
func (ix *Index) FingerprintRange(symbolID string, stmtStart, stmtEnd int) (string, error) {
	_, _, fd, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return "", err
	}
	return fingerprint(&ast.BlockStmt{List: append(append([]ast.Stmt{}, stmts...), lastOverrideStmtsFor(fd, stmts)...)}), nil
}

// TopLevelStatementCount returns symbolID's own CURRENT total
// top-level statement count -- every statement. G60 needs this for
// shift detection: inserting or removing ANY top-level statement
// shifts every later SubStmts position by one -- a bare assignment
// or a debug-log guard shifts a later anchor exactly as much as a
// call would. G63 also reuses it, separately, for drift's own
// "something outside the anchor was REMOVED" check (a DECREASE in
// this total) -- see TopLevelCallStatementCount's own doc comment
// above for why a decrease needs the total while an increase stays
// scoped to calls only.
func (ix *Index) TopLevelStatementCount(symbolID string) (int, error) {
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return 0, err
	}
	return len(fd.Body.List), nil
}

// FindRangeByFingerprint searches every length-statement window of
// symbolID's own CURRENT top-level statements (1-indexed start
// positions 1..n-length+1) for one whose own FingerprintRange equals
// want, returning every start index found, ascending -- empty, never
// an error, when symbolID has fewer than length statements or
// nothing matches. G60's own re-anchoring primitive: a SubStmts
// range's stored position can no longer be trusted once something is
// inserted or removed before it in the same function (a known,
// previously-accepted residual limit -- see SubStmts's own doc
// comment in store.SymbolRef), but the range's own CONTENT, if it
// never actually changed, is still findable somewhere else in the
// function by its own fingerprint. Exactly one match means the
// content simply moved, not changed; the caller (drift's own
// resolveSubStmtsAnchor) decides what more than one, or none, means.
func (ix *Index) FindRangeByFingerprint(symbolID string, length int, want string) ([]int, error) {
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return nil, err
	}
	n := len(fd.Body.List)
	var starts []int
	for i := 1; i+length-1 <= n; i++ {
		if fp, err := ix.FingerprintRange(symbolID, i, i+length-1); err == nil && fp == want {
			starts = append(starts, i)
		}
	}
	return starts, nil
}

// SubRangeLines returns the current absolute file lines spanned by
// symbolID's stmtStart..stmtEnd'th statements -- for a presentation
// layer to show a person real file:line, not a statement index.
func (ix *Index) SubRangeLines(symbolID string, stmtStart, stmtEnd int) ([2]int, error) {
	fset, _, _, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return [2]int{}, err
	}
	return [2]int{fset.Position(stmts[0].Pos()).Line, fset.Position(stmts[len(stmts)-1].End()).Line}, nil
}

// CallStatementsOutsideRange returns a fingerprint of the SET of
// symbolID's own top-level statements that are themselves a call
// (callIn's own shape: a bare `Name(...)` or `recv.Name(...)`, as the
// whole statement, a return value, or a plain assignment's right-hand
// side), found OUTSIDE stmtStart..stmtEnd -- stmtStart <= 0 means "no
// range to exclude," computing over every call statement in the
// WHOLE function (the right behavior for a `sub_field` anchor, which
// has no statement-level "inside" to exclude at all). Order-
// independent (each call's own fingerprint is sorted before hashing
// together): two calls outside the anchor merely reordered, nothing
// added, removed or edited, must not read as changed.
//
// Replaces G55's own AnchorStmtCount (a bare COUNT, reacting only to
// an INCREASE) with something that also catches a call's own CONTENT
// changing in place, or a call disappearing entirely (replaced by a
// non-call statement, the total statement count unchanged) -- a real
// field-testing miss (gin's tenth round, Y3: a limit check's own
// comparison operator edited in place, same call, same count; Y4/Y5:
// a call replaced by a no-op, invisible to both AnchorStmtCount,
// which only reacts to MORE calls, and to the total-statement-count
// removal check below, since the total never changes when one
// statement is swapped for another).
//
// Two exclusions, both needed to avoid a known-safe refactor reading
// as brand-new code:
//
//   - a plain, non-call statement (a composite-literal assignment, a
//     bare-identifier return, a local var declaration) never counts
//     at all, in either direction -- only a CALL represents new,
//     potentially meaningful behavior the way gin's own H10 (an admin
//     route wired in via a new method call) does. This is also what
//     keeps a harmless NON-call statement inserted above an already-
//     narrowed anchor (gin's own S1) invisible here, by construction,
//     not by a special case: a full content fingerprint over EVERY
//     statement was tried first and rejected, because it regressed
//     S1 and the long-standing "an edit to a genuinely unrelated
//     statement must not drift a narrowed link" guarantee
//     (TestAckPreservesSubRange) -- both for the identical reason,
//     content-fingerprinting cannot tell a harmless statement apart
//     from a meaningful one once it is included at all.
//   - a plain field-override assignment ("x.field = value"), even
//     one whose own right-hand side happens to be a call, never
//     counts either: that shape is already its own separately-
//     tracked category (fieldOverrideAssigns, the same one
//     FingerprintField/FingerprintRange already fold into their own
//     effective-value comparison for whichever field a ref actually
//     names) -- a field refactored out of its struct literal into a
//     plain assignment, same effective value, must not look like new
//     code just because moving it added a statement.
//
// A statement REMOVED that was never call-shaped to begin with (an
// `if` block, gin's own S7/S10) is still invisible here, same as it
// always was to AnchorStmtCount -- that shape needs the TOTAL
// statement count instead (TopLevelStatementCount, drift's own
// checkSymbol), which this function does not replace.
func (ix *Index) CallStatementsOutsideRange(symbolID string, stmtStart, stmtEnd int) (string, error) {
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return "", err
	}
	var calls []string
	for i, stmt := range fd.Body.List {
		if pos := i + 1; stmtStart > 0 && pos >= stmtStart && pos <= stmtEnd {
			continue
		}
		if callIn(stmt) == nil || isFieldOverrideAssign(stmt) {
			continue
		}
		calls = append(calls, fingerprint(stmt))
	}
	sort.Strings(calls)
	h := sha256.New()
	for _, c := range calls {
		h.Write([]byte(c))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SiblingOverridesOutsideField (G68) returns a fingerprint of the SET
// of every sibling override statement siblingOverrideAssigns finds
// for field -- the same sorted, order-independent SHA-256
// construction CallStatementsOutsideRange (G66) uses above, just
// scoped to override assignments sharing field's own receiver
// variable instead of calls outside a statement range. Catches a
// sibling override statement added, removed, or edited in place
// (gin's own tenth round: S14/S17, the StatusCode override dropped
// outright; S18, the Latency override's own value expression edited
// in place) -- all three invisible to comparing only field's own
// FingerprintField, which never looks at any OTHER field's own
// statement at all.
//
// "" specifically when field has no override of its own at all (set
// only by a struct literal's own key -- see siblingOverrideAssigns'
// own doc comment for why that case is never trackable this way, not
// a gap), or for a link set from before this field existed; both
// read as "not tracked," the same convention OutsideCallsFingerprint
// already uses. Once field DOES have an override, this always
// returns a real hash, even of zero CURRENT siblings -- so a sibling
// override added later still changes the result, the same add/
// remove/edit symmetry CallStatementsOutsideRange gives calls.
func (ix *Index) SiblingOverridesOutsideField(symbolID, field string) (string, error) {
	_, _, fd, _, err := ix.selectField(symbolID, field)
	if err != nil {
		return "", err
	}
	if len(fieldOverrideAssigns(fd, field)) == 0 {
		return "", nil
	}
	var fps []string
	for _, as := range siblingOverrideAssigns(fd, field) {
		fps = append(fps, fingerprint(as))
	}
	sort.Strings(fps)
	h := sha256.New()
	for _, fp := range fps {
		h.Write([]byte(fp))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// isFieldOverrideAssign reports whether stmt is a plain "x.field =
// value" assignment to ANY field name -- fieldOverrideAssigns' own
// shape, generalized here (no single field name to match against)
// for TopLevelCallStatementCount's own exception above.
func isFieldOverrideAssign(stmt ast.Stmt) bool {
	as, ok := stmt.(*ast.AssignStmt)
	if !ok {
		return false
	}
	for _, lhs := range as.Lhs {
		if _, ok := lhs.(*ast.SelectorExpr); ok {
			return true
		}
	}
	return false
}

// RangeOverrideSource returns the exact current source text of every
// later plain assignment FingerprintRange folds in -- every field
// stmts itself sets (fieldNamesSetIn), overridden anywhere else in fd
// (fieldOverrideAssigns) -- one per line, the sub_stmts presentation
// counterpart of FieldOverrideSource, same reason: the override is of
// a field the selected statements themselves set, but by a statement
// outside the selected range, so the range's own lines never show it.
func (ix *Index) RangeOverrideSource(symbolID string, stmtStart, stmtEnd int) (string, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return "", fmt.Errorf("no such symbol: %q", symbolID)
	}
	fset, _, fd, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, name := range fieldNamesSetIn(stmts) {
		for _, as := range fieldOverrideAssigns(fd, name) {
			if s := ix.sourceSpan(sym.File, fset, as.Pos(), as.End()); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, "\n"), nil
}

// RangeOverrideLines returns the current line range of each such
// override statement -- for blame to attribute drift to where the
// real edit is, not the selected range's own unchanged lines.
func (ix *Index) RangeOverrideLines(symbolID string, stmtStart, stmtEnd int) ([]OverrideLocation, error) {
	sym, ok := ix.byID[symbolID]
	if !ok {
		return nil, fmt.Errorf("no such symbol: %q", symbolID)
	}
	fset, _, fd, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return nil, err
	}
	var out []OverrideLocation
	for _, name := range fieldNamesSetIn(stmts) {
		for _, as := range fieldOverrideAssigns(fd, name) {
			out = append(out, OverrideLocation{File: sym.File, Lines: [2]int{fset.Position(as.Pos()).Line, fset.Position(as.End()).Line}})
		}
	}
	return out, nil
}

// FieldNamesInRange returns, deduplicated, in source order, the name
// of every struct field symbolID's stmtStart..stmtEnd'th statements
// themselves set -- either as a composite literal's own key:value
// entry, or as a direct x.Field = value assignment (fieldNamesSetIn,
// exported here for link validation's own use: when exactly one such
// field name unambiguously matches the requirement's own text, a
// sub_stmts link can be auto-narrowed to sub_field, so two different
// requirements both naming a field set by the same statement do not
// share a false alarm whenever only one of their own fields changes).
func (ix *Index) FieldNamesInRange(symbolID string, stmtStart, stmtEnd int) ([]string, error) {
	_, _, _, stmts, err := ix.selectStmts(symbolID, stmtStart, stmtEnd)
	if err != nil {
		return nil, err
	}
	return fieldNamesSetIn(stmts), nil
}

// LiteralFieldStatement returns the 1-indexed position of the ONE
// top-level statement in symbolID's own body that sets any struct
// field at all (fieldNamesSetIn, the same qualifying shape
// FieldNamesInRange already requires) -- for link validation's own
// whole-symbol auto-narrow (G50) when the function makes no calls
// worth narrowing by at all. Gin's own `New` is the real shape: its
// only top-level call is an irrelevant debug print
// (StatementCallNames finds nothing else to narrow by), but its one
// assignment statement sets a dozen `Engine` fields in a single
// composite literal -- a real anchor to try field-matching against,
// once StatementCallNames' own call-based narrow has nothing to
// offer. Errors when zero or more than one top-level statement
// qualifies -- never guessed among several.
func (ix *Index) LiteralFieldStatement(symbolID string) (int, error) {
	_, _, fd, err := ix.parseSymbolFuncDecl(symbolID)
	if err != nil {
		return 0, err
	}
	pos := 0
	for i, stmt := range fd.Body.List {
		if len(fieldNamesSetIn([]ast.Stmt{stmt})) == 0 {
			continue
		}
		if pos != 0 {
			return 0, fmt.Errorf("%s: more than one statement sets a struct-literal field (ambiguous)", symbolID)
		}
		pos = i + 1
	}
	if pos == 0 {
		return 0, fmt.Errorf("%s: no statement sets a struct-literal field", symbolID)
	}
	return pos, nil
}

// overrideStmtsFor returns, as synthetic *ast.ExprStmt nodes, every
// later plain assignment (anywhere in fd, duplicates from within
// stmts itself included -- harmless, just redundant hashing) to any
// struct field stmts itself sets, either as a composite literal's own
// key:value entry or as a direct x.Field = value assignment
// (fieldOverrideExprs, keyed by each such field's own name).
func overrideStmtsFor(fd *ast.FuncDecl, stmts []ast.Stmt) []ast.Stmt {
	var extra []ast.Stmt
	for _, name := range fieldNamesSetIn(stmts) {
		for _, e := range fieldOverrideExprs(fd, name) {
			extra = append(extra, &ast.ExprStmt{X: e})
		}
	}
	return extra
}

// lastOverrideStmtsFor is overrideStmtsFor's own fingerprint-hashing
// counterpart: for each struct field stmts itself sets, only the
// *last* later override anywhere else in fd, not every one of them --
// FingerprintRange's own effective-value reasoning. Reference
// discovery (ReferencedSymbolsInRange, via overrideStmtsFor above)
// deliberately keeps every override instead: excluding an earlier
// one there would risk missing a genuine reference it names, a real
// false negative this project never accepts just to match
// FingerprintRange's own narrower "which value actually governs"
// question.
func lastOverrideStmtsFor(fd *ast.FuncDecl, stmts []ast.Stmt) []ast.Stmt {
	var extra []ast.Stmt
	for _, name := range fieldNamesSetIn(stmts) {
		if overrides := fieldOverrideExprs(fd, name); len(overrides) > 0 {
			extra = append(extra, &ast.ExprStmt{X: overrides[len(overrides)-1]})
		}
	}
	return extra
}

// callArgCorrelatedStmtsFor (G67) returns every OTHER top-level statement
// in fd that shares a local identifier with a CALL-shaped statement's
// own arguments (callIn) within stmts -- gin's own tenth round, D1:
// combineHandlers' own anchor (`make(HandlersChain, finalSize)`)
// shares `finalSize` with the limit check just before it
// (`assert1(finalSize < int(abortIndex), "too many handlers")`), the
// only statement that references abortIndex at all. Reference
// discovery (ReferencedSymbolsInRange) only ever used package-level
// consts/vars/funcs a requirement's own narrowed statements directly
// name -- a real field-testing gap once a requirement auto-narrows to
// one statement that itself depends on a GUARD computed by a sibling
// statement just outside it.
//
// Deliberately scoped to a CALL's own ARGUMENTS, never its receiver
// or the whole statement: TestReferencedSymbolsInRangeOnlyLooksAtThoseStatements's
// own "redirect"/"maxMem" pair (two unrelated statements, sharing no
// identifier at all) must still see nothing shared, and widening to
// every identifier in the anchor (its own receiver, its own callee
// name) would correlate far more loosely than this shape needs. No
// scope or shadowing tracking -- the same accepted over-report-
// never-under-report tradeoff ReferencedSymbols' own doc comment
// already makes for a name match anywhere else in this project.
func callArgCorrelatedStmtsFor(fd *ast.FuncDecl, stmts []ast.Stmt) []ast.Stmt {
	names := map[string]bool{}
	for _, stmt := range stmts {
		call := callIn(stmt)
		if call == nil {
			continue
		}
		for _, arg := range call.Args {
			for _, id := range identsIn(arg) {
				if id != "_" {
					names[id] = true
				}
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	selected := map[ast.Stmt]bool{}
	for _, s := range stmts {
		selected[s] = true
	}
	var extra []ast.Stmt
	for _, stmt := range fd.Body.List {
		if selected[stmt] {
			continue
		}
		for _, id := range identsIn(stmt) {
			if names[id] {
				extra = append(extra, stmt)
				break
			}
		}
	}
	return extra
}

// identsIn returns, in no particular order, the name of every
// *ast.Ident anywhere in n -- including a selector's own base and its
// own field/method name, deliberately: this project tracks no scope
// or shadowing anywhere (ReferencedSymbols' own doc comment), so a
// name match is a name match regardless of position.
func identsIn(n ast.Node) []string {
	var names []string
	ast.Inspect(n, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok {
			names = append(names, id.Name)
		}
		return true
	})
	return names
}

// fieldNamesSetIn returns, deduplicated, in source order, the name of
// every struct field stmts itself sets -- either as a composite
// literal's own key:value entry, or as a direct x.Field = value
// assignment.
func fieldNamesSetIn(stmts []ast.Stmt) []string {
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	ast.Inspect(&ast.BlockStmt{List: stmts}, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CompositeLit:
			if !isStructLitType(node.Type) {
				return true
			}
			for _, elt := range node.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					if id, ok := kv.Key.(*ast.Ident); ok {
						add(id.Name)
					}
				}
			}
		case *ast.AssignStmt:
			for _, lhs := range node.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok {
					add(sel.Sel.Name)
				}
			}
		}
		return true
	})
	return names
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
