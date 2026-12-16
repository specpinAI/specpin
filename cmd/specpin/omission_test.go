package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVerifyFlagsOmittedCode is 0003 Round 7's real finding, verified
// end to end with the real CLI: new exported code added since the
// doc's approved baseline, that no approved link covers, is flagged
// by `specpin verify` and makes it exit non-zero -- a different kind
// of finding than a requirement drifting from what it once linked.
func TestVerifyFlagsOmittedCode(t *testing.T) {
	repo := setupVerifiedDoc(t)

	repo.Write("otp/limiter.go", "package otp\n\nfunc RateLimit() bool {\n\treturn true\n}\n")
	repo.Commit("add rate limiter")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "x/otp.RateLimit") {
		t.Fatalf("want the omitted symbol named, got %s", out)
	}
	if !strings.Contains(out, "1 omitted") {
		t.Fatalf("want the summary line to mention 1 omitted, got %s", out)
	}
}

// TestVerifyDoesNotFlagCoveredCode is the negative case: once the new
// symbol is actually linked (a new requirement, added and relinked
// through the real CLI flow), it is no longer an omission.
func TestVerifyDoesNotFlagCoveredCode(t *testing.T) {
	repo := setupVerifiedDoc(t)

	repo.Write("otp/limiter.go", "package otp\n\nfunc RateLimit() bool {\n\treturn true\n}\n")
	repo.Commit("add rate limiter")

	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."},
		{"id":"O-2","kind":"outcome","text":"Requests are rate limited.","quote":"Requests are rate limited."}
	]}`)
	docV2 := filepath.Join(t.TempDir(), "doc-v2.md")
	if err := os.WriteFile(docV2, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n- Requests are rate limited.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", docV2, "--doc", "doc")
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	setAgentReply(t, repo, `{"items":[{"req":"O-2","status":"implemented","how":"Limits requests.","symbols":[{"id":"x/otp.RateLimit","role":"implements"}]}]}`)
	mustRun(t, "link", "doc", "--only", "changed")
	mustRun(t, "approve", "doc", "--links")

	out, err := runVerify(t)
	if err != nil {
		t.Fatalf("want a clean verify once the new symbol is linked, got %v:\n%s", err, out)
	}
	if strings.Contains(out, "x/otp.RateLimit") {
		t.Fatalf("a linked symbol should not be flagged as omitted, got %s", out)
	}
}
