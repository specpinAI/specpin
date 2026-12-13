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
	out, err := runRaw(dir, args...)
	return strings.TrimSpace(out), err
}

// runRaw is like run but does not trim the output. Some formats (git
// status --porcelain's leading status columns, for one) carry meaning in
// leading whitespace that TrimSpace would silently eat from the first
// line.
func runRaw(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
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

// User returns the name to credit for an action taken in root: git's
// user.name, falling back to $USER (or $USERNAME on Windows), then
// "unknown" if neither is set.
func User(root string) string {
	if name, err := run(root, "config", "user.name"); err == nil && name != "" {
		return name
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return "unknown"
}

// Dirty reports whether any tracked file (other than .specpin/) has
// uncommitted changes. Untracked files are ignored: a baseline only needs
// the code it's about to be committed, and most repos always have some
// untracked scratch file lying around.
func Dirty(root string) (bool, error) {
	out, err := runRaw(root, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 4 {
			continue
		}
		path := strings.TrimSpace(line[3:])
		path = strings.Trim(path, `"`)
		if old, new, ok := strings.Cut(path, " -> "); ok {
			// a rename: "old -> new"; either side outside .specpin counts.
			if isSpecpinPath(old) && isSpecpinPath(new) {
				continue
			}
			return true, nil
		}
		if isSpecpinPath(path) {
			continue
		}
		return true, nil
	}
	return false, nil
}

func isSpecpinPath(path string) bool {
	path = strings.Trim(path, `"`)
	return path == ".specpin" || strings.HasPrefix(path, ".specpin/")
}

// ListFilesAt lists every file that existed at commit, repo-relative with
// forward slashes, as git itself names them.
func ListFilesAt(root, commit string) ([]string, error) {
	out, err := run(root, "ls-tree", "-r", "--name-only", commit)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// ShowFileAt returns path's content as it was at commit.
func ShowFileAt(root, commit, path string) ([]byte, error) {
	out, err := runRaw(root, "show", commit+":"+path)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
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
