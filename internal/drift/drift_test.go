package drift

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// setup builds a repo with f.go holding goSrc, a doc with reqs tagged
// and approved as v1, then links it with linkReply and approves that
// link set. It returns the store, repo, and the commit v1 was approved
// against, for further mutation.
func setup(t *testing.T, goSrc string, reqs []store.Requirement, linkReply string) (*store.Store, *testrepo.Repo, string) {
	t.Helper()
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", goSrc)
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	approveDocVersion(t, st, "doc", 1, reqs, commit)

	res, err := link.Link(st, "doc", func(string) (string, error) { return linkReply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}
	return st, r, commit
}

// approveDocVersion creates or extends slug's doc with version n's
// reqs, already tagged and approved against commit.
func approveDocVersion(t *testing.T, st *store.Store, slug string, n int, reqs []store.Requirement, commit string) {
	t.Helper()
	// The content just needs to be unique per version, so Import doesn't
	// mistake this for a re-import of the same text; it is never read.
	text := fmt.Appendf(nil, "# Doc\n- placeholder v%d", n)
	if _, err := st.Import(text, slug, "Doc", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements(slug, n, reqs, nil); err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc(slug)
	if err != nil {
		t.Fatal(err)
	}
	v := d.Version(n)
	v.Status = store.Tagged
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	v = d.Version(n)
	v.Status, v.BaselineCommit = store.Approved, commit
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
}

func buildIndex(t *testing.T, root string) *codeindex.Index {
	t.Helper()
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

var reqsTTL = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "A code expires after 5 minutes.", Quote: "A code expires after 5 minutes."},
}

const replyTTL = `{"items":[{"req":"O-1","status":"implemented","how":"Sets how long a code lasts.","symbols":[{"id":"x.codeTTL","role":"implements"}]}]}`

func reqByID(t *testing.T, rep *Report, id string) ReqReport {
	t.Helper()
	for _, d := range rep.Docs {
		for _, r := range d.Requirements {
			if r.ID == id {
				return r
			}
		}
	}
	t.Fatalf("no requirement %q in report", id)
	return ReqReport{}
}

func TestNoChangeAllOK(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK || len(req.Symbols) != 1 || req.Symbols[0].State != SymOK {
		t.Fatalf("got %+v", req)
	}
}

func TestConstChangeIsChanged(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged || req.Symbols[0].State != SymChanged {
		t.Fatalf("got %+v", req)
	}
}

func TestCommentOnlyChangeIsOK(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\n// codeTTL is how long a code lasts.\nconst codeTTL = 5\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK {
		t.Fatalf("got %+v", req)
	}
}

func TestRenameIsMoved(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeLifetime = 5\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMoved || len(req.Symbols) != 1 {
		t.Fatalf("got %+v", req)
	}
	if req.Symbols[0].State != SymMoved || req.Symbols[0].ID != "x.codeLifetime" {
		t.Fatalf("got %+v", req.Symbols[0])
	}
}

// TestRenameBehindWrapperIsMoved is the real gin case (X14) a seventh
// field-test round found: unlike TestRenameIsMoved, the linked
// symbol's own ID does NOT disappear -- it becomes a thin wrapper
// calling a brand new function that now holds its original logic
// verbatim. Must still read as "moved" to that new function, not
// "changed" with no real content change behind it -- --explain
// already correctly judges this "still_matches".
func TestRenameBehindWrapperIsMoved(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Basic auth checks credentials.", Quote: "Basic auth checks credentials."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.BasicAuth","role":"implements"}]}]}`
	src := "package x\n\nfunc BasicAuth() bool {\n\trealm := \"Authorization Required\"\n\treturn len(realm) > 0\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func BasicAuthWithRealm() bool {\n\trealm := \"Authorization Required\"\n\treturn len(realm) > 0\n}\n\n"+
		"func BasicAuth() bool {\n\treturn BasicAuthWithRealm()\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMoved {
		t.Fatalf("got %v, want moved", req.State)
	}
	if len(req.Symbols) != 1 || req.Symbols[0].ID != "x.BasicAuthWithRealm" {
		t.Fatalf("got %+v", req.Symbols)
	}
}

// TestChangedWrapperBodyIsNotMisreadAsMoved is the control: a
// one-statement wrapper calling a function whose CURRENT fingerprint
// does not match the wrapper's own BASELINE fingerprint is a genuine
// change, not a rename -- WrapperTarget's own match only fires when
// the callee's current code is exactly what the wrapper's own code
// used to be.
func TestChangedWrapperBodyIsNotMisreadAsMoved(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Basic auth checks credentials.", Quote: "Basic auth checks credentials."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.BasicAuth","role":"implements"}]}]}`
	src := "package x\n\nfunc BasicAuth() bool {\n\trealm := \"Authorization Required\"\n\treturn len(realm) > 0\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\n"+
		"func BasicAuthWithRealm() bool {\n\treturn false\n}\n\n"+ // a genuinely different body
		"func BasicAuth() bool {\n\treturn BasicAuthWithRealm()\n}\n")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged {
		t.Fatalf("got %v, want changed (the wrapped function's own body is genuinely different, not a rename)", req.State)
	}
}

