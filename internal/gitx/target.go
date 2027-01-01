package gitx

// What the release check needs: the commits to compare, and whether there is
// work that isn't in one yet. ResolveTarget is the only function in this
// package that touches the network, through git fetch.

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// The kinds of a Target.
const (
	TargetBranch = "branch"
	TargetCommit = "commit"
)

// Target is what a check compares with.
type Target struct {
	Name   string // as it was given
	Kind   string
	Commit string // the full SHA
}

// ErrTargetNotFound means the target is neither a branch on the remote nor a
// commit git knows. ErrTargetNotFetched means the remote couldn't be asked.
var (
	ErrTargetNotFound   = errors.New("target not found")
	ErrTargetNotFetched = errors.New("target not fetched")
)

var shaLike = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// ResolveTarget finds the commit to compare with. A SHA git knows is that
// commit, after one fetch when git doesn't have it yet. Anything else is a
// branch, fetched from remote first: its latest commit is what a merge of a
// pull request would meet. A repo without remotes is asked for a branch of its
// own. fetching, if set, is called before a branch is fetched.
func ResolveTarget(root, remote, target string, fetching func()) (Target, error) {
	t := Target{Name: target}
	ref := "refs/heads/" + target
	if _, err := quiet(root, "check-ref-format", ref); err != nil || strings.HasPrefix(target, "-") {
		return t, ErrTargetNotFound // so it can't be an option or a refspec either
	}
	remotes, err := Remotes(root)
	if err != nil {
		return t, err
	}
	if shaLike.MatchString(target) {
		if t.Commit = commitOf(root, target); t.Commit == "" && len(remotes) > 0 {
			_, _ = quiet(root, "fetch", "--quiet", remote)
			t.Commit = commitOf(root, target)
		}
		if t.Commit != "" {
			t.Kind = TargetCommit
			return t, nil
		}
	}
	t.Kind = TargetBranch
	if len(remotes) == 0 {
		if t.Commit = commitOf(root, ref); t.Commit == "" {
			return t, ErrTargetNotFound
		}
		return t, nil
	}
	if fetching != nil {
		fetching()
	}
	tracking := "refs/remotes/" + remote + "/" + target
	if _, err := quiet(root, "fetch", "--quiet", "--no-tags", remote, "+"+ref+":"+tracking); err != nil {
		if missingOnRemote(root, remote, ref) {
			return t, ErrTargetNotFound
		}
		return t, ErrTargetNotFetched
	}
	if t.Commit = commitOf(root, tracking); t.Commit == "" {
		return t, ErrTargetNotFetched
	}
	return t, nil
}

func commitOf(root, ref string) string {
	out, err := quiet(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return ""
	}
	return out
}

// missingOnRemote reports whether the remote answered and doesn't have ref.
// git ends with 2 then, and with another code when it couldn't ask.
func missingOnRemote(root, remote, ref string) bool {
	_, err := run(root, "ls-remote", "--exit-code", "--heads", remote, ref)
	var x *exec.ExitError
	return errors.As(err, &x) && x.ExitCode() == 2
}

// IsDirty reports whether a tracked file has uncommitted changes, the
// committed links included. Dirty leaves those out.
func IsDirty(root string) (bool, error) {
	out, err := run(root, "status", "--porcelain", "--untracked-files=no")
	return out != "", err
}

// HeadCommit is HEAD's full SHA, or an error in a repo without commits.
func HeadCommit(root string) (string, error) {
	if h := Head(root); h != "" {
		return h, nil
	}
	return "", fmt.Errorf("this repo has no commits yet")
}

// MergeBase is the commit where two commits' histories parted, or "" when
// they have none in common, or a shallow clone doesn't show it.
func MergeBase(root, a, b string) string {
	out, err := quiet(root, "merge-base", a, b)
	if err != nil {
		return ""
	}
	return out
}

// FilesBetween lists the files that differ between two commits, by their path
// from root.
func FilesBetween(root, from, to string) ([]string, error) {
	out, err := runRaw(root, "diff", "--name-only", "--no-renames", "-z", from, to, "--")
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
}
