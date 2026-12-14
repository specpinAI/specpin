package drift

import "testing"

func TestFixRequestedShown(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	if err := Fix(st, "doc", "O-1", "please change the code back", t0); err != nil {
		t.Fatal(err)
	}

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.FixRequestedAt == nil || !req.FixRequestedAt.Equal(t0.UTC()) {
		t.Fatalf("got %+v", req.FixRequestedAt)
	}
}

func TestRevertToBaselineClearsFix(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	if err := Fix(st, "doc", "O-1", "", t0); err != nil {
		t.Fatal(err)
	}

	// Revert the code back to exactly what was baselined.
	r.Write("f.go", "package x\n\nconst codeTTL = 5\n")
	r.Commit("revert")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK || req.FixRequestedAt != nil {
		t.Fatalf("a fix request should clear itself once the code matches again: got %+v", req)
	}
}

func TestFixClearedByAck(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	if err := Fix(st, "doc", "O-1", "", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := Ack(st, "doc", "O-1", "fine after all", false, t0); err != nil {
		t.Fatal(err)
	}

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.FixRequestedAt != nil {
		t.Fatalf("acking should supersede an earlier fix request: got %+v", req)
	}
}

func TestFixUnknownRequirementRefused(t *testing.T) {
	st, _, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	err := Fix(st, "doc", "O-9", "", t0)
	if err == nil {
		t.Fatal("want an error for a requirement that doesn't exist")
	}
}

func TestFixUnknownDocRefused(t *testing.T) {
	st, _, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	if err := Fix(st, "no-such-doc", "O-1", "", t0); err == nil {
		t.Fatal("want an error for a doc that doesn't exist")
	}
}
