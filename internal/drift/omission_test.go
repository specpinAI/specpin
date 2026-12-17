package drift

import (
	"testing"

	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/store"
)

const omissionSrc = "package x\n\nfunc Register() bool {\n\tminLen := 10\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n"

var omissionReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Minimum length is checked.", Quote: "Minimum length is checked."},
}

const omissionReply = `{"items":[{"req":"O-1","status":"implemented","how":"Checks min length.","symbols":[{"id":"x.Register","role":"implements"}]}]}`

// TestOmissionFlagsNewUncoveredExportedSymbol is 0003 Round 7's own
// motivating case: new exported code added since baseline that
// nothing links to at all gets no flag from anything else drift
// already checks (all of which compare *linked* code against what it
// was) -- this is the different kind of check that diffs the symbol
// list itself.
func TestOmissionFlagsNewUncoveredExportedSymbol(t *testing.T) {
	st, r, _ := setup(t, omissionSrc, omissionReqs, omissionReply)

	r.Write("limiter.go", "package x\n\nfunc RateLimit() bool {\n\treturn true\n}\n")
	r.Commit("add rate limiter")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Docs) != 1 {
		t.Fatalf("want 1 doc, got %d", len(rep.Docs))
	}
	omitted := rep.Docs[0].Omitted
	if len(omitted) != 1 || omitted[0].ID != "x.RateLimit" {
		t.Fatalf("want x.RateLimit flagged as omitted, got %+v", omitted)
	}
	if !rep.Summary.NeedsAttention() {
		t.Fatal("an omission should count toward NeedsAttention")
	}
	if rep.Summary.Omitted != 1 {
		t.Fatalf("want Summary.Omitted == 1, got %d", rep.Summary.Omitted)
	}
}

// TestOmissionIgnoresCoveredSymbol: the same new symbol, but linked
// by this doc itself, must not be flagged -- it is exactly the kind
// of thing the spec does acknowledge.
func TestOmissionIgnoresCoveredSymbol(t *testing.T) {
	st, r, commit := setup(t, omissionSrc, omissionReqs, omissionReply)

	r.Write("limiter.go", "package x\n\nfunc RateLimit() bool {\n\treturn true\n}\n")
	r.Commit("add rate limiter")

	reqs2 := append(append([]store.Requirement{}, omissionReqs...), store.Requirement{ID: "O-2", Kind: "outcome", Text: "Requests are rate limited.", Quote: "Requests are rate limited."})
	approveDocVersion(t, st, "doc", 2, reqs2, commit)
	reply2 := `{"items":[{"req":"O-2","status":"implemented","how":"Limits requests.","symbols":[{"id":"x.RateLimit","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply2, nil }, "fake", commit, link.Options{OnlyReqs: []string{"O-2"}}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Docs[0].Omitted) != 0 {
		t.Fatalf("a linked new symbol should not be omitted, got %+v", rep.Docs[0].Omitted)
	}
}

// TestOmissionCoveredByADifferentDoc: coverage is spec-wide, not
// per-doc -- a symbol linked by any other doc's approved link set
// still counts as acknowledged.
func TestOmissionCoveredByADifferentDoc(t *testing.T) {
	st, r, commit := setup(t, omissionSrc, omissionReqs, omissionReply)

	r.Write("limiter.go", "package x\n\nfunc RateLimit() bool {\n\treturn true\n}\n")
	r.Commit("add rate limiter")

	approveDocVersion(t, st, "other", 1, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Requests are rate limited.", Quote: "Requests are rate limited."},
	}, commit)
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Limits requests.","symbols":[{"id":"x.RateLimit","role":"implements"}]}]}`
	res, err := link.Link(st, "other", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("link: %v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "other", false, t0); err != nil {
		t.Fatal(err)
	}

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rep.Docs {
		if len(d.Omitted) != 0 {
			t.Fatalf("%s: a symbol covered by a different doc should not be omitted, got %+v", d.Doc, d.Omitted)
		}
	}
}

// TestOmissionIgnoresMovedSymbol: a pure rename (same fingerprint,
// new ID) of a symbol that already existed at the approved baseline
// is not new behavior, just existing code under a different name --
// it must not be flagged, even though its new ID never appeared in
// the baseline snapshot either.
func TestOmissionIgnoresMovedSymbol(t *testing.T) {
	st, r, _ := setup(t, omissionSrc, omissionReqs, omissionReply)

	// Register (present at the approved baseline) renamed to
	// CheckLength, identical body -- same fingerprint, new ID.
	r.Write("f.go", "package x\n\nfunc CheckLength() bool {\n\tminLen := 10\n\tmaxLen := 20\n\treturn minLen < maxLen\n}\n")
	r.Commit("rename Register to CheckLength")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range rep.Docs[0].Omitted {
		if o.ID == "x.CheckLength" {
			t.Fatalf("a pure rename of a baseline symbol should not be flagged as a new omission, got %+v", rep.Docs[0].Omitted)
		}
	}
}

// TestOmissionIgnoresUnexportedSymbol: a new unexported helper is not
// new public surface -- the check only cares about exported code.
func TestOmissionIgnoresUnexportedSymbol(t *testing.T) {
	st, r, _ := setup(t, omissionSrc, omissionReqs, omissionReply)

	r.Write("limiter.go", "package x\n\nfunc rateLimit() bool {\n\treturn true\n}\n")
	r.Commit("add unexported helper")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Docs[0].Omitted) != 0 {
		t.Fatalf("an unexported symbol should never be flagged, got %+v", rep.Docs[0].Omitted)
	}
}

