package main

import (
	"errors"
	"fmt"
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

// TestVerifyGroupsManyOmittedSymbolsFromOneFile is a real field-
// testing find: a generated (or wholesale-added) file dumping dozens
// of new exported funcs into the omitted list, one line each, buried
// whatever smaller, more likely load-bearing findings sat alongside
// them. More than omittedGroupThreshold symbols from the same file
// collapse into one summary line instead.
func TestVerifyGroupsManyOmittedSymbolsFromOneFile(t *testing.T) {
	repo := setupVerifiedDoc(t)

	var src strings.Builder
	src.WriteString("package otp\n\n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&src, "func Generated%d() bool {\n\treturn %d > 0\n}\n\n", i, i)
	}
	repo.Write("otp/generated.go", src.String())
	repo.Commit("add a generated file")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "5 symbols are new") {
		t.Fatalf("want the summary line to count all 5, got %s", out)
	}
	if strings.Contains(out, "x/otp.Generated2") || strings.Contains(out, "x/otp.Generated5") {
		t.Fatalf("individual symbols from the oversized file should be collapsed, not listed one by one, got %s", out)
	}
	if n := strings.Count(out, "otp/generated.go"); n != 1 {
		t.Fatalf("want exactly one collapsed line naming the file, got %d mentions in %s", n, out)
	}
	if !strings.Contains(out, "5 symbols (") {
		t.Fatalf("want the collapsed line to name the count, got %s", out)
	}
}

// TestVerifyAnnotatesOmittedSymbolWithPossibleNonGoal is G44's own
// end-to-end case (0003 Round N, H9): new, uncovered code that
// plainly matches a stated non-goal's own text is tied back to it in
// the human output, not just listed as generic omitted code.
func TestVerifyAnnotatesOmittedSymbolWithPossibleNonGoal(t *testing.T) {
	repo := setupVerifiedDoc(t)

	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."},
		{"id":"NG-1","kind":"nongoal","text":"Per-IP rate limiting is out of scope for this release.","quote":"Per-IP rate limiting is out of scope for this release."}
	]}`)
	docV2 := filepath.Join(t.TempDir(), "doc-v2.md")
	if err := os.WriteFile(docV2, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n- Per-IP rate limiting is out of scope for this release.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", docV2, "--doc", "doc")
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	setAgentReply(t, repo, `{"items":[{"req":"NG-1","status":"not_implemented","how":"Nothing rate limits anything."}]}`)
	mustRun(t, "link", "doc", "--only", "changed")
	mustRun(t, "approve", "doc", "--links")

	repo.Write("otp/limiter.go", "package otp\n\n// RateLimit limits requests per IP.\nfunc RateLimit() bool {\n\treturn true\n}\n")
	repo.Commit("add a rate limiter")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "may violate non-goal NG-1") {
		t.Fatalf("want the omitted symbol tied back to NG-1, got %s", out)
	}
}
