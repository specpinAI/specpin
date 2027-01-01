package gitx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestResolveTarget(t *testing.T) {
	origin, dir := newRepo(t), newRepo(t)
	at := time.Now()
	one := commitAt(t, origin, "one", at)
	gitIn(t, dir, "remote", "add", "origin", origin)
	gitIn(t, dir, "fetch", "-q", "origin")
	gitIn(t, dir, "reset", "-q", "--hard", "origin/main")
	two := commitAt(t, origin, "two", at)

	fetched := 0
	check := func(target, kind, commit string, wantErr error) {
		t.Helper()
		got, err := ResolveTarget(dir, "origin", target, func() { fetched++ })
		if !errors.Is(err, wantErr) || got.Commit != commit || (err == nil && got.Kind != kind) {
			t.Errorf("%s: %+v %v", target, got, err)
		}
	}
	check(one[:10], TargetCommit, one, nil)
	if fetched != 0 {
		t.Error("a commit git has needs no fetch")
	}
	check(two, TargetCommit, two, nil) // git gets it with one fetch
	three := commitAt(t, origin, "three", at)
	check("main", TargetBranch, three, nil)
	check("feature/none", "", "", ErrTargetNotFound)
	check("--upload-pack=x", "", "", ErrTargetNotFound)
	check("main:refs/heads/main", "", "", ErrTargetNotFound)
	check("ffffffff", "", "", ErrTargetNotFound)
	gitIn(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	check("main", "", "", ErrTargetNotFetched)

	gitIn(t, dir, "remote", "remove", "origin")
	gitIn(t, dir, "branch", "dev", one)
	check("dev", TargetBranch, one, nil)
	check("nope", "", "", ErrTargetNotFound)
}

func TestHeadDirtyAndFilesAt(t *testing.T) {
	dir := newRepo(t)
	if _, err := HeadCommit(dir); err == nil {
		t.Fatal("no commits yet")
	}
	head := commitAt(t, dir, "one", time.Now())
	if got, err := HeadCommit(dir); err != nil || got != head {
		t.Fatalf("%s %v", got, err)
	}
	links := filepath.Join(dir, ".specpin", "links")
	_ = os.MkdirAll(links, 0o755)
	_ = os.WriteFile(filepath.Join(links, "a.yaml"), []byte("a"), 0o644)
	if dirty, err := IsDirty(dir); err != nil || dirty {
		t.Fatalf("only an untracked file: %v %v", dirty, err)
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "links")
	_ = os.WriteFile(filepath.Join(links, "a.yaml"), []byte("b"), 0o644)
	if dirty, _ := IsDirty(dir); !dirty {
		t.Fatal("a changed link counts")
	}
	if dirty, _ := Dirty(dir); dirty {
		t.Fatal("but not when code is pinned to a commit")
	}
	if got, err := FilesAt(dir, "HEAD", ".specpin/links"); err != nil || len(got) != 1 || got[0] != ".specpin/links/a.yaml" {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := FilesAt(dir, head, ".specpin/links"); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if b, _ := ShowFileAt(dir, "HEAD", ".specpin/links/a.yaml"); string(b) != "a" {
		t.Fatalf("%q", b)
	}
}
