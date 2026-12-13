package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func TestInitIsIdempotent(t *testing.T) {
	root := t.TempDir()
	if _, created, err := Init(root, AgentConfig{Name: "claude"}); err != nil || !created {
		t.Fatalf("first init: %v %v", created, err)
	}
	if _, created, err := Init(root, AgentConfig{Name: "codex"}); err != nil || created {
		t.Fatalf("second init: %v %v", created, err)
	}
	st, err := Open(filepath.Join(root))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := st.Config()
	if cfg.Agent.Name != "claude" || len(cfg.RepoID) != 16 {
		t.Fatalf("config changed or bad: %+v", cfg)
	}
}

func TestOpenWalksUp(t *testing.T) {
	root := t.TempDir()
	Init(root, AgentConfig{})
	sub := filepath.Join(root, "a", "b")
	os.MkdirAll(sub, 0o755)
	st, err := Open(sub)
	if err != nil || st.Root != root {
		t.Fatalf("got %v %v", st, err)
	}
	if _, err := Open(t.TempDir()); !errors.Is(err, ErrNoStore) {
		t.Fatalf("want ErrNoStore, got %v", err)
	}
}

func TestImportVersions(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	r, err := st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	if err != nil || !r.New || r.Version.N != 1 {
		t.Fatalf("first: %+v %v", r, err)
	}
	if r, _ = st.Import([]byte("# A\none"), "a", "", "functional", "a.md", t0); !r.Unchanged {
		t.Fatal("same text should be unchanged")
	}
	// Not approved yet: a new import replaces v1 instead of stacking v2.
	if r, _ = st.Import([]byte("# A\ntwo"), "a", "", "functional", "a.md", t0); !r.Replaced || r.Version.N != 1 {
		t.Fatalf("want v1 replaced, got %+v", r)
	}
	d, _ := st.Doc("a")
	d.Latest().Status = Approved
	st.SaveDoc(d)
	if r, _ = st.Import([]byte("# A\nthree"), "a", "", "functional", "a.md", t0); r.Version.N != 2 || r.Doc.Baseline().N != 1 {
		t.Fatalf("want v2 after approval, got %+v", r)
	}
	if d, _ := st.Doc("a"); len(d.Versions) != 2 {
		t.Fatalf("want 2 versions, got %d", len(d.Versions))
	}
}

func TestImportRefusesToOverwriteDamagedDoc(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("x"), "a", "A", "functional", "a.md", t0)
	os.WriteFile(filepath.Join(st.Dir, "docs", "a", "doc.json"), []byte("{broken"), 0o644)
	if _, err := st.Import([]byte("y"), "a", "A", "functional", "a.md", t0); err == nil {
		t.Fatal("import overwrote a damaged doc.json")
	}
}

func TestSourcesAreContentAddressed(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	h1, _ := st.PutSource([]byte("same"))
	h2, _ := st.PutSource([]byte("same"))
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("%s %s", h1, h2)
	}
	if b, _ := st.Source(h1); string(b) != "same" {
		t.Fatal("source round trip failed")
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Passwordless Login.md":         "passwordless-login",
		"Q3 Roadmap (final) v2.md":      "q3-roadmap-final-v2",
		"  --weird__name--.markdown":    "weird-name",
		"Notion Export 9f8e7d6c5b4a.md": "notion-export-9f8e7d6c5b4a",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlugifyStripsNotionID(t *testing.T) {
	cases := map[string]string{
		"Passwordless login 9f8e7d6c5b4a4f3e8d2c1b0a9f8e7d6c.md": "passwordless-login",
		"Passwordless login-9f8e7d6c5b4a4f3e8d2c1b0a9f8e7d6c.md": "passwordless-login",
		"Passwordless login 9F8E7D6C5B4A4F3E8D2C1B0A9F8E7D6C.md": "passwordless-login",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlugifyKeepsShortHex(t *testing.T) {
	if got := Slugify("release cafe.md"); got != "release-cafe" {
		t.Errorf("Slugify(%q) = %q, want %q", "release cafe.md", got, "release-cafe")
	}
}
