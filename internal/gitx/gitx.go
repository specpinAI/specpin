// Package gitx holds the few git calls SpecPin needs. It shells out to the
// git binary instead of linking a git library: the user already has git,
// and its answers (worktrees, submodules, odd configs) are the ones that
// count.
package gitx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrNotRepo means the directory is not inside a git work tree.
var ErrNotRepo = errors.New("not inside a git repository")

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// Root returns the top of the work tree that contains dir.
func Root(dir string) (string, error) {
	out, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", ErrNotRepo
	}
	return filepath.Clean(out), nil
}

// Head returns the full SHA of HEAD, or "" when the repo has no commits yet.
func Head(dir string) string {
	out, err := run(dir, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

// Exclude adds pattern to the repo's local exclude file (.git/info/exclude),
// which git honours like .gitignore but never commits. That keeps .specpin/
// out of the repo without changing a single tracked file.
// It reports whether the file was changed.
func Exclude(root, pattern string) (bool, error) {
	p, err := run(root, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	data, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == pattern {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false, err
	}
	var b strings.Builder
	b.Write(data)
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		b.WriteString("\n")
	}
	b.WriteString("# Added by specpin: docs and specs stay on this machine.\n")
	b.WriteString(pattern + "\n")
	return true, os.WriteFile(p, []byte(b.String()), 0o644)
}
