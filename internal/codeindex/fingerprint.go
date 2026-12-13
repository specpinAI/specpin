package codeindex

import (
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/printer"
	"go/token"
	"reflect"
	"strings"
)

// fingerprint hashes decl's printed form after stripping every position and
// comment from a copy of it, so renaming nothing, reformatting, or editing a
// comment never changes the result -- only a change to the code itself does.
//
// Printing an isolated declaration node (rather than the whole file) already
// excludes comments that live only in the file's separate comment list
// (ordinary comments inside a function body, for instance); stripping Doc
// and Comment fields additionally removes the comments the parser attaches
// directly to a node (a doc comment above a func, or a trailing comment on a
// struct field or const line).
func fingerprint(decl ast.Node) string {
	clean := stripNode(decl)
	var buf strings.Builder
	fset := token.NewFileSet()
	// printer.Fprint only errors on a bad io.Writer; strings.Builder never
	// returns one.
	_ = printer.Fprint(&buf, fset, clean)
	sum := sha256.Sum256([]byte(buf.String()))
	return hex.EncodeToString(sum[:])
}

var (
	tokenPosType    = reflect.TypeFor[token.Pos]()
	commentGroupPtr = reflect.TypeFor[*ast.CommentGroup]()
)

// blankIdent stands in for a symbol's own declared name when computing
// its fingerprint. Shared and read-only: fingerprint always deep-copies
// before mutating anything, so sharing this one Ident across concurrent
// callers is safe.
var blankIdent = &ast.Ident{Name: "_"}

// fingerprintFunc is fd's fingerprint with its own name blanked, so
// renaming it (nothing else) does not change the result -- drift's
// "moved" detection works by finding a different ID with a matching old
// fingerprint, which only exists for a pure rename if the name itself
// never participated in the hash.
func fingerprintFunc(fd *ast.FuncDecl) string {
	cp := *fd
	cp.Name = blankIdent
	return fingerprint(&cp)
}

// fingerprintType is ts's fingerprint with its own name blanked.
func fingerprintType(ts *ast.TypeSpec) string {
	cp := *ts
	cp.Name = blankIdent
	return fingerprint(&cp)
}

// fingerprintValue is spec's fingerprint for exactly one of the names it
// declares, with that one name blanked. Sibling names in the same spec
// (`const A, B = 1, 2`) keep their real names: they are not the symbol
// being fingerprinted, so renaming one of them is exactly the kind of
// change that should still show up in the others' fingerprints.
func fingerprintValue(spec *ast.ValueSpec, target *ast.Ident) string {
	names := make([]*ast.Ident, len(spec.Names))
	for i, n := range spec.Names {
		if n == target {
			names[i] = blankIdent
		} else {
			names[i] = n
		}
	}
	cp := *spec
	cp.Names = names
	return fingerprint(&cp)
}

// stripNode returns a deep copy of n with every token.Pos field zeroed and
// every Doc/Comment field cleared, so printing the copy never depends on
// the original source's layout or comments.
func stripNode(n ast.Node) ast.Node {
	cp := deepCopy(reflect.ValueOf(n), map[uintptr]reflect.Value{}).Interface().(ast.Node)
	ast.Inspect(cp, func(node ast.Node) bool {
		if node == nil {
			return true
		}
		v := reflect.ValueOf(node)
		if v.Kind() != reflect.Pointer || v.IsNil() {
			return true
		}
		v = v.Elem()
		if v.Kind() != reflect.Struct {
			return true
		}
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if !f.CanSet() {
				continue
			}
			switch {
			case f.Type() == tokenPosType:
				f.Set(reflect.ValueOf(token.NoPos))
			case f.Type() == commentGroupPtr && (t.Field(i).Name == "Doc" || t.Field(i).Name == "Comment"):
				f.Set(reflect.Zero(f.Type()))
			}
		}
		return true
	})
	return cp
}

// deepCopy copies an arbitrary go/ast value (built only from structs,
// pointers, interfaces, slices and basic types in practice) without
// sharing any memory with the original.
//
// seen maps an already-visited pointer's address to the copy made for
// it, so a cyclic structure is copied instead of recursing forever. This
// matters because go/parser's legacy identifier resolution can leave a
// cycle in the AST (an Ident.Obj whose Decl points back at the very node
// that declared it) even though ordinary AST nodes form a tree; we parse
// with parser.SkipObjectResolution specifically to avoid creating that
// cycle, but this guard is cheap insurance against ever stack-overflowing
// on a structure built some other way.
func deepCopy(v reflect.Value, seen map[uintptr]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		addr := v.Pointer()
		if cp, ok := seen[addr]; ok {
			return cp
		}
		cp := reflect.New(v.Type().Elem())
		seen[addr] = cp
		cp.Elem().Set(deepCopy(v.Elem(), seen))
		return cp
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		cp := reflect.New(v.Type()).Elem()
		cp.Set(deepCopy(v.Elem(), seen))
		return cp
	case reflect.Struct:
		cp := reflect.New(v.Type()).Elem()
		for i := 0; i < v.NumField(); i++ {
			if !cp.Field(i).CanSet() {
				continue
			}
			cp.Field(i).Set(deepCopy(v.Field(i), seen))
		}
		return cp
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		cp := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			cp.Index(i).Set(deepCopy(v.Index(i), seen))
		}
		return cp
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		cp := reflect.MakeMapWithSize(v.Type(), v.Len())
		iter := v.MapRange()
		for iter.Next() {
			cp.SetMapIndex(deepCopy(iter.Key(), seen), deepCopy(iter.Value(), seen))
		}
		return cp
	default:
		return v
	}
}
