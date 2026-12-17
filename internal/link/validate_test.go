package link

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// testIndex builds a small real index: x.Login and x.helper are
// ordinary (non-test) funcs; x.TestLogin and x.notATest both live in a
// _test.go file (IsTest == true), but only TestLogin's name actually
// looks like a test; x.MaxAttempts is a plain const declared in a
// _test.go file (a test fixture value, not a runnable test).
func testIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod":    "module x\n\ngo 1.22\n",
		"f.go":      "package x\n\nfunc Login() {}\n\nfunc helper() {}\n",
		"f_test.go": "package x\n\nfunc TestLogin() {}\n\nfunc notATest() {}\n\nconst MaxAttempts = 5\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func testReqs() []store.Requirement {
	return []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in.", Quote: "log in"},
		{ID: "NG-1", Kind: "nongoal", Text: "Social login is out of scope.", Quote: "Social login"},
	}
}

func TestValidate(t *testing.T) {
	ix := testIndex(t)
	reqs := testReqs()

	tests := []struct {
		name  string
		items []store.LinkItem
		want  string // substring expected in the problems; "" means valid
	}{
		{"valid implemented", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "Logs the user in.", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope."},
		}, ""},
		{"missing requirement", []store.LinkItem{
			{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope."},
		}, "not linked"},
		{"unknown requirement id", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
			{Req: "O-99", Status: store.NotApplicable, How: "x"},
		}, "not a requirement"},
		{"duplicate requirement", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "listed more than once"},
		{"unknown symbol id", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.NoSuchSymbol", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "not a known symbol"},
		{"implements on a test", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.TestLogin", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, `cannot have role "implements"`},
		{"verifies on a non-test", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Verifies}, {ID: "x.helper", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, `cannot have role "verifies"`},
		{"verifies on a test with a bad name", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.notATest", Role: store.Verifies}, {ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, `cannot have role "verifies"`},
		{"implemented with no implements symbol", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x"},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "needs at least one"},
		{"partial with no implements symbol", []store.LinkItem{
			{Req: "O-1", Status: store.Partial, How: "x"},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "needs at least one"},
		{"not_implemented with an implements symbol", []store.LinkItem{
			{Req: "O-1", Status: store.NotImplemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "must have no"},
		{"not_applicable with an implements symbol", []store.LinkItem{
			{Req: "O-1", Status: store.NotApplicable, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "must have no"},
		{"unknown status value", []store.LinkItem{
			{Req: "O-1", Status: "bogus", How: "x"},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "is not one of"},
		{"nongoal partial not allowed", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.Partial, How: "x", Symbols: []store.SymbolRef{{ID: "x.helper", Role: store.Implements}}},
		}, "a non-goal must be"},
		{"nongoal implemented with a guard symbol is allowed", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.Implemented, How: "Guarded.", Symbols: []store.SymbolRef{{ID: "x.helper", Role: store.Implements}}},
		}, ""},
		{"nongoal not_implemented is allowed (an unguarded or violated boundary)", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotImplemented, How: "Nothing stops this; it happens anyway."},
		}, ""},
		{"nongoal not_implemented may carry the violating symbol", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotImplemented, How: "Nothing stops this; it happens anyway.", Symbols: []store.SymbolRef{{ID: "x.helper", Role: store.Implements}}},
		}, ""},
		{"empty how", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, `"how" is empty`},
		{"how too long", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: strings.Repeat("a", 401), Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "longer than"},
		{"duplicate symbol in one item", []store.LinkItem{
			{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}, {ID: "x.Login", Role: store.Implements}}},
			{Req: "NG-1", Status: store.NotApplicable, How: "x"},
		}, "listed twice"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := Validate(tt.items, reqs, ix)
			if tt.want == "" {
				if len(ps) != 0 {
					t.Fatalf("want valid, got %v", ps)
				}
				return
			}
			found := false
			for _, p := range ps {
				if strings.Contains(p.Msg, tt.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("want a problem containing %q, got %v", tt.want, ps)
			}
		})
	}
}

func TestValidLinkSetPasses(t *testing.T) {
	ix := testIndex(t)
	reqs := testReqs()
	items := []store.LinkItem{
		{
			Req: "O-1", Status: store.Implemented, How: "Checks the password and signs the user in.",
			Symbols: []store.SymbolRef{
				{ID: "x.Login", Role: store.Implements},
				{ID: "x.TestLogin", Role: store.Verifies},
			},
		},
		{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope for this release."},
	}
	if ps := Validate(items, reqs, ix); len(ps) != 0 {
		t.Fatalf("want a clean pass, got %v", ps)
	}
}

// TestValidateAcceptsVerifiesOnTestFileConst is real field-testing's
// exact ask: a plain const/var declared in a _test.go file (test
// fixture data, not a runnable test) can legitimately be part of what
// proves a requirement's behavior, so "verifies" must accept it --
// before this it satisfied neither "implements" (it's in a test file)
// nor "verifies" (it isn't a Test…/Fuzz…/Example… function), so it
// could not be linked at all.
func TestValidateAcceptsVerifiesOnTestFileConst(t *testing.T) {
	ix := testIndex(t)
	items := []store.LinkItem{
		{
			Req: "O-1", Status: store.Implemented, How: "Checks the password and signs the user in.",
			Symbols: []store.SymbolRef{
				{ID: "x.Login", Role: store.Implements},
				{ID: "x.MaxAttempts", Role: store.Verifies},
			},
		},
	}
	if ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix); len(ps) != 0 {
		t.Fatalf("want a clean pass, got %v", ps)
	}
}

// TestValidateRejectsVerifiesOnNonTestSymbol checks the fix didn't
// loosen things too far: an ordinary, non-test-file symbol still
// cannot have role "verifies".
func TestValidateRejectsVerifiesOnNonTestSymbol(t *testing.T) {
	ix := testIndex(t)
	items := []store.LinkItem{
		{
			Req: "O-1", Status: store.Implemented, How: "x",
			Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Verifies}},
		},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) == 0 {
		t.Fatal("want a problem: x.Login is not in a _test.go file")
	}
}

func TestAgentFingerprintsIgnored(t *testing.T) {
	ix := testIndex(t)
	real, ok := ix.Lookup("x.Login")
	if !ok {
		t.Fatal("x.Login missing from the index")
	}
	items := []store.LinkItem{
		{
			Req: "O-1", Status: store.Implemented, How: "x",
			Symbols: []store.SymbolRef{{
				ID: "x.Login", Role: store.Implements,
				File: "the-agent-made-this-up.go", Lines: [2]int{999, 999}, Fingerprint: "not-the-real-fingerprint",
			}},
		},
	}
	filled, _ := Fill(items, nil, ix)
	got := filled[0].Symbols[0]
	if got.File != real.File || got.Lines != [2]int{real.StartLine, real.EndLine} || got.Fingerprint != real.Fingerprint {
		t.Fatalf("got %+v, want the index's own values %+v", got, real)
	}
}
