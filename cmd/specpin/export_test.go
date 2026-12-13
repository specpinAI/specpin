package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/store"
)

func TestExportMarkdown(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	approveLatestLinkSet(t, repo, "doc")
	checkGolden(t, "export_markdown", mustRun(t, "export", "doc"))
}

func TestExportJSONMatchesLinkSet(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	approveLatestLinkSet(t, repo, "doc")

	out := mustRun(t, "export", "doc", "--format", "json")
	var ed exportDoc
	if err := json.Unmarshal([]byte(out), &ed); err != nil {
		t.Fatalf("export --format json is not valid JSON: %v\n%s", err, out)
	}

	st, err := store.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc("doc")
	if err != nil {
		t.Fatal(err)
	}
	ls := d.ApprovedLinkSet()
	if ls == nil {
		t.Fatal("no approved link set")
	}
	want, err := st.LinkItems("doc", ls.K)
	if err != nil {
		t.Fatal(err)
	}

	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(ed.Items)
	if string(wantJSON) != string(gotJSON) {
		t.Fatalf("export's items do not match the link set file:\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
	if ed.DocVersion != d.Baseline().N || ed.LinkSet != ls.K {
		t.Fatalf("got doc_version=%d linkset=%d, want %d/%d", ed.DocVersion, ed.LinkSet, d.Baseline().N, ls.K)
	}
}

func TestExportOutFile(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	approveLatestLinkSet(t, repo, "doc")

	outPath := filepath.Join(t.TempDir(), "spec.md")
	mustRun(t, "export", "doc", "--out", outPath)
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("--out wrote an empty file")
	}
}
