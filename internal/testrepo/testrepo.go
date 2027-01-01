// Package testrepo creates throwaway git repositories for tests, with a
// fixed author and committer so tests never read the real user's git
// config and never depend on it being set up a particular way.
package testrepo

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Repo is a temporary git repository.
type Repo struct {
	Dir string
	t   testing.TB
}

// New creates a temporary git repository with no commits yet. t is
// testing.TB, not *testing.T, so a benchmark (BenchmarkVerify, say)
// can build a fixture with it too; only Chdir needs a real *testing.T.
func New(t testing.TB) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := &Repo{Dir: t.TempDir(), t: t}
	r.git("-c", "init.defaultBranch=main", "init", "-q")
	return r
}

func (r *Repo) git(args ...string) string {
	r.t.Helper()
	return r.gitEnv(nil, args...)
}

func (r *Repo) gitEnv(env []string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=SpecPin Test",
		"GIT_AUTHOR_EMAIL=test@specpin.invalid",
		"GIT_COMMITTER_NAME=SpecPin Test",
		"GIT_COMMITTER_EMAIL=test@specpin.invalid",
		// Isolate from the real developer's global/system git config
		// (identity, signing, aliases, ...): a nonexistent path reads as
		// no config, not an error. Without this, something like
		// `git config user.name` here would leak the host's real
		// identity into a test that expects a clean slate.
		"GIT_CONFIG_GLOBAL="+filepath.Join(r.Dir, "unused-global-gitconfig"),
		"GIT_CONFIG_SYSTEM="+filepath.Join(r.Dir, "unused-system-gitconfig"),
	)
	cmd.Env = append(cmd.Env, env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		r.t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, errb.String())
	}
	return strings.TrimSpace(out.String())
}

// Write creates or overwrites a file in the repo. path uses forward
// slashes regardless of OS.
func (r *Repo) Write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.Dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// Commit stages every change and commits it, returning the new commit's
// full SHA.
func (r *Repo) Commit(msg string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

// CommitAt is Commit with a fixed time, for tests that compare dates.
func (r *Repo) CommitAt(msg string, at time.Time) string {
	r.t.Helper()
	r.git("add", "-A")
	d := at.Format(time.RFC3339)
	r.gitEnv([]string{"GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + d}, "commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

// Git runs any git command and returns its trimmed output.
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	return r.git(args...)
}

// Clone clones the repo into a folder of its own. Its origin is this one.
func (r *Repo) Clone(t testing.TB) *Repo {
	t.Helper()
	c := &Repo{Dir: filepath.Join(t.TempDir(), "clone"), t: t}
	r.git("clone", "-q", r.Dir, c.Dir)
	return c
}

// AddRemote adds a remote. Nothing is fetched from it.
func (r *Repo) AddRemote(name, url string) {
	r.t.Helper()
	r.git("remote", "add", name, url)
}

// Checkout switches to branch, creating it from HEAD when it doesn't exist.
func (r *Repo) Checkout(branch string) {
	r.t.Helper()
	if r.git("branch", "--list", branch) == "" {
		r.git("branch", branch)
	}
	r.git("checkout", "-q", branch)
}

// Remove git-removes a tracked file.
func (r *Repo) Remove(path string) {
	r.t.Helper()
	r.git("rm", "-q", filepath.ToSlash(path))
}

// SetConfig sets a local (repo-only) git config value, for tests that
// need to check behavior driven by it (gitx.User and `git config
// user.name`, for one).
func (r *Repo) SetConfig(key, value string) {
	r.t.Helper()
	r.git("config", key, value)
}

// Status returns the trimmed output of `git status --porcelain`, empty
// when the work tree is clean.
func (r *Repo) Status() string {
	r.t.Helper()
	return r.git("status", "--porcelain")
}

// Move git-moves a tracked file.
func (r *Repo) Move(from, to string) {
	r.t.Helper()
	r.git("mv", filepath.ToSlash(from), filepath.ToSlash(to))
}

// Chdir changes the process's working directory into the repo for the
// duration of the test, restoring it in t.Cleanup.
func (r *Repo) Chdir(t *testing.T) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(r.Dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(old); err != nil {
			t.Fatal(err)
		}
	})
}

// GoModule writes a minimal go.mod declaring modulePath.
func (r *Repo) GoModule(modulePath string) {
	r.Write("go.mod", fmt.Sprintf("module %s\n\ngo 1.22\n", modulePath))
}
