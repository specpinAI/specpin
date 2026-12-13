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
