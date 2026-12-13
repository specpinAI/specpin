package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestImportRejectsDocx(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	data := append([]byte("PK\x03\x04"), []byte("fake docx bytes for testing")...)
	if _, err := st.Import(data, "a", "A", "functional", "a.docx", t0); !errors.Is(err, ErrNotText) {
		t.Fatalf("got %v", err)
	}
}

func TestImportRejectsPDF(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	data := append([]byte("%PDF-1.4\n"), []byte("fake pdf bytes")...)
	if _, err := st.Import(data, "a", "A", "functional", "a.pdf", t0); !errors.Is(err, ErrNotText) {
		t.Fatalf("got %v", err)
	}
}

func TestImportRejectsInvalidUTF8(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	data := []byte("# Title\n\xff\xfe invalid bytes")
	if _, err := st.Import(data, "a", "A", "functional", "a.md", t0); !errors.Is(err, ErrNotText) {
		t.Fatalf("got %v", err)
	}
}

func TestImportRejectsNUL(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	data := []byte("# Title\x00with a nul byte")
	if _, err := st.Import(data, "a", "A", "functional", "a.md", t0); !errors.Is(err, ErrNotText) {
		t.Fatalf("got %v", err)
	}
}

func TestImportCRLFSameAsLF(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	if _, err := st.Import([]byte("# A\none\n"), "a", "A", "functional", "a.md", t0); err != nil {
		t.Fatal(err)
	}
	r, err := st.Import([]byte("# A\r\none\r\n"), "a", "", "functional", "a.md", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Unchanged {
		t.Fatalf("CRLF version should hash the same as LF, got %+v", r)
	}
}

func TestImportStripsBOM(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	bom := []byte{0xEF, 0xBB, 0xBF}
	r, err := st.Import(append(bom, []byte("# A\none\n")...), "a", "A", "functional", "a.md", t0)
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.Source(r.Version.Source)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(src, bom) {
		t.Fatalf("BOM should have been stripped, got %q", src)
	}
	if !strings.HasPrefix(string(src), "# A") {
		t.Fatalf("got %q", src)
	}
}

func TestReimportBaselineDropsDraft(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	d, _ := st.Doc("a")
	d.Latest().Status = Approved
	st.SaveDoc(d)

	st.Import([]byte("# A\ntwo"), "a", "", "functional", "a.md", t0) // v2 draft
	r, err := st.Import([]byte("# A\none"), "a", "", "functional", "a.md", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Unchanged || r.DroppedDraft != 2 || r.Version.N != 1 {
		t.Fatalf("got %+v", r)
	}
	d, _ = st.Doc("a")
	if len(d.Versions) != 1 {
		t.Fatalf("want the draft removed, got %d versions", len(d.Versions))
	}
}

func TestReimportBaselineNoDraft(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	d, _ := st.Doc("a")
	d.Latest().Status = Approved
	st.SaveDoc(d)

	// Re-importing the baseline itself with no draft on top: ordinary
	// "unchanged", not a dropped draft.
	r, err := st.Import([]byte("# A\none"), "a", "", "functional", "a.md", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Unchanged || r.DroppedDraft != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestLinkItemsRoundTrip(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	items := []LinkItem{
		{Req: "O-1", Status: Implemented, How: "Does the thing.", Symbols: []SymbolRef{
			{ID: "x.F", Role: Implements, File: "f.go", Lines: [2]int{1, 3}, Fingerprint: "abc"},
		}},
		{Req: "NG-1", Status: NotApplicable, How: "Out of scope."},
	}
	if err := st.SaveLinkItems("a", 1, 1, items); err != nil {
		t.Fatal(err)
	}
	got, err := st.LinkItems("a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Req != "O-1" || got[0].Symbols[0].Fingerprint != "abc" {
		t.Fatalf("got %+v", got)
	}
}

func TestDocLinkSetHelpers(t *testing.T) {
	d := &Doc{Slug: "a", LinkSets: []LinkSetMeta{
		{K: 1, Status: LinkApproved},
		{K: 2, Status: LinkProposed},
	}}
	if latest := d.LatestLinkSet(); latest == nil || latest.K != 2 {
		t.Fatalf("got %+v", latest)
	}
	if approved := d.ApprovedLinkSet(); approved == nil || approved.K != 1 {
		t.Fatalf("got %+v", approved)
	}

	none := &Doc{Slug: "b"}
	if none.LatestLinkSet() != nil || none.ApprovedLinkSet() != nil {
		t.Fatal("a doc with no link sets should return nil from both")
	}
}

func TestDecisionsAppendAndRead(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	if decs, err := st.Decisions(); err != nil || decs != nil {
		t.Fatalf("a missing log should read as nil, not an error: %v %v", decs, err)
	}
	if err := st.AppendDecision(Decision{At: t0, By: "Aashish", Kind: "approve_links", Doc: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendDecision(Decision{At: t0, By: "Aashish", Kind: "ack", Doc: "a", Req: "O-1",
		Symbols: []FingerprintChange{{ID: "x.F", From: "aaa", To: "bbb"}}, Note: "test-only change"}); err != nil {
		t.Fatal(err)
	}
	decs, err := st.Decisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(decs) != 2 || decs[0].Kind != "approve_links" || decs[1].Kind != "ack" || decs[1].Symbols[0].To != "bbb" {
		t.Fatalf("got %+v", decs)
	}
}

func TestSetParent(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	st.Import([]byte("# B\none"), "b", "B", "functional", "b.md", t0)

	if err := st.SetParent("b", "a"); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Doc("b")
	if d.Parent != "a" {
		t.Fatalf("got %q", d.Parent)
	}

	if err := st.SetParent("b", ""); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Doc("b")
	if d.Parent != "" {
		t.Fatalf("want cleared, got %q", d.Parent)
	}
}

func TestParentMustExist(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	if err := st.SetParent("a", "no-such-doc"); !errors.Is(err, ErrNoDoc) {
		t.Fatalf("got %v", err)
	}
}

func TestParentCycleRejected(t *testing.T) {
	st, _, _ := Init(t.TempDir(), AgentConfig{})
	st.Import([]byte("# A\none"), "a", "A", "functional", "a.md", t0)
	st.Import([]byte("# B\none"), "b", "B", "functional", "b.md", t0)

	// a -> a: a direct self-cycle.
	if err := st.SetParent("a", "a"); err == nil {
		t.Fatal("want an error for a self-parent")
	}

	// a -> b, then try b -> a: a longer cycle.
	if err := st.SetParent("a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetParent("b", "a"); err == nil {
		t.Fatal("want an error for a->b->a")
	}
	// The first (valid) relation must survive the rejected attempt.
	d, _ := st.Doc("a")
	if d.Parent != "b" {
		t.Fatalf("got %q", d.Parent)
	}
	d, _ = st.Doc("b")
	if d.Parent != "" {
		t.Fatalf("b should not have gained a parent, got %q", d.Parent)
	}
}

func FuzzPrepareText(f *testing.F) {
	for _, s := range []string{
		"", "plain text", "PK\x03\x04junk", "%PDFjunk",
		"\x00", "\xff\xfe", "\xEF\xBB\xBFhello\r\nworld\r\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := prepareText(data)
		if err != nil {
			return
		}
		if bytes.Contains(out, []byte("\r\n")) {
			t.Fatalf("CRLF survived: %q", out)
		}
		if bytes.HasPrefix(out, utf8BOM) {
			t.Fatalf("BOM survived: %q", out)
		}
	})
}
