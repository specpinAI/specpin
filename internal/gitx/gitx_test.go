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
