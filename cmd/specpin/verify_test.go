package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/testrepo"
)

// setupVerifiedDoc builds on setupApprovedDocForLink: an approved doc
// (v1, O-1) over the otp module, linked and approved so there is a
// clean baseline ready for a test to disturb.
func setupVerifiedDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")
	return repo
}

func runVerify(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(append([]string{"verify"}, args...), &out, &out)
	return out.String(), err
}

func TestVerifyExitCodes(t *testing.T) {
	repo := setupVerifiedDoc(t)

	if _, err := runVerify(t); err != nil {
		t.Fatalf("a clean report should exit 0: %v", err)
	}

	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code")
	if _, err := runVerify(t); !errors.Is(err, errNeedsAttention) {
		t.Fatalf("a changed report should signal attention, got %v", err)
	}

	if _, err := runVerify(t, "extra-arg"); err == nil {
		t.Fatal("verify takes no positional args")
	} else {
		var u usageError
		if !errors.As(err, &u) {
			t.Fatalf("want a usage error, got %v", err)
		}
	}
}

// TestVerifyFailOnChangedIgnoresPreexistingPartialAndNotImplemented is
// G45's own motivating case: a baseline that already carries a
// not_implemented requirement makes a plain `specpin verify` exit
// non-zero forever, with no way to tell "nothing new happened" apart
// from "something actually drifted" -- exactly what a CI gate needs.
// `--fail-on changed` ignores it; the default ("attention") still
// flags it, unchanged from before this flag existed.
func TestVerifyFailOnChangedIgnoresPreexistingPartialAndNotImplemented(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, `{"items":[{"req":"O-1","status":"not_implemented","how":"Nothing checks this yet."}]}`)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	if _, err := runVerify(t); !errors.Is(err, errNeedsAttention) {
		t.Fatalf("default --fail-on attention should flag the baseline's own not_implemented requirement, got %v", err)
	}
	if out, err := runVerify(t, "--fail-on", "changed"); err != nil {
		t.Fatalf("--fail-on changed should ignore a pre-existing not_implemented requirement with nothing new since, got %v:\n%s", err, out)
	}
}

// TestVerifyFailOnChangedStillFlagsRealDrift: the flag narrows what
// counts, it does not turn verify into a no-op -- a genuine code
// change must still exit non-zero either way.
func TestVerifyFailOnChangedStillFlagsRealDrift(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code")

	if _, err := runVerify(t, "--fail-on", "changed"); !errors.Is(err, errNeedsAttention) {
		t.Fatalf("--fail-on changed should still flag a real change, got %v", err)
	}
}

// TestVerifyFailOnRejectsUnknownValue: a typo must fail fast as a
// usage error, not silently fall back to either behavior.
func TestVerifyFailOnRejectsUnknownValue(t *testing.T) {
	setupVerifiedDoc(t)
	if _, err := runVerify(t, "--fail-on", "bogus"); err == nil {
		t.Fatal("want a usage error for an unknown --fail-on value")
	} else {
		var u usageError
		if !errors.As(err, &u) {
			t.Fatalf("want a usage error, got %v", err)
		}
	}
}

func TestVerifyJSONSchema(t *testing.T) {
	setupVerifiedDoc(t)
	out, err := runVerify(t, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rep drift.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out)
	}
	if rep.Format != drift.Format {
		t.Fatalf("got format %d", rep.Format)
	}
	if rep.GeneratedAt.IsZero() || rep.Commit == "" {
		t.Fatalf("got %+v", rep)
	}
	if rep.Summary.OK != 1 {
		t.Fatalf("got summary %+v", rep.Summary)
	}
	if len(rep.Docs) != 1 || rep.Docs[0].Doc != "doc" || rep.Docs[0].LinkSet != 1 {
		t.Fatalf("got docs %+v", rep.Docs)
	}
	if len(rep.Docs[0].Requirements) != 1 || rep.Docs[0].Requirements[0].ID != "O-1" {
		t.Fatalf("got requirements %+v", rep.Docs[0].Requirements)
	}
}

func TestVerifyWritesCache(t *testing.T) {
	repo := setupVerifiedDoc(t)
	if _, err := runVerify(t); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "cache", "last-verify.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rep drift.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Summary.OK != 1 {
		t.Fatalf("cached report got summary %+v", rep.Summary)
	}
}

