package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/agent/agenttest"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

// setupApprovedDocForLink builds a repo with a small OTP-like module
// (one func, one test) and a doc approved at v1 with one requirement,
// ready for `specpin link`. It returns the repo and the module's import
// path prefix used in symbol IDs.
func setupApprovedDocForLink(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 6\n}\n")
	repo.Write("otp/expiry_test.go", "package otp\n\nfunc TestVerify(t *testing.T) {}\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tagReply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."}]}`
	setAgentReply(t, repo, tagReply)

	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")
	return repo
}

func setAgentReply(t *testing.T, repo *testrepo.Repo, replies ...string) {
	t.Helper()
	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, replies...)}
	b, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, &out, &out); err != nil {
		t.Fatalf("specpin %v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

const linkReplyGood = `{"items":[{"req":"O-1","status":"implemented","how":"Checks that a code is 6 digits long.","symbols":[{"id":"x/otp.Verify","role":"implements"},{"id":"x/otp.TestVerify","role":"verifies"}]}]}`

func TestLinkHappyPath(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	checkGolden(t, "link_happy_path", mustRun(t, "link", "doc"))
}

func TestLinkNeedsApprovedDoc(t *testing.T) {
	repo := testrepo.New(t)
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	mustRun(t, "init")
	doc := filepath.Join(t.TempDir(), "doc.md")
	os.WriteFile(doc, []byte("# Doc\n\n- Something.\n"), 0o644)
	mustRun(t, "import", doc)

	var out bytes.Buffer
	err := run([]string{"link", "doc"}, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "no approved version") {
		t.Fatalf("got %v", err)
	}
}

func TestLinkRetryThenSave(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	bad := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x/otp.NoSuchSymbol","role":"implements"}]}]}`
	setAgentReply(t, repo, bad, linkReplyGood)

	var out bytes.Buffer
	if err := run([]string{"link", "doc"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "implemented") {
		t.Fatalf("expected the retry to succeed and report results:\n%s", out.String())
	}
}

func TestLinkRejectedTwiceSavesNothing(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	bad := `{"items":[]}`
	setAgentReply(t, repo, bad, bad)

	var out bytes.Buffer
	err := run([]string{"link", "doc"}, &out, &out)
	if err == nil || !strings.Contains(out.String(), "Nothing was saved") {
		t.Fatalf("err=%v out=%s", err, out.String())
	}

	linksDir := filepath.Join(repo.Dir, ".specpin", "docs", "doc", "links")
	if _, statErr := os.Stat(linksDir); statErr == nil {
		t.Fatal("a links/ directory should not exist after a rejected link set")
	}
}

func TestLinkPrintPromptAndFrom(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	_ = repo

	prompt := mustRun(t, "link", "doc", "--print-prompt")
	if !strings.Contains(prompt, "O-1") || !strings.Contains(prompt, "otp.Verify") {
		t.Fatalf("prompt is missing expected content:\n%s", prompt)
	}

	replyFile := filepath.Join(t.TempDir(), "reply.json")
	if err := os.WriteFile(replyFile, []byte(linkReplyGood), 0o644); err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "link_from_reply", mustRun(t, "link", "doc", "--from", replyFile))
}

