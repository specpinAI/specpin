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

// setupTwoSymbolDoc builds a repo with two symbols in the same file,
// each linked to its own requirement, ready for a parse error to be
// introduced afterward.
func setupTwoSymbolDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("auth/auth.go", "package auth\n\nfunc Login() bool { return true }\n\nfunc Logout() bool { return true }\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tagReply := `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A user can log in.","quote":"log in"},
		{"id":"O-2","kind":"outcome","text":"A user can log out.","quote":"log out"}
	]}`
	setAgentReply(t, repo, tagReply)

	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- A user can log in.\n- A user can log out.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	linkReply := `{"items":[
		{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x/auth.Login","role":"implements"}]},
		{"req":"O-2","status":"implemented","how":"Logs the user out.","symbols":[{"id":"x/auth.Logout","role":"implements"}]}
	]}`
	setAgentReply(t, repo, linkReply)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")
	return repo
}

// TestVerifyGroupsRepeatedParseErrors is the real field-testing ask:
// a single broken file with symbols linked to several requirements
// used to repeat the identical parse-error line once per requirement.
// It must now be named once, with a count.
func TestVerifyGroupsRepeatedParseErrors(t *testing.T) {
	repo := setupTwoSymbolDoc(t)
	repo.Write("auth/auth.go", "package auth\n\nfunc Login() bool { <<<<<<< HEAD\n")
	repo.Commit("leftover merge conflict marker")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "2 requirement(s) affected by:") {
		t.Fatalf("expected a single grouped line naming both requirements, got:\n%s", out)
	}
	if strings.Count(out, "auth/auth.go:") > 1 {
		t.Fatalf("the parse error's file:line should appear once, not once per requirement:\n%s", out)
	}
}

// TestVerifyDoesNotGroupDifferentParseErrors checks the grouping is
// keyed on the exact error text: Login and Logout in two separate
// files, each broken its own way, produce two different errors, each
// affecting exactly one requirement -- neither should be grouped (a
// count of 1 would misreport as if the same break touched both).
func TestVerifyDoesNotGroupDifferentParseErrors(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("auth/login.go", "package auth\n\nfunc Login() bool { return true }\n")
	repo.Write("auth/logout.go", "package auth\n\nfunc Logout() bool { return true }\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A user can log in.","quote":"log in"},
		{"id":"O-2","kind":"outcome","text":"A user can log out.","quote":"log out"}
	]}`)
	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- A user can log in.\n- A user can log out.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	setAgentReply(t, repo, `{"items":[
		{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x/auth.Login","role":"implements"}]},
		{"req":"O-2","status":"implemented","how":"Logs the user out.","symbols":[{"id":"x/auth.Logout","role":"implements"}]}
	]}`)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	repo.Write("auth/login.go", "package auth\n\nfunc Login() bool { <<<<<<< HEAD\n")
	repo.Write("auth/logout.go", "package auth\n\nfunc Logout() bool { return 1 2 3\n")
	repo.Commit("two unrelated breaks")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(out, "requirement(s) affected by:") {
		t.Fatalf("each parse error affects only one requirement here; neither should be grouped, got:\n%s", out)
	}
}
