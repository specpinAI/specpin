package gitx

// What connect, pull and release check need from git: remotes, the first
// commit, and where a release branch left the default branch. Nothing here
// touches the network.

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Remote is one fetch remote, credentials already removed.
type Remote struct {
	Name string // "origin"
	URL  string // as configured, minus any user:password@
	Key  string // normalised: "github.com/acme/wallet-api"; "" if unreadable
	Host string // "github.com"
}

// quiet is run for commands that can meet a remote's URL. Its error never
// repeats what git said, because the URL in it may still hold a credential.
func quiet(dir string, args ...string) (string, error) {
	out, err := run(dir, args...)
	if err == nil {
		return out, nil
	}
	if _, rerr := Root(dir); rerr != nil {
		return "", ErrNotRepo
	}
	return "", fmt.Errorf("git %s failed", args[0])
}

// A partial clone adds its filter at the end: "origin <url> (fetch) [blob:none]".
var remoteLine = regexp.MustCompile(`^(\S+)\s+(\S+)\s+\(fetch\)(?:\s+\[.*\])?$`)

// Remotes lists fetch remotes, sorted by name with origin first.
func Remotes(dir string) ([]Remote, error) {
	out, err := quiet(dir, "remote", "-v")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var rs []Remote
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		m := remoteLine.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		clean := StripCredentials(m[2])
		key, host := NormalizeURL(clean)
		rs = append(rs, Remote{Name: m[1], URL: clean, Key: key, Host: host})
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if (rs[i].Name == "origin") != (rs[j].Name == "origin") {
			return rs[i].Name == "origin"
		}
		return rs[i].Name < rs[j].Name
	})
	return rs, nil
}

// StripCredentials removes user:password@ (or token@) from an http(s) or
// ssh:// URL. CI checkouts often carry a token there; it must never reach a
// request, a file or a log line. scp-style "git@host:path" is left alone:
// "git" is a user name, not a secret.
func StripCredentials(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		slash := strings.IndexByte(rest, '/')
		hostPart := rest
		if slash >= 0 {
			hostPart = rest[:slash]
		}
		if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
			user := hostPart[:at]
			scheme := strings.ToLower(raw[:i])
			// Keep a bare "git@" on ssh: it's the account name, never a secret.
			if strings.HasPrefix(scheme, "ssh") && user == "git" {
				return raw
			}
			return raw[:i+3] + rest[at+1:]
		}
	}
	return raw
}

var scpLike = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?([A-Za-z0-9.-]+):([^/].*)$`)

// NormalizeURL turns any common remote form into "host/owner/name": lower
// case, no scheme, no user, no default port, no .git, no trailing slash.
// It strips credentials itself too, so it is safe on raw input. Returns
// "" when it can't read the URL (a local path, for example).
func NormalizeURL(raw string) (key, host string) {
	raw = StripCredentials(raw)
	var p string
	switch {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", ""
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return "", "" // file:// and friends
		}
		host = strings.ToLower(u.Hostname())
		if port := u.Port(); port != "" && !defaultPort(u.Scheme, port) {
			host += ":" + port
		}
		p = u.Path
	case scpLike.MatchString(raw) && !looksLikeWindowsPath(raw):
		m := scpLike.FindStringSubmatch(raw)
		host, p = strings.ToLower(m[1]), m[2]
	default:
		return "", ""
	}
	p = strings.Trim(p, "/")
	p = strings.TrimSuffix(p, ".git")
	p = strings.Trim(p, "/")
	if host == "" || p == "" || !strings.Contains(p, "/") {
		return "", ""
	}
	return host + "/" + strings.ToLower(p), host
}

func defaultPort(scheme, port string) bool {
	switch strings.ToLower(scheme) {
	case "https":
		return port == "443"
	case "http":
		return port == "80"
	case "ssh", "git+ssh", "ssh+git":
		return port == "22"
	case "git":
		return port == "9418"
	}
	return false
}

func looksLikeWindowsPath(s string) bool {
	return len(s) > 2 && s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

// IsShallow reports whether this is a shallow clone.
func IsShallow(dir string) (bool, error) {
	out, err := quiet(dir, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return false, err
	}
	return out == "true", nil
}

// RootCommit is the oldest root commit of HEAD, or "" in a shallow clone or
// an empty repo. Only used for repos outside GitHub.
func RootCommit(dir string) (string, error) {
	if shallow, err := IsShallow(dir); err != nil || shallow {
		return "", err
	}
	out, err := quiet(dir, "rev-list", "--max-parents=0", "HEAD")
	if err != nil {
		return "", nil // no commits yet
	}
	lines := strings.Fields(out)
	if len(lines) == 0 {
		return "", nil
	}
	// rev-list prints newest first; the last is the oldest root.
	return lines[len(lines)-1], nil
}

// CurrentBranch is the checked-out branch, or "" on a detached HEAD.
func CurrentBranch(dir string) (string, error) {
	out, err := quiet(dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		if errors.Is(err, ErrNotRepo) {
			return "", err
		}
		return "", nil
	}
	return out, nil
}

// DefaultBranch guesses the default branch: origin/HEAD if set, else main,
// else master. The server's repos.default_branch wins when it is known.
func DefaultBranch(dir string) string {
	if out, err := quiet(dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil && out != "" {
		return strings.TrimPrefix(out, "origin/")
	}
	for _, b := range []string{"main", "master"} {
		if _, err := quiet(dir, "rev-parse", "--verify", "--quiet", b); err == nil {
			return b
		}
	}
	return ""
}

// CutPoint is where a release branch left the default branch: their
// merge-base and that commit's time. No tags or setup needed. The remote's
// copy of the default branch is asked first: a local one is often behind, or
// was never checked out.
func CutPoint(dir, release, base string) (commit string, at time.Time, err error) {
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		if commit, err = quiet(dir, "merge-base", "refs/heads/"+release, ref); err == nil && commit != "" {
			break
		}
	}
	if err != nil || commit == "" {
		return "", time.Time{}, fmt.Errorf("couldn't find where %s left %s", release, base)
	}
	ts, err := quiet(dir, "show", "-s", "--format=%ct", commit)
	if err != nil {
		return "", time.Time{}, err
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return "", time.Time{}, err
	}
	return commit, time.Unix(sec, 0).UTC(), nil
}

// MatchRelease reports whether branch matches a pattern like "release/*". A *
// stops at the next "/", and a pattern ending in "/**" matches every name
// below it. The server uses the same rule. It is path.Match, not
// filepath.Match, so Windows gives the same answer.
func MatchRelease(pattern, branch string) bool {
	if branch == "" || pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, "/**") {
		return strings.HasPrefix(branch, strings.TrimSuffix(pattern, "**"))
	}
	ok, err := path.Match(pattern, branch)
	return err == nil && ok
}
