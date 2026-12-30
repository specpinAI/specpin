package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteSurvivesACrash(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	if err := Write(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := Rename
	Rename = func(string, string) error { return errors.New("power cut") }
	defer func() { Rename = old }()
	if err := Write(p, []byte("new"), 0o600); err == nil {
		t.Fatal("want the fake crash")
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "old" {
		t.Fatalf("the old file must survive: %q %v", b, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("temp files left behind: %v", left)
	}
}
