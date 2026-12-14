package link

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/store"
)

func TestApproveLinks(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	if _, err := Link(st, "doc", func(string) (string, error) { return goodReply, nil }, "fake", commit, Options{}, t0); err != nil {
		t.Fatal(err)
	}
	ls, err := ApproveLinks(st, "doc", false, t0)
	if err != nil {
		t.Fatal(err)
	}
	if ls.Status != store.LinkApproved || ls.ApprovedBy == "" || ls.ApprovedAt == nil {
		t.Fatalf("got %+v", ls)
	}
	d, _ := st.Doc("doc")
	if d.ApprovedLinkSet() == nil || d.ApprovedLinkSet().K != ls.K {
		t.Fatalf("doc.json's approved link set should match: %+v", d.LinkSets)
	}
}

func TestApproveLinksDirtyRefused(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	if _, err := Link(st, "doc", func(string) (string, error) { return goodReply, nil }, "fake", commit, Options{}, t0); err != nil {
		t.Fatal(err)
	}
	// Dirty a tracked file.
	if err := os.WriteFile(filepath.Join(st.Root, "f.go"), []byte("package x\n\nfunc Login() {}\n// dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveLinks(st, "doc", false, t0); !errors.Is(err, ErrDirty) {
		t.Fatalf("got %v", err)
	}
	if _, err := ApproveLinks(st, "doc", true, t0); err != nil {
		t.Fatalf("--dirty should let it through: %v", err)
	}
}

func TestApproveLinksWritesDecision(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	if _, err := Link(st, "doc", func(string) (string, error) { return goodReply, nil }, "fake", commit, Options{}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}
	decs, err := st.Decisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(decs) != 1 || decs[0].Kind != "approve_links" || decs[0].Doc != "doc" {
		t.Fatalf("got %+v", decs)
	}
}

func TestNewDocVersionMakesLinksStale(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	if _, err := Link(st, "doc", func(string) (string, error) { return goodReply, nil }, "fake", commit, Options{}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	if stale, err := StaleRequirements(st, "doc"); err != nil || len(stale) != 0 {
		t.Fatalf("fresh approval should not be stale: %v %v", stale, err)
	}

	// Approve a v2 that changes O-1 and adds O-2.
	if _, err := st.Import([]byte("# Doc\n- A user can log in with a password.\n- A user can log out."), "doc", "", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("doc", 2, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in with a password.", Quote: "A user can log in with a password."},
		{ID: "O-2", Kind: "outcome", Text: "A user can log out.", Quote: "A user can log out."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Doc("doc")
	d.Versions[1].Status = store.Tagged
	st.SaveDoc(d)
	d.Versions[1].Status, d.Versions[1].BaselineCommit = store.Approved, commit
	st.SaveDoc(d)

	stale, err := StaleRequirements(st, "doc")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"O-1": true, "O-2": true}
	if len(stale) != 2 {
		t.Fatalf("got %v", stale)
	}
	for _, n := range stale {
		if !want[n.ID] {
			t.Errorf("unexpected stale ID %q", n.ID)
		}
		if n.ID == "O-1" && n.Kind != "changed" {
			t.Errorf("O-1 should be kind \"changed\", got %q", n.Kind)
		}
		if n.ID == "O-2" && n.Kind != "added" {
			t.Errorf("O-2 should be kind \"added\", got %q", n.Kind)
		}
	}
}
