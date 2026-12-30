package projectfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	proj = "7d2c9e4a-1b3f-4c55-9a0e-2f6b8d1c3e70"
	repo = "0a91f3c2-6e4d-4b7a-8c15-d93e2b7f4a16"
)

func TestProjectFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := File{Project: proj, ProjectName: "Wallet", Repo: repo, GitHubRepoID: 812345678}
	if err := Write(dir, in); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, Name))
	if !strings.HasPrefix(string(b), "# specpin.yaml") || !strings.Contains(string(b), "version: 1") {
		t.Fatalf("unexpected file:\n%s", b)
	}
	got, warns, err := Read(dir)
	if err != nil || len(warns) != 0 {
		t.Fatalf("Read: %v %v", err, warns)
	}
	in.Version = 1
	if *got != in {
		t.Fatalf("round trip: got %+v want %+v", *got, in)
	}
	// No GitHub ID: the key is left out.
	_ = Write(dir, File{Project: proj, Repo: repo})
	b, _ = os.ReadFile(filepath.Join(dir, Name))
	if strings.Contains(string(b), "github_repo_id") {
		t.Fatalf("github_repo_id should be omitted:\n%s", b)
	}
}

func TestUnknownKeyWarns(t *testing.T) {
	b := []byte("version: 1\nproject: " + proj + "\nrepo: " + repo + "\nrol: backend\n")
	f, warns, err := Parse(b)
	if err != nil || f == nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], `line 4: unknown key "rol"`) {
		t.Fatalf("warnings: %v", warns)
	}
}

func TestBadFiles(t *testing.T) {
	cases := map[string]string{
		"version: 2\nproject: " + proj + "\nrepo: " + repo + "\n": "is version 2; update specpin",
		"project: " + proj + "\nrepo: " + repo + "\n":             "missing version",
		"version: 1\nproject: Wallet\nrepo: " + repo + "\n":       "line 2: project must be",
		"version: 1\nproject: " + proj + "\n":                     "repo must be",
		"version: 1\nproject: [a\n":                               "connect --force",
		"- a\n- b\n":                                              "expected keys",
		"":                                                        "empty",
		"version: one\nproject: " + proj + "\nrepo: " + repo:      "specpin.yaml line 1: ",
		"version: 1\n<<<<<<< HEAD\nproject: " + proj + "\n":       "specpin.yaml line ",
	}
	for in, want := range cases {
		_, _, err := Parse([]byte(in))
		var pe *ParseError
		if !errors.As(err, &pe) || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %v; want it to mention %q", in, err, want)
		}
	}
}

func TestNotConnected(t *testing.T) {
	if _, _, err := Read(t.TempDir()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

// The file is committed, so anyone who can push can change it.
func FuzzParse(f *testing.F) {
	f.Add([]byte("version: 1\nproject: " + proj + "\nrepo: " + repo + "\n"))
	f.Add([]byte("&a [*a, *a]"))
	f.Fuzz(func(t *testing.T, b []byte) {
		pf, _, err := Parse(b)
		if err != nil {
			return
		}
		out, err := Marshal(*pf)
		if err != nil {
			t.Fatal(err)
		}
		if again, _, err := Parse(out); err != nil || *again != *pf {
			t.Fatalf("doesn't survive a round trip: %+v, %+v, %v", pf, again, err)
		}
	})
}