func TestMoveToOtherFileIsOK(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Remove("f.go")
	r.Write("g.go", "package x\n\nconst codeTTL = 5\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK || req.Symbols[0].File != "g.go" {
		t.Fatalf("got %+v", req)
	}
}

func TestDeleteIsMissing(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMissing || req.Symbols[0].State != SymMissing || req.Symbols[0].ID != "x.codeTTL" {
		t.Fatalf("got %+v", req)
	}
}

func TestAmbiguousFingerprintIsMissing(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeA = 5\nconst codeB = 5\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMissing || req.Symbols[0].State != SymMissing {
		t.Fatalf("two symbols with the same fingerprint must not be guessed at: got %+v", req)
	}
}

func TestWorstStateWins(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A code expires and can be checked.", Quote: "A code expires and can be checked."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Sets expiry and checks it.","symbols":[` +
		`{"id":"x.codeTTL","role":"implements"},{"id":"x.Check","role":"implements"}]}]}`
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n\nfunc Check() bool { return true }\n", reqs, reply)
	// codeTTL stays exactly as-is (ok); Check is deleted (missing).
	r.Write("f.go", "package x\n\nconst codeTTL = 5\n")
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqMissing {
		t.Fatalf("one missing symbol should make the whole requirement missing: got %+v", req)
	}
}

func TestStaleAfterDocChange(t *testing.T) {
	st, r, commit := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	// A new doc version changes O-1's wording without re-linking or
	// touching the code, so it's approved against the same commit.
	v2 := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A code expires after 10 minutes.", Quote: "A code expires after 10 minutes."},
	}
	approveDocVersion(t, st, "doc", 2, v2, commit)

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqStale {
		t.Fatalf("doc changed since linking, code did not: got %+v", req)
	}
}

// TestUnlinkedNotImplementedAndNotApplicable distinguishes three
// states that field-testing against a real repo found conflated: a
// requirement with no link item at all (ReqUnlinked) is a different
// thing from one a linking agent explicitly marked not_implemented
// (ReqNotImplemented, a known gap on record, not "nobody got to this
// yet") -- before this distinction existed, not_implemented was
// silently mapped straight onto ReqUnlinked, so `specpin verify`
// treated an honest "this isn't built" exactly like "this was never
// checked", and a doc approved with that gap never needed attention.
func TestUnlinkedNotImplementedAndNotApplicable(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A code expires after 5 minutes.", Quote: "A code expires after 5 minutes."},
		{ID: "NG-1", Kind: "nongoal", Text: "Refreshing a token is not in this release.", Quote: "Refreshing a token is not in this release."},
	}
	reply := `{"items":[` +
		`{"req":"O-1","status":"not_implemented","how":"Nothing sets an expiry yet.","symbols":[]},` +
		`{"req":"NG-1","status":"not_applicable","how":"Out of scope; nothing to point to.","symbols":[]}]}`
	st, r, _ := setup(t, "package x\n\nconst unrelated = 1\n", reqs, reply)
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	o1 := reqByID(t, rep, "O-1")
	if o1.State != ReqNotImplemented {
		t.Fatalf("got %v, want not_implemented", o1.State)
	}
	if o1.How != "Nothing sets an expiry yet." {
		t.Fatalf("got how %q, want the link's own explanation surfaced", o1.How)
	}
	if got := reqByID(t, rep, "NG-1").State; got != ReqNotApplicable {
		t.Fatalf("got %v, want not_applicable", got)
	}

	// A requirement with no link item at all (e.g. added after the
	// approved link set was made) is genuinely unlinked -- a different
	// thing from one the agent looked at and called not_implemented.
	// checkRequirement is exercised directly here: a link set's own
	// Validate requires every current requirement to appear in its
	// reply, so there is no way to produce a truly itemless
	// requirement through the normal import/link/approve pipeline
	// setup() drives above.
	req := store.Requirement{ID: "O-2", Kind: "outcome", Text: "Something never linked.", Quote: "Something never linked."}
	rr := checkRequirement(req, map[string]store.LinkItem{}, nil, &codeindex.Index{}, nil, nil)
	if rr.State != ReqUnlinked {
		t.Fatalf("got %v, want unlinked (no link item at all)", rr.State)
	}
}

// TestViolatedNongoalIsNotImplemented checks a gap real field-testing
// against a real repo found: a non-goal could only be not_applicable
// (nothing addresses it) or implemented (code guards it) -- there was
// no way to record "nothing guards this, and the code actually does
// the forbidden thing." not_implemented now carries that meaning for
// a non-goal too, and it needs attention exactly like any other
// not_implemented requirement.
func TestViolatedNongoalIsNotImplemented(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "NG-1", Kind: "nongoal", Text: "This service never serves plaintext HTTP.", Quote: "This service never serves plaintext HTTP."},
	}
	reply := `{"items":[{"req":"NG-1","status":"not_implemented","how":"A plaintext listener exists and nothing guards it.","symbols":[]}]}`
	st, r, _ := setup(t, "package x\n\nconst unrelated = 1\n", reqs, reply)
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	ng1 := reqByID(t, rep, "NG-1")
	if ng1.State != ReqNotImplemented {
		t.Fatalf("got %v, want not_implemented", ng1.State)
	}
	if !rep.Summary.NeedsAttention() {
		t.Fatal("a violated non-goal must need attention, not pass as clean")
	}
}

// TestPartialStaysPartialWhenCodeUnchanged is the exact bug field-
// testing against a real repo found: a requirement linked as "partial"
// (the agent found the code only half-satisfies it) fell through to
// being checked exactly like "implemented" -- so as long as the
// linked symbol's own fingerprint hadn't changed since approval,
// `specpin verify` reported it as a plain match, silently hiding a
// known, on-record gap for as long as nobody touched that code again.
func TestPartialStaysPartialWhenCodeUnchanged(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A password must be at least 10 characters.", Quote: "A password must be at least 10 characters."},
	}
	reply := `{"items":[{"req":"O-1","status":"partial","how":"Checks 8 characters rather than the agreed 10.","symbols":[{"id":"x.Check","role":"implements"}]}]}`
	st, r, _ := setup(t, "package x\n\nfunc Check() bool { return true }\n", reqs, reply)
	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqPartial {
		t.Fatalf("got %v, want partial even though the linked symbol itself has not changed", req.State)
	}
	if req.How != "Checks 8 characters rather than the agreed 10." {
		t.Fatalf("got how %q, want the link's own explanation surfaced", req.How)
	}
	if !rep.Summary.NeedsAttention() {
		t.Fatal("a partial requirement must need attention, not pass as clean")
	}
}

func TestVerifyFillsBlameForChangedSymbol(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	changed := r.Commit("fix flaky expiry test")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqChanged || len(req.Symbols[0].Commits) != 1 || req.Symbols[0].Commits[0].SHA != changed {
		t.Fatalf("got %+v", req)
	}
}

func TestVerifyLeavesOKSymbolsWithoutCommits(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	req := reqByID(t, rep, "O-1")
	if req.State != ReqOK || req.Symbols[0].Commits != nil {
		t.Fatalf("an ok symbol should not be blamed: got %+v", req)
	}
}

// TestDriftOnlyIgnoresPartialAndNotImplemented is G45's own motivating
// case: a baseline that already carries a partial and a not_implemented
// requirement must not, on its own, make DriftOnly true -- only
// NeedsAttention (the plain-attention bar) should see those.
func TestDriftOnlyIgnoresPartialAndNotImplemented(t *testing.T) {
	s := Summary{Partial: 2, NotImplemented: 1}
	if s.DriftOnly() {
		t.Fatalf("partial/not_implemented alone should not count as drift, got DriftOnly() == true for %+v", s)
	}
	if !s.NeedsAttention() {
		t.Fatalf("partial/not_implemented should still count toward NeedsAttention, got false for %+v", s)
	}
}

// TestNeedsAttentionIgnoresMoved is G58's own motivating case: a pure
// rename (or a rename behind a thin wrapper) is, by construction,
// never a behavior change (checkSymbol only ever reports moved when
// the current body's own fingerprint already matches the baseline
// one exactly), so it must not need attention on its own -- unlike
// DriftOnly, which still counts it (TestDriftOnlyCountsRealDrift):
// DriftOnly answers "did anything happen since linking," which a
// rename genuinely did, while NeedsAttention answers "is this worth
// a non-zero exit code," which a behavior-identical rename is not.
func TestNeedsAttentionIgnoresMoved(t *testing.T) {
	s := Summary{Moved: 1}
	if s.NeedsAttention() {
		t.Fatalf("a pure rename alone should not need attention, got NeedsAttention() == true for %+v", s)
	}
	if !s.DriftOnly() {
		t.Fatalf("a rename did still happen since linking, want DriftOnly() == true for %+v", s)
	}
}

// TestDriftOnlyCountsRealDrift: each of the states that genuinely
// represent something changing since linking still counts.
func TestDriftOnlyCountsRealDrift(t *testing.T) {
	for _, s := range []Summary{
		{Changed: 1}, {Moved: 1}, {Missing: 1}, {Stale: 1}, {Omitted: 1},
	} {
		if !s.DriftOnly() {
			t.Fatalf("want DriftOnly() == true for %+v", s)
		}
	}
}

// TestReportNeedsAttentionExcludesCachedStillMatches is G65's own
// direct check: a changed requirement whose cached explanation says
// still_matches must not count toward Report.NeedsAttention or
// Report.DriftOnly, even though Summary.Changed (a plain count) still
// includes it -- state itself is untouched (still "changed"), only
// whether it trips attention.
func TestReportNeedsAttentionExcludesCachedStillMatches(t *testing.T) {
	rep := &Report{
		Summary: Summary{Changed: 1},
		Docs: []DocReport{{
			Requirements: []ReqReport{
				{ID: "O-1", State: ReqChanged, Explanation: &Explanation{Verdict: StillMatches}},
			},
		}},
	}
	if rep.NeedsAttention() {
		t.Fatalf("a cached still_matches verdict should clear NeedsAttention")
	}
	if rep.DriftOnly() {
		t.Fatalf("a cached still_matches verdict should clear DriftOnly")
	}
	if rep.Docs[0].Requirements[0].State != ReqChanged {
		t.Fatalf("state itself must stay changed -- only ack clears it, not explain")
	}
}

// TestReportNeedsAttentionStillFlagsADriftedExplanation is the
// control: a changed requirement whose cached explanation says
// drifted (or has none at all, --explain never run) must still count.
func TestReportNeedsAttentionStillFlagsADriftedExplanation(t *testing.T) {
	for _, exp := range []*Explanation{nil, {Verdict: Drifted}, {Verdict: Unsure}} {
		rep := &Report{
			Summary: Summary{Changed: 1},
			Docs: []DocReport{{
				Requirements: []ReqReport{
					{ID: "O-1", State: ReqChanged, Explanation: exp},
				},
			}},
		}
		if !rep.NeedsAttention() {
			t.Fatalf("got NeedsAttention() == false for explanation %+v, want true", exp)
		}
	}
}

func TestReportDeterministic(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	ix := buildIndex(t, r.Dir)
	rep1, err := Check(st, ix)
	if err != nil {
		t.Fatal(err)
	}
	rep2, err := Check(st, ix)
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := json.Marshal(rep1)
	b2, _ := json.Marshal(rep2)
	if string(b1) != string(b2) {
		t.Fatalf("two runs on the same input gave different JSON:\n%s\n%s", b1, b2)
	}
}
