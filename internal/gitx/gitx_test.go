package gitx

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/testrepo"
)

func TestDirtyDetectsModifiedTrackedFile(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	dirty, err := Dirty(r.Dir)
	if err != nil || dirty {
		t.Fatalf("clean tree: dirty=%v err=%v", dirty, err)
	}

	r.Write("main.go", "package main\n// changed\n")
	dirty, err = Dirty(r.Dir)
	if err != nil || !dirty {
		t.Fatalf("modified tracked file: dirty=%v err=%v", dirty, err)
	}
}

func TestDirtyIgnoresUntracked(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	if err := os.WriteFile(filepath.Join(r.Dir, "scratch.txt"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty, err := Dirty(r.Dir)
	if err != nil || dirty {
		t.Fatalf("untracked file should not count: dirty=%v err=%v", dirty, err)
	}
}

func TestApproveRecordsUser(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("main.go", "package main\n")
	r.Commit("first")

	if got := User(r.Dir); got != "Aashish" {
		t.Fatalf("got %q", got)
	}
}

func TestApproveUserFallback(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	// testrepo isolates its own git invocations (init, commit, ...) from
	// the host's global config, but User's `git config user.name` call
	// goes through gitx.run directly, which inherits this test process's
	// real environment. Isolate that too, or this test would see the
	// real developer's git identity instead of "unset".
	nonexistent := filepath.Join(t.TempDir(), "no-such-gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", nonexistent)
	t.Setenv("GIT_CONFIG_SYSTEM", nonexistent)

	// Now User should fall back to $USER/$USERNAME, then "unknown" once
	// those are cleared too.
	t.Setenv("USER", "alice")
	t.Setenv("USERNAME", "")
	if got := User(r.Dir); got != "alice" {
		t.Fatalf("want $USER fallback, got %q", got)
	}

	t.Setenv("USER", "")
	if got := User(r.Dir); got != "unknown" {
		t.Fatalf("want \"unknown\", got %q", got)
	}
}

func TestListAndShowFileAt(t *testing.T) {
	r := testrepo.New(t)
	r.Write("a.go", "package a\n")
	r.Write("sub/b.go", "package sub\n")
	old := r.Commit("first")

	r.Write("a.go", "package a\n\nconst X = 1\n")
	r.Write("c.go", "package a\n") // added after `old`
	r.Commit("second")

	files, err := ListFilesAt(r.Dir, old)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"a.go": true, "sub/b.go": true}
	if len(files) != len(want) {
		t.Fatalf("got %v", files)
	}
	for _, f := range files {
		if !want[f] {
			t.Errorf("unexpected file %q at old commit", f)
		}
	}

	data, err := ShowFileAt(r.Dir, old, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "package a\n" {
		t.Fatalf("got %q, want the content as of the old commit", data)
	}
}

func TestChangedFiles(t *testing.T) {
	r := testrepo.New(t)
	r.Write("a.go", "package a\n")
	r.Write("sub/b.go", "package sub\n")
	old := r.Commit("first")

	r.Write("a.go", "package a\n\nconst X = 1\n") // changed
	r.Write("c.go", "package a\n")                // added
	r.Commit("second")

	files, err := ChangedFiles(r.Dir, old, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"a.go": true, "c.go": true}
	if len(files) != len(want) {
		t.Fatalf("got %v", files)
	}
	for _, f := range files {
		if !want[f] {
			t.Errorf("unexpected changed file %q", f)
		}
	}
}

func TestChangedFilesNoneWhenIdentical(t *testing.T) {
	r := testrepo.New(t)
	r.Write("a.go", "package a\n")
	commit := r.Commit("first")

	files, err := ChangedFiles(r.Dir, commit, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("got %v, want none", files)
	}
}

func TestUntrackedListsNewFiles(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	if got, err := Untracked(r.Dir); err != nil || len(got) != 0 {
		t.Fatalf("clean tree: got %v, err %v", got, err)
	}

	r.Write("scratch.txt", "notes")
	got, err := Untracked(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "scratch.txt" {
		t.Fatalf("got %v, want [scratch.txt]", got)
	}
}

func TestUntrackedIgnoresSpecpinDir(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	if err := os.MkdirAll(filepath.Join(r.Dir, ".specpin", "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, ".specpin", "docs", "doc.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Untracked(r.Dir)
	if err != nil || len(got) != 0 {
		t.Fatalf(".specpin should not count: got %v, err %v", got, err)
	}
}

func TestRecentCommitsMostRecentFirst(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	first := r.Commit("first")
	r.Write("main.go", "package main\n// v2\n")
	second := r.Commit("second")

	commits, err := RecentCommits(r.Dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].SHA != second || commits[1].SHA != first {
		t.Fatalf("got %+v", commits)
	}
	if commits[0].Subject != "second" || commits[1].Subject != "first" {
		t.Fatalf("got %+v", commits)
	}
}

func TestRecentCommitsEmptyRepo(t *testing.T) {
	r := testrepo.New(t)
	commits, err := RecentCommits(r.Dir, 10)
	if err != nil || commits != nil {
		t.Fatalf("got %v, %v", commits, err)
	}
}

func TestResolveCommitAcceptsShortSHA(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	full := r.Commit("first")

	got, err := ResolveCommit(r.Dir, full[:7])
	if err != nil || got != full {
		t.Fatalf("got %q, %v, want %q", got, err, full)
	}
}

func TestResolveCommitRejectsBadRef(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Commit("first")

	if _, err := ResolveCommit(r.Dir, "not-a-real-ref"); err == nil {
		t.Fatal("want an error for a ref that doesn't exist")
	}
}

func TestBlameFindsTheCommit(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("f.go", "line1\nline2\nline3\nline4\nline5\n")
	base := r.Commit("first")
	r.Write("f.go", "line1\nCHANGED\nline3\nline4\nline5\n")
	middle := r.Commit("edit line 2")
	r.Write("f.go", "line1\nCHANGED\nline3\nline4\nALSO CHANGED\n")
	r.Commit("edit line 5")

	commits, err := Blame(r.Dir, base, "f.go", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].SHA != middle {
		t.Fatalf("got %+v, want only %q (line 2's commit)", commits, middle)
	}
}

func TestBlameIgnoresCommitsOutsideRange(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("f.go", "line1\nline2\nline3\nline4\nline5\n")
	base := r.Commit("first")
	r.Write("f.go", "line1\nCHANGED\nline3\nline4\nline5\n")
	r.Commit("edit line 2")
	r.Write("f.go", "line1\nCHANGED\nline3\nline4\nALSO CHANGED\n")
	r.Commit("edit line 5")

	// Line 2's commit must not show up when asking about line 5.
	commits, err := Blame(r.Dir, base, "f.go", 5, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range commits {
		if c.Subject == "edit line 2" {
			t.Fatalf("commit touching line 2 should not appear for a line-5 query: %+v", commits)
		}
	}
	if len(commits) != 1 || commits[0].Subject != "edit line 5" {
		t.Fatalf("got %+v", commits)
	}
}

func TestBlameBaseIsExclusive(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("f.go", "line1\nline2\nline3\n")
	base := r.Commit("first")
	r.Write("f.go", "line1\nCHANGED\nline3\n")
	r.Commit("edit line 2")

	// base's own introduction of line 1 must never be listed.
	commits, err := Blame(r.Dir, base, "f.go", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 0 {
		t.Fatalf("base itself should never be listed: got %+v", commits)
	}
}

func TestBlameUncommitted(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("f.go", "line1\nline2\nline3\n")
	base := r.Commit("first")
	r.Write("f.go", "line1\nCHANGED\nline3\n")
	committed := r.Commit("edit line 2")
	// An uncommitted edit, also on line 2.
	if err := os.WriteFile(filepath.Join(r.Dir, "f.go"), []byte("line1\nSTILL EDITING\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	commits, err := Blame(r.Dir, base, "f.go", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].SHA != committed {
		t.Fatalf("got %+v", commits)
	}
	last := commits[len(commits)-1]
	if last.SHA != "" || last.Subject != "uncommitted changes" {
		t.Fatalf("want a trailing uncommitted-changes pseudo-commit, got %+v", last)
	}
}

func TestBlameFallbackOnRename(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("old.go", "package x\n\nconst A = 1\nconst B = 2\nconst C = 3\n")
	base := r.Commit("first")
	// Renamed and drastically shortened in the same commit, so the old
	// line numbers (where B lived) no longer exist at HEAD at all --
	// git log -L has nothing to even attempt there and fails outright.
	r.Remove("old.go")
	r.Write("new.go", "package x\n")
	rename := r.Commit("rename and shrink")

	commits, err := Blame(r.Dir, base, "new.go", 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].SHA != rename {
		t.Fatalf("want the fallback whole-file log to find the rename commit: got %+v", commits)
	}
}

// TestBlameReturnsErrCommitUnreachableOnShallowCheckout is the real
// scenario field-testing found: a CI checkout that never fetched back
// to the approved link set's commit makes git log -L and the
// whole-file fallback both fail with a raw, hard-to-interpret error.
// Blame must recognize this specific case and return the sentinel
// instead.
func TestBlameReturnsErrCommitUnreachableOnShallowCheckout(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("f.go", "package x\n\nfunc F() {}\n")
	base := r.Commit("first")
	r.Write("f.go", "package x\n\nfunc F() {}\n// a later commit\n")
	r.Commit("second")

	shallow := t.TempDir()
	// file:// forces git's network-style shallow-clone path even for a
	// local source -- a plain local path can let git shortcut via
	// hardlinks and ignore --depth, defeating the whole point of this
	// test.
	cmd := exec.Command("git", "clone", "-q", "--depth", "1", "file://"+r.Dir, shallow)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone --depth 1: %v: %s", err, out)
	}

	if _, err := Blame(shallow, base, "f.go", 1, 1); !errors.Is(err, ErrCommitUnreachable) {
		t.Fatalf("got %v, want ErrCommitUnreachable", err)
	}
}

func TestDirtyIgnoresSpecpinDir(t *testing.T) {
	r := testrepo.New(t)
	r.Write("main.go", "package main\n")
	r.Write(".specpin/docs/x/doc.json", "{}")
	r.Commit("first")

	if err := os.WriteFile(filepath.Join(r.Dir, ".specpin", "docs", "x", "doc.json"), []byte(`{"changed":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty, err := Dirty(r.Dir)
	if err != nil || dirty {
		t.Fatalf(".specpin changes should not count: dirty=%v err=%v", dirty, err)
	}
}
