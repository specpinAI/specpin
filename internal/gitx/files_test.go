package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureSpecpinExcludedMigrates(t *testing.T) {
	dir := newRepo(t)
	p := filepath.Join(dir, ".git", "info", "exclude")
	if err := os.WriteFile(p, []byte("*.log\n# Added by specpin: docs and specs stay on this machine.\n/.specpin/\nmine/"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false} {
		if wrote, err := EnsureSpecpinExcluded(dir); err != nil || wrote != want {
			t.Fatalf("call %d: %v %v", i, wrote, err)
		}
	}
	b, _ := os.ReadFile(p)
	if got := string(b); got != "*.log\nmine/\n# Added by specpin: only the links are committed.\n.specpin/*\n!.specpin/links/\n" {
		t.Fatalf("got %q", got)
	}
	for _, f := range []string{".specpin/remote/rules.json", ".specpin/links/wallet.yaml", ".specpin/config.json"} {
		q := filepath.Join(dir, filepath.FromSlash(f))
		_ = os.MkdirAll(filepath.Dir(q), 0o755)
		_ = os.WriteFile(q, []byte("x"), 0o644)
	}
	if got := gitIn(t, dir, "status", "--porcelain", "-uall"); strings.TrimSpace(got) != "?? .specpin/links/wallet.yaml" {
		t.Fatalf("git sees\n%s", got)
	}
	// The wrong way round, the second line would win over the first.
	_ = os.WriteFile(p, []byte("!.specpin/links/\n.specpin/*\n"), 0o644)
	if wrote, _ := EnsureSpecpinExcluded(dir); !wrote || Ignored(dir, ".specpin/links/wallet.yaml") {
		t.Fatal("the order matters")
	}
}

func TestEnsureAttributeOnce(t *testing.T) {
	const line = ".specpin/links/** linguist-generated=true"
	for name, c := range map[string]struct{ before, after string }{
		"none":       {"", line + "\n"},
		"other":      {"*.png binary\n", "*.png binary\n" + line + "\n"},
		"no newline": {"*.png binary", "*.png binary\n" + line + "\n"},
		"windows":    {"*.png binary\r\n", "*.png binary\r\n" + line + "\r\n"},
		"there":      {"  .specpin/links/**   linguist-generated=true\n", "  .specpin/links/**   linguist-generated=true\n"},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, ".gitattributes")
		if c.before != "" {
			_ = os.WriteFile(p, []byte(c.before), 0o644)
		}
		wrote, err := EnsureAttribute(dir, line)
		if b, _ := os.ReadFile(p); err != nil || string(b) != c.after || wrote != (c.before != c.after) {
			t.Errorf("%s: %v %v %q", name, wrote, err, b)
		}
		if again, _ := EnsureAttribute(dir, line); again {
			t.Errorf("%s: written twice", name)
		}
	}
}

func TestNewestAndFileCommits(t *testing.T) {
	dir := newRepo(t)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := commitAt(t, dir, "one", at)
	b := commitAt(t, dir, "two", at.Add(time.Hour))
	gone := strings.Repeat("0", 40)
	for _, c := range []struct {
		in   []string
		want string
	}{{nil, ""}, {[]string{a}, a}, {[]string{a, b, gone}, b}, {[]string{b, a}, b}, {[]string{gone}, gone}} {
		if got := Newest(dir, c.in); got != c.want {
			t.Errorf("Newest(%v) = %s", c.in, got)
		}
	}
	if got := FileCommits(dir, "HEAD", "nothing.go", 5); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}
