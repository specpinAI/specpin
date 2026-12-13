package main

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Run `go test ./cmd/specpin -update` to create or rewrite golden files
// after a deliberate output change. Read the diff before committing it.
var updateGolden = flag.Bool("update", false, "update golden files in testdata/golden")

// pkgDir is this package's directory, captured before any test can chdir
// into a throwaway repo (several tests do, to run the CLI there).
// testdata/golden is always resolved relative to this, never to cwd.
var pkgDir = func() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}()

var shaRe = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)

// dateRe matches the "2 Jan 2006" style dates this CLI prints (see
// cmdApprove, describe). Kept specific so it doesn't eat unrelated text.
var dateRe = regexp.MustCompile(`\b\d{1,2} (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) \d{4}\b`)

// checkGolden compares got against testdata/golden/<name>.txt, after
// replacing every literal string in scrub (for example a temp repo path)
// with "<tmp>", and scrubbing commit SHAs and dates so a run on another
// machine or another day still matches.
func checkGolden(t *testing.T, name, got string, scrub ...string) {
	t.Helper()
	for _, s := range scrub {
		if s == "" {
			continue
		}
		got = strings.ReplaceAll(got, s, "<tmp>")
		got = strings.ReplaceAll(got, filepath.ToSlash(s), "<tmp>")
	}
	got = shaRe.ReplaceAllString(got, "<sha>")
	got = dateRe.ReplaceAllString(got, "<date>")

	path := filepath.Join(pkgDir, "testdata", "golden", name+".txt")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden file %s: %v (run `go test ./cmd/specpin -update` to create it)", path, err)
	}
	if got != string(want) {
		t.Errorf("%s does not match golden file %s\n--- got ---\n%s\n--- want ---\n%s", name, path, got, string(want))
	}
}