func TestVerifyDocFilter(t *testing.T) {
	repo := setupVerifiedDoc(t)

	// A second, unrelated doc with its own approved (but unlinked)
	// version, so it would otherwise show up in the report too.
	doc2 := filepath.Join(t.TempDir(), "doc2.md")
	os.WriteFile(doc2, []byte("# Doc2\n\n- Something else entirely.\n"), 0o644)
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"Something else entirely.","quote":"Something else entirely."}]}`)
	mustRun(t, "import", doc2)
	mustRun(t, "tag", "doc2")
	mustRun(t, "approve", "doc2")

	out, err := runVerify(t, "--doc", "doc")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Doc2") {
		t.Fatalf("--doc doc should not mention doc2:\n%s", out)
	}

	if _, err := runVerify(t, "--doc", "no-such-doc"); err == nil {
		t.Fatal("want an error for an unknown --doc")
	}
}

func TestVerifyNoLinksYet(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Commit("first")
	repo.Chdir(t)

	mustRun(t, "init")
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"A thing happens.","quote":"A thing happens."}]}`)
	doc := filepath.Join(t.TempDir(), "doc.md")
	os.WriteFile(doc, []byte("# Doc\n\n- A thing happens.\n"), 0o644)
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	out, err := runVerify(t)
	if err != nil {
		t.Fatalf("a never-linked doc should not need attention yet: %v", err)
	}
	if !strings.Contains(out, "specpin link doc") {
		t.Fatalf("expected guidance on what to run next:\n%s", out)
	}
}

func TestVerifyExplainFlag(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")

	setAgentReply(t, repo, `{"verdict":"drifted","agreed":"A code is 6 digits and can be verified.","built":"A code is now 8 digits and can be verified.","why":"The accepted length changed."}`)
	out, err := runVerify(t, "--explain")
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "drifted") || !strings.Contains(out, "The accepted length changed.") {
		t.Fatalf("expected the explanation in the output:\n%s", out)
	}

	// A second run with no more replies configured must not call the
	// agent again: the cached explanation is reused.
	setAgentReply(t, repo)
	out2, err := runVerify(t, "--explain")
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out2, "drifted (cached)") {
		t.Fatalf("expected a cached explanation on the second run:\n%s", out2)
	}
}

// TestVerifyExplainStillMatchesExcludedFromExitCode is G65's own
// motivating case (gin's tenth round): once a whole-function link
// (G53) makes several requirements share one hub function, a single
// harmless edit flags EVERY one of them "changed" even though
// --explain, correctly, judges each one still_matches -- but the
// exit code used to ignore that judgment entirely, so the mechanism
// meant to tell a harmless edit from a real one had no effect on the
// one thing a CI gate actually checks. state itself must stay
// "changed" (only ack clears it, D4/D5's own rule, untouched here) --
// only the exit code changes.
func TestVerifyExplainStillMatchesExcludedFromExitCode(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\tdebugLog()\n\treturn len(code) == 6\n}\n\nfunc debugLog() {}\n")
	repo.Commit("add a debug log line")

	setAgentReply(t, repo, `{"verdict":"still_matches","agreed":"A code is 6 digits and can be verified.","built":"A code is 6 digits and can be verified.","why":"Only a debug log line was added."}`)
	out, err := runVerify(t, "--explain")
	if err != nil {
		t.Fatalf("a cached still_matches verdict should clear the exit code, got %v:\n%s", err, out)
	}
	if !strings.Contains(out, "O-1 changed") {
		t.Fatalf("state itself must stay \"changed\" -- only ack clears it, not explain:\n%s", out)
	}
	if !strings.Contains(out, "still_matches") {
		t.Fatalf("the still_matches verdict should still be shown, not hidden:\n%s", out)
	}

	// A second run with no more replies configured must not call the
	// agent again: the cached explanation is reused, and the exit
	// code stays clear.
	setAgentReply(t, repo)
	if _, err := runVerify(t, "--explain"); err != nil {
		t.Fatalf("a cached still_matches verdict should still clear the exit code on a second run, got %v", err)
	}
}

func TestAckCLI(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")

	if _, err := runVerify(t); !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}

	var out bytes.Buffer
	if err := run([]string{"ack", "doc", "O-1"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "l2") {
		t.Fatalf("expected the new link set to be mentioned:\n%s", out.String())
	}

	if _, err := runVerify(t); err != nil {
		t.Fatalf("acking should clear the drift: %v", err)
	}
}

