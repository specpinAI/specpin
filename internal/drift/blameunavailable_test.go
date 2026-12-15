package drift

import (
	"os/exec"
	"testing"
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
