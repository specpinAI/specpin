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
	"regexp"
	"strconv"
	"strings"
)

// ErrNotRepo means the directory is not inside a git work tree.
var ErrNotRepo = errors.New("not inside a git repository")

// ErrCommitUnreachable means a commit this package was asked to look
// up history relative to is not actually present in the repository --
// the signature of a shallow checkout that never fetched back far
// enough, not an ordinary git failure. Blame and ChangedFiles both
// check for this with CommitReachable before running real git
// plumbing, so detecting it is deterministic and does not depend on
// matching git's own stderr text (which can vary by git version or
// locale).
var ErrCommitUnreachable = errors.New("commit is not reachable in this repository's history (a shallow checkout?); fetch more history to see this")

// CommitReachable reports whether commit actually exists as an object
// in root's repository -- false for a shallow checkout's history
// boundary, not a typo'd or unknown ref (ResolveCommit, used earlier
// at approve time, already catches that).
func CommitReachable(root, commit string) bool {
	_, err := run(root, "cat-file", "-e", commit)
	return err == nil
}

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

// Untracked lists paths (other than .specpin/) that git does not track
// at all, repo-relative with forward slashes. Unlike Dirty, it does not
// ignore these: a caller that is about to pin something (a baseline, a
// link set) to a commit uses this to warn when that commit may not be
// the whole story.
func Untracked(root string) ([]string, error) {
	out, err := runRaw(root, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "??") || len(line) < 4 {
			continue
		}
		path := strings.Trim(strings.TrimSpace(line[3:]), `"`)
		if isSpecpinPath(path) {
			continue
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// Commit is one entry from RecentCommits or Blame: enough to show a
// person which commit is which. A Commit with an empty SHA (Blame
// only) is a pseudo-commit standing in for uncommitted changes, not a
// real one.
type Commit struct {
	SHA     string `json:"sha"`
	Author  string `json:"author,omitempty"`
	Date    string `json:"date,omitempty"`
	Subject string `json:"subject"`
}

// Short returns SHA's first 7 characters, the usual short form.
func (c Commit) Short() string {
	if len(c.SHA) > 7 {
		return c.SHA[:7]
	}
	return c.SHA
}

// RecentCommits returns up to n commits reachable from HEAD, most
// recent first. It returns nil, not an error, when the repo has no
// commits yet.
func RecentCommits(root string, n int) ([]Commit, error) {
	out, err := run(root, "log", "-n", strconv.Itoa(n), "--date=short", "--pretty=format:%H%x1f%ad%x1f%s")
	if err != nil {
		if Head(root) == "" {
			return nil, nil
		}
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	var commits []Commit
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "\x1f", 3)
		if len(parts) != 3 {
			continue
		}
		commits = append(commits, Commit{SHA: parts[0], Date: parts[1], Subject: parts[2]})
	}
	return commits, nil
}

// ResolveCommit resolves ref (a full or short SHA, a branch, a tag, ...)
// to a full commit SHA, or a plain-English error if ref is not a commit
// in this repo.
func ResolveCommit(root, ref string) (string, error) {
	out, err := run(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%q is not a commit in this repo", ref)
	}
	return out, nil
}

// blameHeaderRe matches one of Blame's "%H\x1f%an\x1f%aI\x1f%s" header
// lines. git log -L also prints the patch body itself (diff/@@/context
// lines); none of those contain the \x1f separator, so this is enough
// to tell a real header from patch noise without parsing the patch.
var blameHeaderRe = regexp.MustCompile(`^([0-9a-f]{40})\x1f([^\x1f]*)\x1f([^\x1f]*)\x1f(.*)$`)

// hunkHeaderRe matches a unified diff hunk header's new-file side,
// "@@ -a,b +c,d @@" (b and d are omitted when they are 1).
var hunkHeaderRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// Blame returns, most recent first, every commit after base up to HEAD
// that touched lines start..end of file as it is at HEAD -- base
// itself is never included. If the working tree currently differs from
// HEAD in that same range, a pseudo-commit with an empty SHA and
// subject "uncommitted changes" is appended last.
func Blame(root, base, file string, start, end int) ([]Commit, error) {
	if !CommitReachable(root, base) {
		return nil, ErrCommitUnreachable
	}
	commits, err := blameRange(root, base, file, start, end)
	if err != nil {
		// -L can fail to trace a line's history across a rename, or any
		// other way git's similarity heuristics lose track of it; fall
		// back to the file's whole commit history over the same range
		// rather than reporting nothing.
		commits, err = blameWholeFile(root, base, file)
		if err != nil {
			return nil, err
		}
	}
	dirty, err := workingTreeTouchesRange(root, file, start, end)
	if err != nil {
		return nil, err
	}
	if dirty {
		commits = append(commits, Commit{Subject: "uncommitted changes"})
	}
	return commits, nil
}

func blameRange(root, base, file string, start, end int) ([]Commit, error) {
	out, err := runRaw(root, "log", "--format=%H\x1f%an\x1f%aI\x1f%s",
		fmt.Sprintf("-L%d,%d:%s", start, end, file), base+"..HEAD")
	if err != nil {
		return nil, err
	}
	return parseBlameHeaders(out), nil
}

func blameWholeFile(root, base, file string) ([]Commit, error) {
	out, err := runRaw(root, "log", "--format=%H\x1f%an\x1f%aI\x1f%s", base+"..HEAD", "--", file)
	if err != nil {
		return nil, err
	}
	return parseBlameHeaders(out), nil
}

func parseBlameHeaders(out string) []Commit {
	var commits []Commit
	for _, line := range strings.Split(out, "\n") {
		m := blameHeaderRe.FindStringSubmatch(line)
		if m == nil {
			continue // a patch/context line from -L's output, not a header
		}
		commits = append(commits, Commit{SHA: m[1], Author: m[2], Date: m[3], Subject: m[4]})
	}
	return commits
}

// workingTreeTouchesRange reports whether the working tree's current
// version of file differs from HEAD's in a way that overlaps
// start..end, using the new (working-tree) side of each diff hunk.
func workingTreeTouchesRange(root, file string, start, end int) (bool, error) {
	out, err := runRaw(root, "diff", "-U0", "HEAD", "--", file)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		m := hunkHeaderRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		hunkStart, _ := strconv.Atoi(m[1])
		hunkLen := 1
		if m[2] != "" {
			hunkLen, _ = strconv.Atoi(m[2])
		}
		if hunkLen == 0 {
			// A pure deletion has no new-side lines; treat it as a single
			// point right after where the deleted lines used to be.
			hunkLen = 1
		}
		if hunkStart <= end && start <= hunkStart+hunkLen-1 {
			return true, nil
		}
	}
	return false, nil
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

// ListFilesAtWithBlobHashes returns, for every file that existed at
// commit, its repo-relative path mapped to its git blob hash -- one
// call, so a cache lookup can check whether a file's content is
// already known before ever fetching that content (`ShowFileAt`,
// one subprocess per file, the real cost a cold BuildAt pays on a
// large repo).
func ListFilesAtWithBlobHashes(root, commit string) (map[string]string, error) {
	out, err := run(root, "ls-tree", "-r", commit)
	if err != nil {
		return nil, err
	}
	hashes := map[string]string{}
	if out == "" {
		return hashes, nil
	}
	for _, line := range strings.Split(out, "\n") {
		// "<mode> SP <type> SP <hash> TAB <path>"
		tab := strings.IndexByte(line, '\t')
		if tab < 0 {
			continue
		}
		fields := strings.Fields(line[:tab])
		if len(fields) != 3 {
			continue
		}
		hashes[line[tab+1:]] = fields[2]
	}
	return hashes, nil
}

// ChangedFiles returns the repo-relative paths (forward slashes) that
// differ between from and to -- either may be a commit or a ref like
// "HEAD".
func ChangedFiles(root, from, to string) ([]string, error) {
	if !CommitReachable(root, from) {
		return nil, ErrCommitUnreachable
	}
	out, err := run(root, "diff", "--name-only", from, to)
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