func TestRelinkCLI(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	// A second requirement so there's something to carry over.
	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."},
		{"id":"O-2","kind":"outcome","text":"A code can expire.","quote":"A code can expire."}
	]}`)
	doc2 := filepath.Join(t.TempDir(), "doc2.md")
	os.WriteFile(doc2, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n- A code can expire.\n"), 0o644)
	mustRun(t, "import", doc2, "--doc", "doc")
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	setAgentReply(t, repo, `{"items":[
		{"req":"O-1","status":"implemented","how":"Checks that a code is 6 digits long.","symbols":[{"id":"x/otp.Verify","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing expires a code yet.","symbols":[]}
	]}`)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	setAgentReply(t, repo, `{"items":[{"req":"O-1","status":"implemented","how":"Checks the code length differently now.","symbols":[{"id":"x/otp.Verify","role":"implements"}]}]}`)
	out := mustRun(t, "relink", "doc", "O-1")
	if !strings.Contains(out, "O-1") {
		t.Fatalf("got %s", out)
	}

	items := readLinkItems(t, repo, "doc", 2)
	byReq := map[string]bool{}
	for _, it := range items {
		byReq[it["req"].(string)] = true
	}
	if !byReq["O-1"] || !byReq["O-2"] {
		t.Fatalf("want both O-1 (relinked) and O-2 (carried over), got %v", items)
	}
}

func TestFixCLI(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")

	out := mustRun(t, "fix", "doc", "O-1", "--note", "please narrow it back to 6 digits")
	if !strings.Contains(out, "O-1") {
		t.Fatalf("got %s", out)
	}

	verifyOut, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(verifyOut, "fix requested on") {
		t.Fatalf("expected a fix-requested note in the output:\n%s", verifyOut)
	}

	// Reverting the code back to the baseline should clear the fix
	// request on its own, without ever acking anything.
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 6\n}\n")
	repo.Commit("revert back to 6 digits")

	verifyOut2, err := runVerify(t)
	if err != nil {
		t.Fatalf("a reverted change should go clean: %v", err)
	}
	if strings.Contains(verifyOut2, "fix requested") {
		t.Fatalf("the fix request should have cleared itself:\n%s", verifyOut2)
	}
}

func TestHookCLI(t *testing.T) {
	repo := setupVerifiedDoc(t)

	out := mustRun(t, "hook", "install")
	if !strings.Contains(out, "warn-only") {
		t.Fatalf("got %s", out)
	}
	data, err := os.ReadFile(filepath.Join(repo.Dir, ".git", "hooks", "pre-push"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "specpin verify --quiet") {
		t.Fatalf("got %q", data)
	}

	if err := run([]string{"hook", "install"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("installing again over our own hook should not refuse: %v", err)
	}

	out = mustRun(t, "hook", "uninstall")
	if !strings.Contains(out, "removed") {
		t.Fatalf("got %s", out)
	}
	if _, err := os.Stat(filepath.Join(repo.Dir, ".git", "hooks", "pre-push")); err == nil {
		t.Fatal("hook should be gone after uninstall")
	}
}

func TestApproveNewVersionReportsRelinkNeeds(t *testing.T) {
	repo := setupVerifiedDoc(t)

	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be checked quickly.","quote":"A code is 6 digits and can be checked quickly."},
		{"id":"O-2","kind":"outcome","text":"A code can expire.","quote":"A code can expire."}
	]}`)
	docV2 := filepath.Join(t.TempDir(), "doc-v2.md")
	os.WriteFile(docV2, []byte("# Doc\n\n- A code is 6 digits and can be checked quickly.\n- A code can expire.\n"), 0o644)
	mustRun(t, "import", docV2, "--doc", "doc")
	mustRun(t, "tag", "doc")

	out := mustRun(t, "approve", "doc")
	if !strings.Contains(out, "O-1 (changed)") || !strings.Contains(out, "O-2 (new)") {
		t.Fatalf("expected both relink needs reported:\n%s", out)
	}
	if !strings.Contains(out, "specpin link doc --only changed") {
		t.Fatalf("expected the exact command to run next:\n%s", out)
	}
}

func TestRemovedRequirementDroppedFromVerify(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."},
		{"id":"O-2","kind":"outcome","text":"A code can expire.","quote":"A code can expire."}
	]}`)
	docBoth := filepath.Join(t.TempDir(), "doc-both.md")
	os.WriteFile(docBoth, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n- A code can expire.\n"), 0o644)
	mustRun(t, "import", docBoth, "--doc", "doc")
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	setAgentReply(t, repo, `{"items":[
		{"req":"O-1","status":"implemented","how":"Checks that a code is 6 digits long.","symbols":[{"id":"x/otp.Verify","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing expires a code yet.","symbols":[]}
	]}`)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	// v3 drops O-2 entirely.
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."}]}`)
	docV3 := filepath.Join(t.TempDir(), "doc-v3.md")
	os.WriteFile(docV3, []byte("# Doc\n\n- A code is 6 digits and can be verified.\n"), 0o644)
	mustRun(t, "import", docV3, "--doc", "doc")
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	out, err := runVerify(t)
	if err != nil {
		t.Fatalf("a clean, fully-relinked doc should not need attention: %v", err)
	}
	if strings.Contains(out, "O-2") {
		t.Fatalf("a removed requirement should never appear in verify again:\n%s", out)
	}
}

