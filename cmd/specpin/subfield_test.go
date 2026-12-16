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

// setupSubFieldDoc mirrors setupSubRangeDoc: a repo with one func
// building one struct literal with two fields in a single statement,
// and a doc approved at v1 with one requirement.
func setupSubFieldDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("gin/gin.go", "package gin\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tagReply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"Trailing-slash redirect defaults on.","quote":"Trailing-slash redirect defaults on."}]}`
	setAgentReply(t, repo, tagReply)

	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- Trailing-slash redirect defaults on.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	return repo
}

const subFieldLinkReply = `{"items":[{"req":"O-1","status":"implemented","how":"Defaults the redirect on.","symbols":[{"id":"x/gin.New","role":"implements","sub_field":"RedirectTrailingSlash"}]}]}`

// TestSymbolDetailShowsSubField mirrors TestSymbolDetailShowsSubRange:
// drifting the named field's own value, not its sibling's, is what
// verify reports, at the field's own line.
func TestSymbolDetailShowsSubField(t *testing.T) {
	repo := setupSubFieldDoc(t)
	setAgentReply(t, repo, subFieldLinkReply)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	repo.Write("gin/gin.go", "package gin\n\n"+
		"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n"+
		"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: false,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n")
	repo.Commit("flip RedirectTrailingSlash")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "gin/gin.go:10-10") {
		t.Fatalf("expected the field's own line (gin/gin.go:10-10), got %s", out)
	}
	if strings.Contains(out, "gin/gin.go:8-13") {
		t.Fatalf("should not show the whole symbol's own lines: got %s", out)
	}
}

func TestLinksShowsSubField(t *testing.T) {
	repo := setupSubFieldDoc(t)
	setAgentReply(t, repo, subFieldLinkReply)
	mustRun(t, "link", "doc")
	checkGolden(t, "links_show_sub_field", mustRun(t, "links", "doc"))
}
