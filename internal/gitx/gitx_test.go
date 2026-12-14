package gitx

import (
	"os"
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
