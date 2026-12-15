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

// setupAbortDoc builds a repo where Abort reads a package-level const
// abortIndex, and a doc approved at v1 with one requirement, ready for
// `specpin link`.
func setupAbortDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("auth/auth.go", "package auth\n\nconst abortIndex = 63\n\nfunc Abort() int {\n\treturn abortIndex\n}\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tagReply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"Requests abort after a fixed number of middleware.","quote":"abort after a fixed number"}]}`
	setAgentReply(t, repo, tagReply)

	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- Requests abort after a fixed number of middleware.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	return repo
}

const abortLinkReply = `{"items":[{"req":"O-1","status":"implemented","how":"Aborts using abortIndex.","symbols":[{"id":"x/auth.Abort","role":"implements"}]}]}`

// TestVerifyNamesChangedReference is the gin-scale finding this
// mechanism exists for: Abort's own code never changes, only the
// package-level const it reads does -- `specpin verify` must still
// flag it, and name the real cause rather than leaving a function
// that looks untouched reported as plain "changed".
func TestVerifyNamesChangedReference(t *testing.T) {
	repo := setupAbortDoc(t)
	setAgentReply(t, repo, abortLinkReply)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	repo.Write("auth/auth.go", "package auth\n\nconst abortIndex = 31\n\nfunc Abort() int {\n\treturn abortIndex\n}\n")
	repo.Commit("lower abortIndex")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "abortIndex changed, not Abort itself") {
		t.Fatalf("expected the real cause named, got %s", out)
	}
}
