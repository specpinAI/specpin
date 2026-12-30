package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeURL(t *testing.T) {
	want := "github.com/acme/wallet-api"
	same := []string{
		"https://github.com/acme/wallet-api",
		"https://github.com/acme/wallet-api.git",
		"https://github.com/acme/wallet-api/",
		"https://GitHub.com/Acme/Wallet-API.git",
		"https://github.com:443/acme/wallet-api",
		"http://github.com/acme/wallet-api",
		"git@github.com:acme/wallet-api.git",
		"git@github.com:Acme/wallet-api",
		"ssh://git@github.com/acme/wallet-api.git",
		"ssh://git@github.com:22/acme/wallet-api",
		"https://x-access-token:ghs_SECRET123@github.com/acme/wallet-api.git",
		"https://user:p%40ss@github.com/acme/wallet-api",
		"https://ghp_SECRETTOKEN@github.com/acme/wallet-api",
		"  https://github.com/acme/wallet-api.git  ",
	}
	for _, in := range same {
		got, host := NormalizeURL(in)
		if got != want || host != "github.com" {
			t.Errorf("NormalizeURL(%q) = %q, %q", in, got, host)
		}
	}
	other := map[string]string{
		"https://gitlab.com/group/sub/project.git": "gitlab.com/group/sub/project",
		"https://git.acme.in:8443/team/app":        "git.acme.in:8443/team/app",
		"git@bitbucket.org:team/app.git":           "bitbucket.org/team/app",
		"/srv/git/app.git":                         "",
		`C:\code\app`:                              "",
		"file:///srv/git/app.git":                  "",
		"https://github.com/onlyowner":             "",
		"not a url":                                "",
	}
	for in, w := range other {
		if got, _ := NormalizeURL(in); got != w {
			t.Errorf("NormalizeURL(%q) = %q, want %q", in, got, w)
		}
	}
}

func TestStripCredentialsNeverLeaks(t *testing.T) {
	for _, in := range []string{
		"https://x-access-token:ghs_SECRET123@github.com/acme/x.git",
		"https://user:SECRET123@gitlab.com/acme/x",
		"https://SECRET123@github.com/acme/x",
		"ssh://deploy:SECRET123@git.acme.in/acme/x",
	} {
		out := StripCredentials(in)
		key, _ := NormalizeURL(in)
		if strings.Contains(out, "SECRET123") || strings.Contains(key, "SECRET123") {
			t.Errorf("credential survived: %q -> %q / %q", in, out, key)
		}
	}
	if got := StripCredentials("ssh://git@github.com/acme/x"); got != "ssh://git@github.com/acme/x" {
		t.Errorf("git@ on ssh is a user name, keep it: %q", got)
	}
}

func TestMatchRelease(t *testing.T) {
	cases := []struct {
		pat, br string
		ok      bool
	}{
		{"release/*", "release/1.2", true},
		{"release/*", "release/1.2/hotfix", false},
		{"release/**", "release/1.2/hotfix", true},
		{"release/*", "main", false},
		{"v*", "v2", true},
		{"release/*", "", false},
	}
	for _, c := range cases {
		if MatchRelease(c.pat, c.br) != c.ok {
			t.Errorf("MatchRelease(%q, %q) != %v", c.pat, c.br, c.ok)
		}
	}
}

// --- tests against real git repositories in temp folders ---

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// fileURL is a local folder as a file:// URL, on Windows too.
func fileURL(dir string) string {
	return "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
}

func newRepo(t *testing.T) string {
	t.Helper()
	needGit(t)
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	return dir
}

func commitAt(t *testing.T, dir, msg string, when time.Time) string {
	t.Helper()
	f := filepath.Join(dir, "f.txt")
	b, _ := os.ReadFile(f)
	_ = os.WriteFile(f, append(b, []byte(msg+"\n")...), 0o644)
	gitIn(t, dir, "add", "f.txt")
	d := when.Format(time.RFC3339)
	cmd := exec.Command("git", "commit", "-q", "-m", msg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_AUTHOR_DATE="+d, "GIT_COMMITTER_DATE="+d,
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v %s", err, out)
	}
	return gitIn(t, dir, "rev-parse", "HEAD")
}

func TestRemotesStripAndSort(t *testing.T) {
	dir := newRepo(t)
	gitIn(t, dir, "remote", "add", "upstream", "git@github.com:acme/wallet-api.git")
	gitIn(t, dir, "remote", "add", "origin", "https://x-access-token:ghs_SECRET123@github.com/me/wallet-api.git")
	rs, err := Remotes(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].Name != "origin" || rs[1].Name != "upstream" {
		t.Fatalf("got %+v", rs)
	}
	if strings.Contains(rs[0].URL, "SECRET") || rs[0].Key != "github.com/me/wallet-api" {
		t.Fatalf("origin not cleaned: %+v", rs[0])
	}
}

func TestRemotesInAPartialClone(t *testing.T) {
	dir := newRepo(t)
	gitIn(t, dir, "remote", "add", "origin", "https://github.com/acme/x")
	gitIn(t, dir, "config", "remote.origin.promisor", "true")
	gitIn(t, dir, "config", "remote.origin.partialclonefilter", "blob:none")
	if rs, err := Remotes(dir); err != nil || len(rs) != 1 || rs[0].Key != "github.com/acme/x" {
		t.Fatalf("got %+v, %v", rs, err)
	}
}

