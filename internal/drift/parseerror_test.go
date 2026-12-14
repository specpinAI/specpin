package drift

import (
	"strings"
	"testing"
)

// TestMissingSymbolNamesParseError is real field-testing's exact ask:
// a syntax error or a leftover merge-conflict marker in a linked
// symbol's file must not look identical to the symbol having been
// deleted -- the file never indexed in the first place, so nothing in
// it can be found, but the reason is different and worth saying.
func TestMissingSymbolNamesParseError(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)

	r.Write("f.go", "package x\n\nconst codeTTL = <<<<<<< HEAD\n")
	r.Commit("leftover merge conflict marker")

	ix := buildIndex(t, r.Dir)
	if len(ix.Errors) == 0 {
		t.Fatal("test fixture should have produced a parse error")
	}

	rep, err := Check(st, ix)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMissing {
		t.Fatalf("got %v, want missing", req.State)
	}
	if len(req.Symbols) != 1 || req.Symbols[0].State != SymMissing {
		t.Fatalf("got %+v", req.Symbols)
	}
	pe := req.Symbols[0].ParseError
	if pe == "" || !strings.HasPrefix(pe, "f.go:") {
		t.Fatalf("got ParseError %q, want it to name f.go's own parse error", pe)
	}
	if strings.Count(pe, "f.go") > 1 {
		t.Fatalf("got ParseError %q, want the filename named once, not repeated", pe)
	}
}

func TestNoParseErrorWhenSymbolGenuinelyDeleted(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)

	r.Write("f.go", "package x\n")
	r.Commit("genuinely remove codeTTL")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMissing {
		t.Fatalf("got %v, want missing", req.State)
	}
	if len(req.Symbols) != 1 || req.Symbols[0].ParseError != "" {
		t.Fatalf("a genuinely deleted symbol should have no ParseError, got %+v", req.Symbols[0])
	}
}
