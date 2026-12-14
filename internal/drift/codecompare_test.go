package drift

import (
	"strings"
	"testing"
)

func TestBuildCodeComparison(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	cmp, err := BuildCodeComparison(st, r.Dir, "doc", "O-1")
	if err != nil {
		t.Fatal(err)
	}
	if cmp.OldCode == "" || cmp.NewCode == "" || cmp.OldCode == cmp.NewCode {
		t.Fatalf("got %+v", cmp)
	}
	if !strings.Contains(cmp.OldCode, "5") || !strings.Contains(cmp.NewCode, "10") {
		t.Fatalf("got %+v", cmp)
	}
}

func TestBuildCodeComparisonUnknownRequirement(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	if _, err := BuildCodeComparison(st, r.Dir, "doc", "O-9"); err == nil {
		t.Fatal("want an error for a requirement that doesn't exist")
	}
}
