package drift

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/store"
)

// shallowClone creates a depth-1 clone of src (a full-history repo)
// into a fresh temp dir and returns its path. file:// forces git's
// network-style shallow-clone path even for a local source -- a
// plain local path can let git shortcut via hardlinks and ignore
// --depth, defeating the whole point of these tests.
func shallowClone(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	cmd := exec.Command("git", "clone", "-q", "--depth", "1", "file://"+src, dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone --depth 1: %v: %s", err, out)
	}
	return dst
}

// TestFillBlameSkipsBlameOnUnreachableCommitWithoutCrashing is the
// real scenario field-testing found: a CI checkout that never
// fetched back to the approved link set's commit used to make
// gitx.Blame fail outright, crashing specpin verify. It must instead
// report the real drift (codeindex never needed history) with no
// commits, rather than erroring.
func TestFillBlameSkipsBlameOnUnreachableCommitWithoutCrashing(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("widen codeTTL")

	shallow := shallowClone(t, r.Dir)

	rep, err := Verify(st, shallow)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("the drift itself is still detected without any history: got %v", req.State)
	}
	if len(req.Symbols) != 1 || len(req.Symbols[0].Commits) != 0 {
		t.Fatalf("want no commits (blame is unavailable), got %+v", req.Symbols)
	}
}

// TestVerifyReportsBlameUnavailableOncePerDoc checks the note lives
// on the doc, set a single time, not repeated per symbol or per
// requirement.
func TestVerifyReportsBlameUnavailableOncePerDoc(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("widen codeTTL")

	shallow := shallowClone(t, r.Dir)

	rep, err := Verify(st, shallow)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Docs) != 1 {
		t.Fatalf("want exactly one doc, got %d", len(rep.Docs))
	}
	if rep.Docs[0].BlameUnavailable == "" {
		t.Fatal("want BlameUnavailable set on the doc report")
	}
}

// storeAtShallow copies src's .specpin directory into shallow (a
// clone that, unlike a real repository, never has one of its own --
// .specpin is excluded from every commit) and opens a *store.Store
// rooted there. Unlike fillBlame and ExplainReport, which take an
// explicit root parameter precisely so they can be pointed at a
// different checkout than the store's own, checkDoc's own omission
// check has no such parameter -- it always uses st.Root, the same way
// st.Requirements or st.LinkItems do -- so proving it degrades
// correctly on a real shallow checkout needs a store genuinely rooted
// there, not just a different root string handed to one call.
func storeAtShallow(t *testing.T, src, shallow string) *store.Store {
	t.Helper()
	srcSpecpin := filepath.Join(src, store.DirName)
	dstSpecpin := filepath.Join(shallow, store.DirName)
	err := filepath.WalkDir(srcSpecpin, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcSpecpin, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(dstSpecpin, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(shallow)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// TestOmissionCheckSkippedOnUnreachableCommitWithoutCrashing is the
// same shallow-checkout scenario, for the omission check (G16):
// checkDoc gates it on the identical commit-reachability condition
// fillBlame does, so new exported code added since baseline simply
// isn't checked -- never a crash, and BlameUnavailable's own message
// now says so (a real field-testing find: a person seeing an empty
// Omitted list here had no way to tell "nothing new" from "this
// check could not run at all").
func TestOmissionCheckSkippedOnUnreachableCommitWithoutCrashing(t *testing.T) {
	_, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("limiter.go", "package x\n\nfunc RateLimit() bool {\n\tlimit := 100\n\treturn limit > 0\n}\n")
	r.Commit("add a rate limiter")

	shallow := shallowClone(t, r.Dir)
	st := storeAtShallow(t, r.Dir, shallow)

	rep, err := Verify(st, shallow)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Docs) != 1 {
		t.Fatalf("want exactly one doc, got %d", len(rep.Docs))
	}
	if len(rep.Docs[0].Omitted) != 0 {
		t.Fatalf("the omission check cannot run without history, want it skipped (not a wrong answer), got %+v", rep.Docs[0].Omitted)
	}
	if rep.Docs[0].BlameUnavailable == "" {
		t.Fatal("want BlameUnavailable set, naming the omission check as one of the unavailable things")
	}
}

// TestExplainDegradesOnUnreachableCommitInsteadOfRawGitError is the
// same shallow-checkout scenario, for --explain: BuildAt used to be
// called unconditionally on the approved commit, surfacing git's own
// raw error ("not a tree object") straight to the person running
// verify -- a real field-testing find, and a direct violation of this
// project's own "no internal names, no stack traces" rule. It must
// instead degrade to an "unsure" explanation with a plain-English
// reason, the same way "no commit recorded at all" already does.
func TestExplainDegradesOnUnreachableCommitInsteadOfRawGitError(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("widen codeTTL")

	shallow := shallowClone(t, r.Dir)

	rep, err := Verify(st, shallow)
	if err != nil {
		t.Fatal(err)
	}
	respond := func(string) (string, error) { t.Fatal("should never call the agent"); return "", nil }
	if err := ExplainReport(st, shallow, rep, respond, "fake", t0, 1, nil); err != nil {
		t.Fatalf("want a graceful degrade, not an error: %v", err)
	}
	req := reqByID(t, rep, "O-1")
	if req.Explanation == nil || req.Explanation.Verdict != Unsure {
		t.Fatalf("want an unsure explanation, got %+v", req.Explanation)
	}
	if !strings.Contains(req.Explanation.Why, "shallow checkout") {
		t.Fatalf("want a plain-English reason naming the real cause, got %q", req.Explanation.Why)
	}
}