func TestLinkOnlyChangedCarriesOver(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	// `approve <doc> --links` is L6, not yet built; approve the link set
	// directly in the store so this test stays self-contained to L5.
	approveLatestLinkSet(t, repo, "doc")

	// v2 of the doc: O-1 unchanged, O-2 added.
	doc := filepath.Join(t.TempDir(), "doc2.md")
	os.WriteFile(doc, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n- A code expires after 5 minutes.\n"), 0o644)
	setAgentReply(t, repo, `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."},
 {"id":"O-2","kind":"outcome","text":"A code expires after 5 minutes.","quote":"A code expires after 5 minutes."}
]}`)
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	// --print-prompt needs no agent call, so it directly shows exactly
	// what --only changed would send: O-2 as a requirement to link,
	// O-1 only inside the "previous links" context block, not as one of
	// the Requirements to link now.
	prompt := mustRun(t, "link", "doc", "--only", "changed", "--print-prompt")
	if strings.Contains(prompt, "- O-1 (") {
		t.Errorf("--only changed should not send the unchanged O-1 as a requirement to link:\n%s", prompt)
	}
	if !strings.Contains(prompt, "- O-2 (") {
		t.Errorf("--only changed should send the added O-2 as a requirement to link:\n%s", prompt)
	}

	setAgentReply(t, repo, `{"items":[{"req":"O-2","status":"not_implemented","how":"Nothing expires codes yet.","symbols":[]}]}`)
	out := mustRun(t, "link", "doc", "--only", "changed")
	if !strings.Contains(out, "O-1") || !strings.Contains(out, "otp.Verify") {
		t.Errorf("O-1's carried-over link should still appear in the final report:\n%s", out)
	}
	if !strings.Contains(out, "O-2") {
		t.Errorf("--only changed should report O-2:\n%s", out)
	}

	items := readLinkItems(t, repo, "doc", 2)
	byReq := map[string]bool{}
	for _, it := range items {
		byReq[it["req"].(string)] = true
	}
	if !byReq["O-1"] || !byReq["O-2"] {
		t.Fatalf("want both O-1 (carried over) and O-2 in the saved set, got %v", items)
	}
}

func TestAllowSecretsFlag(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	// Plant a real-looking secret in the code the outline will embed.
	repo.Write("otp/secret.go", "package otp\n\nconst awsKey = \"AKIAIOSFODNN7EXAMPLE\"\n")
	setAgentReply(t, repo, linkReplyGood)

	var out bytes.Buffer
	err := run([]string{"link", "doc"}, &out, &out)
	if err == nil || !strings.Contains(out.String(), "AWS access key") {
		t.Fatalf("expected a secret-detected refusal, got err=%v out=%s", err, out.String())
	}
	d, _ := store.Open(repo.Dir)
	doc, _ := d.Doc("doc")
	if len(doc.LinkSets) != 0 {
		t.Fatal("nothing should have been saved when a secret was detected")
	}

	// --allow-secrets lets the same call through.
	setAgentReply(t, repo, linkReplyGood)
	out.Reset()
	if err := run([]string{"link", "doc", "--allow-secrets"}, &out, &out); err != nil {
		t.Fatalf("--allow-secrets should let it through: %v\n%s", err, out.String())
	}
}

func TestLinkCommitFlagPinsToChosenCommit(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	older := gitx.Head(repo.Dir)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 6\n}\n\n// v2\n")
	repo.Commit("second")
	setAgentReply(t, repo, linkReplyGood)

	mustRun(t, "link", "doc", "--commit", older)

	data, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "doc", "doc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), older) {
		t.Fatalf("the proposed link set should be pinned to %s, got:\n%s", older, data)
	}
}

func TestLinksShow(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	checkGolden(t, "links_show", mustRun(t, "links", "doc"))
}

func TestLinksShowJSON(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	checkGolden(t, "links_show_json", mustRun(t, "links", "doc", "--json"))
}

func TestApproveLinksCLI(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	checkGolden(t, "approve_links", mustRun(t, "approve", "doc", "--links"))

	var out bytes.Buffer
	if err := run([]string{"approve", "doc", "--links"}, &out, &out); err == nil {
		t.Fatal("approving an already-approved link set should fail")
	}
}

func approveLatestLinkSet(t *testing.T, repo *testrepo.Repo, slug string) {
	t.Helper()
	st, err := store.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc(slug)
	if err != nil {
		t.Fatal(err)
	}
	ls := d.LatestLinkSet()
	if ls == nil {
		t.Fatal("no link set to approve")
	}
	approvedAt := now().UTC()
	ls.Status, ls.ApprovedAt, ls.ApprovedBy = store.LinkApproved, &approvedAt, "Aashish"
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
}

func readLinkItems(t *testing.T, repo *testrepo.Repo, slug string, k int) []map[string]any {
	t.Helper()
	p := filepath.Join(repo.Dir, ".specpin", "docs", slug, "links", fmt.Sprintf("l%d.json", k))
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f.Items
}