// TestFullDocVersionCycle runs the full v1 -> v2 cycle D9 describes:
// import, tag, approve, link, approve links, a code change, verify,
// ack, a new doc version, tag, approve, link --only changed, approve
// links, verify clean again.
func TestFullDocVersionCycle(t *testing.T) {
	repo := setupApprovedDocForLink(t) // v1 imported, tagged, approved
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	if _, err := runVerify(t); err != nil {
		t.Fatalf("freshly linked doc should be clean: %v", err)
	}

	// A code change: Verify now accepts 8-digit codes.
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")

	if _, err := runVerify(t); !errors.Is(err, errNeedsAttention) {
		t.Fatal("the widened code should be reported as changed")
	}

	if err := run([]string{"ack", "doc", "O-1", "--note", "intentionally widened"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := runVerify(t); err != nil {
		t.Fatalf("acking the change should go clean: %v", err)
	}

	// A new doc version: O-1's wording changes, O-2 is added.
	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 to 8 digits and can be verified.","quote":"A code is 6 to 8 digits and can be verified."},
		{"id":"O-2","kind":"outcome","text":"A code can expire.","quote":"A code can expire."}
	]}`)
	docV2 := filepath.Join(t.TempDir(), "doc-v2.md")
	os.WriteFile(docV2, []byte("# Doc\n\n- A code is 6 to 8 digits and can be verified.\n- A code can expire.\n"), 0o644)
	mustRun(t, "import", docV2, "--doc", "doc")
	mustRun(t, "tag", "doc")

	approveOut := mustRun(t, "approve", "doc")
	if !strings.Contains(approveOut, "O-1 (changed)") || !strings.Contains(approveOut, "O-2 (new)") {
		t.Fatalf("got %s", approveOut)
	}

	if _, err := runVerify(t); !errors.Is(err, errNeedsAttention) {
		t.Fatal("the new doc version should be reported as stale/unlinked until relinked")
	}

	// O-1's wording changed (even though its already-acked code did
	// not), so --only changed sends it again too, alongside new O-2.
	setAgentReply(t, repo, `{"items":[
		{"req":"O-1","status":"implemented","how":"Checks that a code is 6 to 8 digits long.","symbols":[{"id":"x/otp.Verify","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing expires a code yet.","symbols":[]}
	]}`)
	mustRun(t, "link", "doc", "--only", "changed")
	mustRun(t, "approve", "doc", "--links")

	// O-2's honest not_implemented is a real, known gap -- it must
	// still need attention (a non-zero exit, a blocking pre-push hook)
	// and must not be confused with "nobody has linked this yet".
	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("O-2's not_implemented should still need attention: %v\n%s", err, out)
	}
	if !strings.Contains(out, "O-2 not_implemented:") || !strings.Contains(out, "Nothing expires a code yet.") {
		t.Fatalf("O-2 should show as not_implemented with its own how, not folded into unlinked: got %s", out)
	}
	if strings.Contains(out, "O-2 unlinked:") {
		t.Fatalf("O-2 is linked (status not_implemented), not unlinked: got %s", out)
	}
	if !strings.Contains(out, "1 not implemented.") {
		t.Fatalf("expected the summary line to count it separately from plain unlinked: got %s", out)
	}
}

// snapshotOutsideSpecpin returns a hash of every file in root except
// under .git and .specpin: path -> sha256 of its content.
func snapshotOutsideSpecpin(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel == ".git" || rel == ".specpin" {
				return filepath.SkipDir
			}
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		snap[rel] = string(h.Sum(nil))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestVerifyDoesNotWriteOutsideSpecpin(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")

	before := snapshotOutsideSpecpin(t, repo.Dir)

	setAgentReply(t, repo, `{"verdict":"drifted","agreed":"A code is 6 digits and can be verified.","built":"A code is now 8 digits and can be verified.","why":"The accepted length changed."}`)
	if _, err := runVerify(t, "--explain", "--json"); err != nil {
		if !errors.Is(err, errNeedsAttention) {
			t.Fatal(err)
		}
	}

	after := snapshotOutsideSpecpin(t, repo.Dir)
	if len(before) != len(after) {
		t.Fatalf("file count changed outside .specpin: before=%d after=%d", len(before), len(after))
	}
	for path, hash := range before {
		if after[path] != hash {
			t.Errorf("%s changed outside .specpin during verify", path)
		}
	}
}

func TestVerifyParallelFlagAccepted(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")

	// Only one requirement is changed here, so this does not exercise
	// real concurrency (internal/drift's own tests do, with plain Go
	// closures rather than agenttest's re-exec'd fake agent, whose
	// reply counter is not safe for concurrent subprocesses) -- this
	// just checks --parallel is accepted and plumbed through without
	// breaking the ordinary explain path.
	setAgentReply(t, repo, `{"verdict":"drifted","agreed":"A code is 6 digits and can be verified.","built":"A code is now 8 digits and can be verified.","why":"The accepted length changed."}`)
	out, err := runVerify(t, "--explain", "--parallel", "4")
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "drifted") {
		t.Fatalf("got %s", out)
	}
}

func TestVerifyGoldenAllClean(t *testing.T) {
	setupVerifiedDoc(t)
	out, err := runVerify(t)
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "verify_all_clean", out)
}

func TestVerifyGoldenChanged(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code to 8 digits")
	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	checkGolden(t, "verify_changed", out)
}

// TestVerifyGoldenMoved also covers G58: a pure rename (or a rename
// behind a thin wrapper) is, by construction, never a behavior
// change (checkSymbol only ever reports moved when the current body's
// own fingerprint already matches the baseline one exactly), so it
// must not trip the non-zero exit code a real behavior drift does --
// still visible in the report itself (checkGolden below), just not
// attention-worthy on its own.
func TestVerifyGoldenMoved(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n\nfunc VerifyCode(code string) bool {\n\treturn len(code) == 6\n}\n")
	repo.Commit("rename Verify to VerifyCode")
	out, err := runVerify(t)
	if err != nil {
		t.Fatalf("a pure rename should not need attention, got %v", err)
	}
	checkGolden(t, "verify_moved", out)
}

func TestVerifyGoldenMissing(t *testing.T) {
	repo := setupVerifiedDoc(t)
	repo.Write("otp/expiry.go", "package otp\n")
	repo.Commit("remove Verify")
	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	checkGolden(t, "verify_missing", out)
}

func TestVerifyGoldenStale(t *testing.T) {
	repo := setupVerifiedDoc(t)
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified quickly.","quote":"A code is 6 digits and can be verified quickly."}]}`)
	docV2 := filepath.Join(t.TempDir(), "doc-v2.md")
	os.WriteFile(docV2, []byte("# Doc\n\n- A code is 6 digits and can be verified quickly.\n"), 0o644)
	mustRun(t, "import", docV2, "--doc", "doc")
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	checkGolden(t, "verify_stale", out)
}

func TestVerifyGoldenTwoDocs(t *testing.T) {
	repo := setupVerifiedDoc(t)

	// A second doc, linked to its own function so the two docs' drift
	// is independent of each other.
	repo.Write("otp/confirm.go", "package otp\n\nfunc Confirm(code string) bool {\n\treturn len(code) == 6\n}\n")
	repo.Commit("add Confirm for doc2")
	doc2 := filepath.Join(t.TempDir(), "doc2.md")
	os.WriteFile(doc2, []byte("# Doc2\n\n- A second code is also 6 digits.\n"), 0o644)
	setAgentReply(t, repo, `{"requirements":[{"id":"O-1","kind":"outcome","text":"A second code is also 6 digits.","quote":"A second code is also 6 digits."}]}`)
	mustRun(t, "import", doc2)
	mustRun(t, "tag", "doc2")
	mustRun(t, "approve", "doc2")
	setAgentReply(t, repo, `{"items":[{"req":"O-1","status":"implemented","how":"Checks the second code is 6 digits.","symbols":[{"id":"x/otp.Confirm","role":"implements"}]}]}`)
	mustRun(t, "link", "doc2")
	mustRun(t, "approve", "doc2", "--links")

	// Disturb each doc's own code independently: doc's Verify is
	// deleted (missing); doc2's Confirm just changes (changed).
	repo.Write("otp/expiry.go", "package otp\n")
	repo.Write("otp/confirm.go", "package otp\n\nfunc Confirm(code string) bool {\n\treturn len(code) == 7\n}\n")
	repo.Commit("remove Verify, change Confirm")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	checkGolden(t, "verify_two_docs", out)
}