// TestOmissionIgnoresTestSymbol: a new test function is not the kind
// of "new behavior nothing describes" this check looks for.
func TestOmissionIgnoresTestSymbol(t *testing.T) {
	st, r, _ := setup(t, omissionSrc, omissionReqs, omissionReply)

	r.Write("limiter_test.go", "package x\n\nfunc TestRateLimit(t *testing.T) {}\n")
	r.Commit("add a test")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Docs[0].Omitted) != 0 {
		t.Fatalf("a test symbol should never be flagged, got %+v", rep.Docs[0].Omitted)
	}
}

// TestOmissionFlagsPossibleNonGoalViolation is G44's own motivating
// case (0003 Round N, H9): a new, uncovered rate limiter is flagged
// as omitted, same as before, but now also tied back to the one
// non-goal (NG-1, ruling rate limiting out) whose own text plainly
// names it -- nothing else in this project compares new code against
// a non-goal's own text at all.
func TestOmissionFlagsPossibleNonGoalViolation(t *testing.T) {
	reqs := append(append([]store.Requirement{}, omissionReqs...), store.Requirement{
		ID: "NG-1", Kind: "nongoal",
		Text:  "Per-IP rate limiting is out of scope for this release.",
		Quote: "Per-IP rate limiting is out of scope for this release.",
	})
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks min length.","symbols":[{"id":"x.Register","role":"implements"}]},{"req":"NG-1","status":"not_implemented","how":"Nothing rate limits anything."}]}`
	st, r, _ := setup(t, omissionSrc, reqs, reply)

	r.Write("limiter.go", "package x\n\n// RateLimit limits requests per IP.\nfunc RateLimit() bool {\n\treturn true\n}\n")
	r.Commit("add a rate limiter")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	omitted := rep.Docs[0].Omitted
	if len(omitted) != 1 || omitted[0].ID != "x.RateLimit" {
		t.Fatalf("want x.RateLimit flagged as omitted, got %+v", omitted)
	}
	if omitted[0].PossibleNonGoal != "NG-1" {
		t.Fatalf("want PossibleNonGoal == NG-1 (rate limiting is plainly named), got %q", omitted[0].PossibleNonGoal)
	}
}

// TestOmissionLeavesPossibleNonGoalEmptyWithoutOverlap: an omission
// with no non-goal naming anything like it must not guess at one.
func TestOmissionLeavesPossibleNonGoalEmptyWithoutOverlap(t *testing.T) {
	reqs := append(append([]store.Requirement{}, omissionReqs...), store.Requirement{
		ID: "NG-1", Kind: "nongoal",
		Text:  "Clustered deployments are out of scope for this release.",
		Quote: "Clustered deployments are out of scope for this release.",
	})
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Checks min length.","symbols":[{"id":"x.Register","role":"implements"}]},{"req":"NG-1","status":"not_implemented","how":"Nothing clusters anything."}]}`
	st, r, _ := setup(t, omissionSrc, reqs, reply)

	r.Write("limiter.go", "package x\n\nfunc RateLimit() bool {\n\treturn true\n}\n")
	r.Commit("add a rate limiter")

	rep, err := Check(st, buildIndex(t, r.Dir))
	if err != nil {
		t.Fatal(err)
	}
	omitted := rep.Docs[0].Omitted
	if len(omitted) != 1 {
		t.Fatalf("want x.RateLimit flagged as omitted, got %+v", omitted)
	}
	if omitted[0].PossibleNonGoal != "" {
		t.Fatalf("want no possible non-goal (no real overlap), got %q", omitted[0].PossibleNonGoal)
	}
}