func TestRemotesInWorktree(t *testing.T) {
	dir := newRepo(t)
	commitAt(t, dir, "one", time.Now())
	gitIn(t, dir, "remote", "add", "origin", "https://github.com/acme/x")
	wt := filepath.Join(t.TempDir(), "wt")
	gitIn(t, dir, "worktree", "add", "-q", "-b", "feature", wt)
	rs, err := Remotes(wt)
	if err != nil || len(rs) != 1 || rs[0].Key != "github.com/acme/x" {
		t.Fatalf("worktree remotes: %+v %v", rs, err)
	}
	// The exclude line goes to the shared .git, once.
	if wrote, err := Exclude(wt, "/.specpin/"); err != nil || !wrote {
		t.Fatalf("first Exclude: %v %v", wrote, err)
	}
	if wrote, _ := Exclude(dir, "/.specpin/"); wrote {
		t.Fatal("second call from the main checkout wrote the line again")
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Fatal(".gitignore must never be created")
	}
}

func TestNotARepo(t *testing.T) {
	needGit(t)
	if _, err := Remotes(t.TempDir()); err != ErrNotRepo {
		t.Fatalf("want ErrNotRepo, got %v", err)
	}
}

func TestRootCommitShallow(t *testing.T) {
	src := newRepo(t)
	root := commitAt(t, src, "one", time.Now().Add(-2*time.Hour))
	commitAt(t, src, "two", time.Now().Add(-time.Hour))
	if got, err := RootCommit(src); err != nil || got != root {
		t.Fatalf("RootCommit = %q, %v; want %q", got, err, root)
	}
	shallow := filepath.Join(t.TempDir(), "shallow")
	gitIn(t, src, "clone", "-q", "--depth", "1", fileURL(src), shallow)
	got, err := RootCommit(shallow)
	if err != nil || got != "" {
		t.Fatalf("shallow clone must give no root commit and no error: %q %v", got, err)
	}
}

func TestCutPoint(t *testing.T) {
	dir := newRepo(t)
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	cut := commitAt(t, dir, "base", t0)
	gitIn(t, dir, "branch", "release/1.2")
	commitAt(t, dir, "later on main", t0.Add(48*time.Hour))
	gitIn(t, dir, "checkout", "-q", "release/1.2")
	commitAt(t, dir, "hotfix on release", t0.Add(72*time.Hour))
	c, at, err := CutPoint(dir, "release/1.2", "main")
	if err != nil || c != cut || !at.Equal(t0) {
		t.Fatalf("CutPoint = %s %s %v; want %s %s", c, at, err, cut, t0)
	}
	if br, _ := CurrentBranch(dir); br != "release/1.2" {
		t.Fatalf("CurrentBranch = %q", br)
	}
	if d := DefaultBranch(dir); d != "main" {
		t.Fatalf("DefaultBranch = %q", d)
	}
}

// The person's own copy of main is often behind, or was never checked out.
// The remote's copy decides then.
func TestCutPointUsesTheRemotesDefaultBranch(t *testing.T) {
	src := newRepo(t)
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	commitAt(t, src, "old", t0)
	dir := filepath.Join(t.TempDir(), "clone")
	gitIn(t, src, "clone", "-q", fileURL(src), dir)
	cut := commitAt(t, src, "newer", t0.Add(24*time.Hour))
	gitIn(t, src, "branch", "release/1.2")
	commitAt(t, src, "after the cut", t0.Add(48*time.Hour))
	gitIn(t, dir, "fetch", "-q")
	gitIn(t, dir, "checkout", "-q", "release/1.2")

	if c, _, err := CutPoint(dir, "release/1.2", "main"); err != nil || c != cut {
		t.Fatalf("with a local main that is behind: %s, %v; want %s", c, err, cut)
	}
	gitIn(t, dir, "branch", "-D", "main")
	if c, _, err := CutPoint(dir, "release/1.2", "main"); err != nil || c != cut {
		t.Fatalf("with no local main: %s, %v; want %s", c, err, cut)
	}
}

// What git says can repeat a remote's URL, with a token in it.
func TestErrorsNeverEchoAURL(t *testing.T) {
	dir := newRepo(t)
	if _, err := quiet(dir, "ls-remote", "https://SECRET123@127.0.0.1:1/x"); err == nil || strings.Contains(err.Error(), "SECRET123") {
		t.Fatalf("got %v", err)
	}
}

// A git submodule is its own repo: connected on its own, with its own remote.
func TestSubmoduleIsItsOwnRepo(t *testing.T) {
	lib := newRepo(t)
	commitAt(t, lib, "lib", time.Now())
	gitIn(t, lib, "remote", "add", "origin", "https://github.com/acme/lib")
	app := newRepo(t)
	commitAt(t, app, "app", time.Now())
	gitIn(t, app, "remote", "add", "origin", "https://github.com/acme/app")
	gitIn(t, app, "-c", "protocol.file.allow=always", "submodule", "add", "-q", fileURL(lib), "vendor/lib")
	sub := filepath.Join(app, "vendor", "lib")
	top, err := Root(sub)
	if err != nil || filepath.Clean(top) != filepath.Clean(sub) {
		// macOS temp dirs can resolve through /private; compare by suffix there
		if !strings.HasSuffix(top, filepath.Join("vendor", "lib")) {
			t.Fatalf("Root in a submodule = %q, %v", top, err)
		}
	}
	rs, err := Remotes(sub)
	if err != nil || len(rs) != 1 || rs[0].Key == "github.com/acme/app" {
		t.Fatalf("submodule remotes must be its own: %+v %v", rs, err)
	}
}
