package gitx

// The files outside .specpin/ that specpin touches, and what the committed
// links need from git.

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"specpin.dev/specpin/internal/atomicfile"
)

// excluded keeps everything in .specpin/ out of git except the links. The
// folder itself can't be excluded: git doesn't look inside an excluded folder,
// so it could never take the links back in.
var excluded = []string{".specpin/*", "!.specpin/links/"}

// oldExcludes are the lines earlier versions wrote for the whole folder.
var oldExcludes = map[string]bool{"/.specpin/": true, ".specpin/": true, "/.specpin": true, ".specpin": true}

// EnsureSpecpinExcluded makes the repo's local exclude file
// (.git/info/exclude) keep .specpin/ out of git, apart from the committed
// links. git honours that file like .gitignore but never commits it. It
// reports whether the file was changed.
func EnsureSpecpinExcluded(root string) (bool, error) {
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
	const note = "# Added by specpin: docs and specs stay on this machine."
	var kept []string
	next, removed := 0, false // how much of excluded is there, in order
	for _, line := range strings.Split(strings.TrimRight(string(data), "\r\n"), "\n") {
		t := strings.TrimSpace(line)
		if oldExcludes[t] {
			removed = true
			continue
		}
		if next < len(excluded) && t == excluded[next] {
			next++
		}
		kept = append(kept, line)
	}
	if !removed && next == len(excluded) {
		return false, nil
	}
	var out []string
	for _, line := range kept { // write our lines anew, at the end and in order
		t := strings.TrimSpace(line)
		if t != note && t != "# Added by specpin: only the links are committed." && t != excluded[0] && t != excluded[1] {
			out = append(out, line)
		}
	}
	text := strings.Join(out, "\n")
	if text != "" {
		text += "\n"
	}
	text += "# Added by specpin: only the links are committed.\n" + strings.Join(excluded, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false, err
	}
	return true, atomicfile.Write(p, []byte(text), 0o644)
}

// EnsureAttribute adds line to the .gitattributes at the repo's root when it
// isn't there. It reports whether the file was changed.
func EnsureAttribute(root, line string) (bool, error) {
	p := filepath.Join(root, ".gitattributes")
	data, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	text := string(data)
	for _, l := range strings.Split(text, "\n") {
		if strings.Join(strings.Fields(l), " ") == line {
			return false, nil
		}
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += nl
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	return true, atomicfile.Write(p, []byte(text+line+nl), 0o644)
}

// Ignored reports whether git ignores path (from root, forward slashes).
func Ignored(root, path string) bool {
	_, err := run(root, "check-ignore", "-q", "--", path)
	return err == nil
}

// FilesAt lists the files under dir at commit, by their path from root.
func FilesAt(root, commit, dir string) ([]string, error) {
	out, err := runRaw(root, "ls-tree", "-r", "-z", "--name-only", "--full-tree", commit, "--", dir+"/")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
}

// Newest is the latest of commits by date. One this repo doesn't have only
// counts when it has none of them.
func Newest(root string, commits []string) string {
	var have []string
	for _, c := range commits {
		if CommitReachable(root, c) {
			have = append(have, c)
		}
	}
	switch {
	case len(have) == 0 && len(commits) > 0:
		return commits[0]
	case len(have) == 0:
		return ""
	case len(have) == 1:
		return have[0]
	}
	out, err := run(root, append([]string{"rev-list", "--no-walk=sorted"}, have...)...)
	if err != nil || out == "" {
		return have[0]
	}
	return strings.Fields(out)[0]
}

// FileCommits lists up to n commits on head's history that changed file,
// newest first.
func FileCommits(root, head, file string, n int) []string {
	return FilesCommits(root, head, []string{file}, n)
}

// FilesCommits is FileCommits for any of several files.
func FilesCommits(root, head string, files []string, n int) []string {
	if len(files) == 0 {
		return nil
	}
	out, err := run(root, append([]string{"log", "-n", strconv.Itoa(n), "--format=%H", head, "--"}, files...)...)
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}
