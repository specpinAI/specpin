package tag

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// newStore gives Approve a real (clean) git repo to check with
// gitx.Dirty, since specpin always runs inside one in practice.
func newStore(t *testing.T) *store.Store {
	t.Helper()
	r := testrepo.New(t)
	r.Write(".gitkeep", "")
	r.Commit("initial commit")
	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const v1Reply = `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code","section":"Outcomes"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent","section":"Outcomes"},
 {"id":"O-3","kind":"outcome","text":"A code works once.","quote":"A code can be used once","section":"Outcomes"},
 {"id":"O-4","kind":"outcome","text":"After 3 wrong codes the account locks for 15 minutes.","quote":"After 3 wrong codes, the account is locked for 15 minutes","section":"Outcomes"},
 {"id":"LIM-1","kind":"limit","text":"At most one code every 30 seconds per phone number.","quote":"at most one code every 30 seconds to the same phone number","section":"Limits"},
 {"id":"NFR-1","kind":"nonfunctional","text":"Codes are never written to logs or analytics.","quote":"Codes are never written to logs or analytics","section":"Limits"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes","section":"Not in this release"}
]}`

func TestTagRetriesThenSaves(t *testing.T) {
	st := newStore(t)
	if _, err := st.Import(mustRead(t, "../../examples/passwordless-login.md"), "login", "Passwordless login", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	calls := 0
	res, err := Tag(st, "login", func(p string) (string, error) {
		calls++
		if calls == 1 {
			// First try: a paraphrased quote, which must be rejected.
			return strings.Replace(v1Reply, "Codes stop working 5 minutes after they are sent\"", "Codes expire in 5 min\"", 1), nil
		}
		if !strings.Contains(p, "was rejected") {
			t.Error("the retry prompt should list the problems")
		}
		return v1Reply, nil
	}, "fake", t0)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || res.Attempts != 2 || len(res.Reqs) != 7 {
		t.Fatalf("calls=%d attempts=%d reqs=%d", calls, res.Attempts, len(res.Reqs))
	}
	d, _ := st.Doc("login")
	if d.Latest().Status != store.Tagged {
		t.Fatalf("status %s", d.Latest().Status)
	}
}

func TestTagSavesNothingWhenRejectedTwice(t *testing.T) {
	st := newStore(t)
	st.Import([]byte("# Doc\n- Something must happen."), "d", "Doc", "functional", "x", t0)
	res, err := Tag(st, "d", func(string) (string, error) { return `{"requirements":[]}`, nil }, "fake", t0)
	if !errors.Is(err, ErrRejected) || res.Attempts != 2 {
		t.Fatalf("err=%v attempts=%d", err, res.Attempts)
	}
	if _, err := st.Requirements("d", 1); err == nil {
		t.Fatal("rejected requirements were saved")
	}
}

func TestReimportKeepsIDsStable(t *testing.T) {
	st := newStore(t)
	st.Import(mustRead(t, "../../examples/passwordless-login.md"), "login", "Passwordless login", "functional", "x", t0)
	if _, err := Accept(st, "login", v1Reply, "you", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := Approve(st, "login", "abc1234def", false, false, t0); err != nil {
		t.Fatal(err)
	}

	res, err := st.Import(mustRead(t, "../../examples/passwordless-login-v2.md"), "login", "", "functional", "x", t0.Add(24*time.Hour))
	if err != nil || res.Version.N != 2 {
		t.Fatalf("import v2: %v %+v", err, res)
	}
	p, err := promptForTest(st, "login")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"O-4 (outcome)", "O-5", "NFR-2", "Never give its ID"} {
		if !strings.Contains(p, want) {
			t.Errorf("v2 prompt is missing %q", want)
		}
	}

	// A careless agent renumbers the unchanged O-2 as O-6: rejected.
	bad := `{"requirements":[{"id":"O-6","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent"}]}`
	if r, err := Accept(st, "login", bad, "you", t0); !errors.Is(err, ErrRejected) || !strings.Contains(r.Problems[0].Msg, "keep the ID O-2") {
		t.Fatalf("want a stability error, got %v %v", err, r)
	}
	// Reusing the retired NFR-1 for a new requirement: rejected.
	reuse := `{"requirements":[{"id":"NFR-1","kind":"nonfunctional","text":"Locked customers get an SMS.","quote":"A locked customer gets an SMS telling them when they can try again"}]}`
	d, _ := st.Doc("login")
	ever := st.IDsEverUsed(d, 2)
	prev, _ := st.Requirements("login", 1)
	src, _ := st.Source(d.Latest().Source)
	reqs, _ := Parse(reuse)
	// NFR-1 is in the baseline, so reusing it means "changed", not "retired".
	// Retirement only applies to IDs dropped before the baseline; check that
	// the rule still lets the baseline's own IDs move.
	if ps := Validate(reqs, string(src), prev, ever); len(ps) != 0 {
		t.Fatalf("baseline IDs may be reworded: %v", ps)
	}

	good := `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent"},
 {"id":"O-3","kind":"outcome","text":"A code works once.","quote":"A code can be used once"},
 {"id":"O-4","kind":"outcome","text":"After 5 wrong codes the account locks for 15 minutes.","quote":"After 5 wrong codes, the account is locked for 15 minutes"},
 {"id":"O-5","kind":"outcome","text":"A locked customer gets an SMS saying when they can try again.","quote":"A locked customer gets an SMS telling them when they can try again"},
 {"id":"LIM-1","kind":"limit","text":"At most one code every 30 seconds per phone number.","quote":"at most one code every 30 seconds to the same phone number"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes"}
]}`
	r2, err := Accept(st, "login", good, "you", t0)
	if err != nil {
		t.Fatalf("%v %v", err, r2.Problems)
	}
	kinds := map[string]string{}
	for _, c := range r2.Changes {
		id := ""
		if c.New != nil {
			id = c.New.ID
		} else {
			id = c.Old.ID
		}
		kinds[id] = c.Kind
	}
	want := map[string]string{"O-2": "same", "O-4": "changed", "O-5": "added", "NFR-1": "removed"}
	for id, k := range want {
		if kinds[id] != k {
			t.Errorf("%s: want %s, got %s", id, k, kinds[id])
		}
	}

	// Approving v2 retires NFR-1 for good.
	if _, err := Approve(st, "login", "fff9999", false, false, t0); err != nil {
		t.Fatal(err)
	}
	st.Import([]byte("# Passwordless login\n- Codes are encrypted at rest."), "login", "", "functional", "x", t0)
	d, _ = st.Doc("login")
	prev, _ = st.Requirements("login", 2)
	ps := Validate([]store.Requirement{{ID: "NFR-1", Kind: "nonfunctional", Text: "Codes are encrypted.", Quote: "Codes are encrypted at rest"}},
		"- Codes are encrypted at rest.", prev, st.IDsEverUsed(d, 3))
	if len(ps) != 1 || !strings.Contains(ps[0].Msg, "retired") {
		t.Fatalf("want retired error, got %v", ps)
	}
}

func TestApproveNeedsTaggedVersion(t *testing.T) {
	st := newStore(t)
	st.Import([]byte("# D\n- x"), "d", "D", "functional", "x", t0)
	if _, err := Approve(st, "d", "abc", false, false, t0); err == nil || !strings.Contains(err.Error(), "specpin tag d") {
		t.Fatalf("got %v", err)
	}
}

func TestSimilarity(t *testing.T) {
	if s := Similarity("after 3 wrong codes the account locks", "after 3 wrong codes the account locks"); s != 1 {
		t.Errorf("identical: got %v, want 1", s)
	}
	if s := Similarity("completely different words here", "nothing at all alike"); s != 0 {
		t.Errorf("disjoint: got %v, want 0", s)
	}
	if s := Similarity("after 3 wrong codes the account locks", "after 5 wrong codes the account is locked"); s < 0.6 {
		t.Errorf("reworded-with-changed-number: got %v, want >= 0.6", s)
	}
	// "the" and "is" are stop words; removing them should not change the
	// comparison between otherwise-identical text.
	a := Similarity("the account is locked", "account locked")
	if a != 1 {
		t.Errorf("stop words should not count: got %v, want 1", a)
	}
}

// TestSuspectedRenumberGoesBackToAgent: a careless first reply renumbers
// O-4 as O-6 with reworded text; the retry prompt should call this out,
// and once the agent keeps O-4 the result has no suspects.
func TestSuspectedRenumberGoesBackToAgent(t *testing.T) {
	st := newStore(t)
	st.Import(mustRead(t, "../../examples/passwordless-login.md"), "login", "Passwordless login", "functional", "x", t0)
	if _, err := Accept(st, "login", v1Reply, "you", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := Approve(st, "login", "abc1234def", false, false, t0); err != nil {
		t.Fatal(err)
	}
	st.Import(mustRead(t, "../../examples/passwordless-login-v2.md"), "login", "", "functional", "x", t0.Add(24*time.Hour))

	renumbered := `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent"},
 {"id":"O-3","kind":"outcome","text":"A code works once.","quote":"A code can be used once"},
 {"id":"O-6","kind":"outcome","text":"After 5 wrong codes the account locks for 15 minutes.","quote":"After 5 wrong codes, the account is locked for 15 minutes"},
 {"id":"O-5","kind":"outcome","text":"A locked customer gets an SMS saying when they can try again.","quote":"A locked customer gets an SMS telling them when they can try again"},
 {"id":"LIM-1","kind":"limit","text":"At most one code every 30 seconds per phone number.","quote":"at most one code every 30 seconds to the same phone number"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes"}
]}`
	fixed := strings.Replace(renumbered, `"id":"O-6"`, `"id":"O-4"`, 1)

	calls := 0
	res, err := Tag(st, "login", func(p string) (string, error) {
		calls++
		if calls == 1 {
			return renumbered, nil
		}
		if !strings.Contains(p, "look like the same requirement") {
			t.Error("the retry prompt should call out the suspected renumber")
		}
		return fixed, nil
	}, "fake", t0.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("%v %v", err, res)
	}
	if calls != 2 {
		t.Fatalf("want 2 calls, got %d", calls)
	}
	if len(res.Suspects) != 0 {
		t.Fatalf("want no suspects once O-4 is kept, got %v", res.Suspects)
	}
}

// TestSuspectedRenumberBlocksApprove: the agent insists on the renumber
// twice, so tagging succeeds but flags a suspect; approve refuses unless
// told to accept it.
func TestSuspectedRenumberBlocksApprove(t *testing.T) {
	st := newStore(t)
	st.Import(mustRead(t, "../../examples/passwordless-login.md"), "login", "Passwordless login", "functional", "x", t0)
	if _, err := Accept(st, "login", v1Reply, "you", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := Approve(st, "login", "abc1234def", false, false, t0); err != nil {
		t.Fatal(err)
	}
	st.Import(mustRead(t, "../../examples/passwordless-login-v2.md"), "login", "", "functional", "x", t0.Add(24*time.Hour))

	renumbered := `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent"},
 {"id":"O-3","kind":"outcome","text":"A code works once.","quote":"A code can be used once"},
 {"id":"O-6","kind":"outcome","text":"After 5 wrong codes the account locks for 15 minutes.","quote":"After 5 wrong codes, the account is locked for 15 minutes"},
 {"id":"O-5","kind":"outcome","text":"A locked customer gets an SMS saying when they can try again.","quote":"A locked customer gets an SMS telling them when they can try again"},
 {"id":"LIM-1","kind":"limit","text":"At most one code every 30 seconds per phone number.","quote":"at most one code every 30 seconds to the same phone number"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes"}
]}`
	res, err := Tag(st, "login", func(string) (string, error) { return renumbered, nil }, "fake", t0.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("tag should succeed with a suspect noted: %v", err)
	}
	if len(res.Suspects) != 1 || res.Suspects[0].Old != "O-4" || res.Suspects[0].New != "O-6" {
		t.Fatalf("want a suspect O-4/O-6, got %v", res.Suspects)
	}

	_, err = Approve(st, "login", "fff9999", false, false, t0.Add(24*time.Hour))
	if err == nil || !strings.Contains(err.Error(), "O-4 and O-6") {
		t.Fatalf("approve should refuse naming the suspects, got %v", err)
	}
	if _, err := Approve(st, "login", "fff9999", true, false, t0.Add(24*time.Hour)); err != nil {
		t.Fatalf("--accept-renumbers should let it through: %v", err)
	}
}

// TestNoSuspectForRealReplacement: a genuinely dropped requirement and an
// unrelated new one should never be flagged as a renumber.
func TestNoSuspectForRealReplacement(t *testing.T) {
	prev := []store.Requirement{{ID: "NG-1", Text: "Email codes are out of scope."}}
	cur := []store.Requirement{{ID: "O-9", Text: "Codes expire after 5 minutes."}}
	if s := SuspectRenumbers(prev, cur); len(s) != 0 {
		t.Fatalf("want no suspects, got %v", s)
	}
}

// promptForTest mirrors what `specpin tag --print-prompt` builds.
func promptForTest(st *store.Store, slug string) (string, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return "", err
	}
	v := d.Latest()
	src, _ := st.Source(v.Source)
	prev, _ := st.Requirements(slug, d.Baseline().N)
	return Prompt(d.Title, d.Kind, string(src), prev, st.IDsEverUsed(d, v.N)), nil
}

// The local UI approves through this package too, so the refusal is here and
// not only in the commands.
func TestConnectedRepoApprovesOnTheDashboard(t *testing.T) {
	st := store.At(t.TempDir())
	if err := os.WriteFile(filepath.Join(st.Root, "specpin.yaml"), []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Approve(st, "doc", "", false, false, time.Now()); !errors.Is(err, store.ErrApprovedOnDashboard) {
		t.Errorf("approve: %v", err)
	}
	if _, err := Accept(st, "doc", "{}", "you", time.Now()); !errors.Is(err, store.ErrApprovedOnDashboard) {
		t.Errorf("tag: %v", err)
	}
}
