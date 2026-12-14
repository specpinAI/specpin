package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/testrepo"
)

// setupSubRangeDoc builds a repo with a two-statement Register func and
// a doc approved at v1 with one requirement, ready for `specpin link`
// with a sub_lines reply.
func setupSubRangeDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("auth/auth.go", "package auth\n\nfunc Register() bool {\n\tminLen := 10\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tagReply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"Minimum length is checked.","quote":"Minimum length is checked."}]}`
	setAgentReply(t, repo, tagReply)

	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- Minimum length is checked.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	return repo
}

const subRangeLinkReply = `{"items":[{"req":"O-1","status":"implemented","how":"Checks the minimum length.","symbols":[{"id":"x/auth.Register","role":"implements","sub_lines":[2,2]}]}]}`

func TestSymbolDetailShowsSubRange(t *testing.T) {
	repo := setupSubRangeDoc(t)
	setAgentReply(t, repo, subRangeLinkReply)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	repo.Write("auth/auth.go", "package auth\n\nfunc Register() bool {\n\tminLen := 100\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")
	repo.Commit("widen minLen")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "auth/auth.go:4-4") {
		t.Fatalf("expected the sub-range's own lines (auth/auth.go:4-4), got %s", out)
	}
	if strings.Contains(out, "auth/auth.go:3 ") {
		t.Fatalf("should not show the whole symbol's own start line: got %s", out)
	}
}

func TestLinksShowsSubRange(t *testing.T) {
	repo := setupSubRangeDoc(t)
	setAgentReply(t, repo, subRangeLinkReply)
	mustRun(t, "link", "doc")
	checkGolden(t, "links_show_sub_range", mustRun(t, "links", "doc"))
}
