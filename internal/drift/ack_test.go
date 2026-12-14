package drift

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAckClearsChanged(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	before, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if reqByID(t, before, "O-1").State != ReqChanged {
		t.Fatal("setup should have produced a changed requirement")
	}

	if _, err := Ack(st, "doc", "O-1", "", false, t0); err != nil {
		t.Fatal(err)
	}

	after, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, after, "O-1").State; got != ReqOK {
		t.Fatalf("got %v, want ok after ack", got)
	}
}

func TestAckMovedUpdatesID(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeLifetime = 5\n")
	r.Commit("rename codeTTL")

	if _, err := Ack(st, "doc", "O-1", "", false, t0); err != nil {
		t.Fatal(err)
	}

	items, err := st.LinkItems("doc", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || len(items[0].Symbols) != 1 || items[0].Symbols[0].ID != "x.codeLifetime" {
		t.Fatalf("got %+v", items)
	}

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := reqByID(t, rep, "O-1").State; got != ReqOK {
		t.Fatalf("got %v, want ok after acking a move", got)
	}
}

func TestAckCreatesNewLinkSet(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	before, err := st.LinkItems("doc", 1)
	if err != nil {
		t.Fatal(err)
	}

	ls, err := Ack(st, "doc", "O-1", "", false, t0)
	if err != nil {
		t.Fatal(err)
	}
	if ls.K != 2 || ls.Status != "approved" {
		t.Fatalf("got %+v", ls)
	}

	after, err := st.LinkItems("doc", 1)
	if err != nil {
		t.Fatal(err)
	}
	if after[0].Symbols[0].Fingerprint != before[0].Symbols[0].Fingerprint {
		t.Fatal("l1 must stay exactly as it was; link sets are never edited in place")
	}
	if _, err := st.LinkItems("doc", 2); err != nil {
		t.Fatalf("l2 should exist: %v", err)
	}
}

func TestAckRequiresNoteWhenDrifted(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")

	drifted := `{"verdict":"drifted","agreed":"A code expires after 5 minutes.","built":"A code now expires after 10 minutes.","why":"The expiry value doubled."}`
	respond := func(string) (string, error) { return drifted, nil }
	if err := ExplainReport(st, r.Dir, rep, respond, "fake", t0, 1, nil); err != nil {
		t.Fatal(err)
	}
	if reqByID(t, rep, "O-1").Explanation.Verdict != Drifted {
		t.Fatalf("setup should have cached a drifted explanation: %+v", req)
	}

	if _, err := Ack(st, "doc", "O-1", "", false, t0); !errors.Is(err, ErrAckNoteRequired) {
		t.Fatalf("got %v, want ErrAckNoteRequired", err)
	}
	if _, err := Ack(st, "doc", "O-1", "test-only change, confirmed fine", false, t0); err != nil {
		t.Fatalf("a note should let it through: %v", err)
	}
}

func TestAckMissingRefused(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n")
	r.Commit("delete codeTTL")

	_, err := Ack(st, "doc", "O-1", "", false, t0)
	if !errors.Is(err, ErrAckMissing) {
		t.Fatalf("got %v, want ErrAckMissing", err)
	}
}

func TestAckWritesDecision(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	if _, err := Ack(st, "doc", "O-1", "intentional", false, t0); err != nil {
		t.Fatal(err)
	}

	decisions, err := st.Decisions()
	if err != nil {
		t.Fatal(err)
	}
	// setup already logged one approve_links decision; ack's is the
	// one after it.
	if len(decisions) != 2 {
		t.Fatalf("got %d decisions, want 2 (approve_links, then ack)", len(decisions))
	}
	dec := decisions[1]
	if dec.Kind != "ack" || dec.Doc != "doc" || dec.Req != "O-1" || dec.Note != "intentional" {
		t.Fatalf("got %+v", dec)
	}
	if len(dec.Symbols) != 1 || dec.Symbols[0].ID != "x.codeTTL" || dec.Symbols[0].From == dec.Symbols[0].To {
		t.Fatalf("got %+v", dec.Symbols)
	}
	// Sanity: the decision log really is the append-only file, not
	// something ack invented just for this return value.
	data, err := os.ReadFile(filepath.Join(st.Dir, "decisions.jsonl"))
	if err != nil || len(data) == 0 {
		t.Fatalf("decisions.jsonl: %v", err)
	}
}
