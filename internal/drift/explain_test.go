package drift

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

var explainNow = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

const goodExplainReply = `{"verdict":"drifted","agreed":"A code expires after 5 minutes.","built":"A code now expires after 10 minutes.","why":"The expiry value was doubled."}`

func testExplainInput() ExplainInput {
	return ExplainInput{
		ReqText:        "A code expires after 5 minutes.",
		Quote:          "A code expires after 5 minutes.",
		How:            "Sets how long a code lasts.",
		OldCode:        "const codeTTL = 5",
		NewCode:        "const codeTTL = 10",
		CommitSubjects: []string{"fix flaky expiry test"},
		Identifiers:    []string{"codeTTL"},
	}
}

func TestExplainVerdictParsed(t *testing.T) {
	exp, err := Explain(testExplainInput(), func(string) (string, error) { return goodExplainReply, nil }, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if exp.Verdict != Drifted || exp.By != "fake" || exp.Cached {
		t.Fatalf("got %+v", exp)
	}
	if exp.Agreed == "" || exp.Built == "" || exp.Why == "" {
		t.Fatalf("got %+v", exp)
	}
}

func TestExplainInvalidVerdictBecomesUnsure(t *testing.T) {
	bad := `{"verdict":"maybe","agreed":"x","built":"y","why":"z"}`
	calls := 0
	respond := func(string) (string, error) {
		calls++
		return bad, nil
	}
	exp, err := Explain(testExplainInput(), respond, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if exp.Verdict != Unsure || exp.Why != "The agent's answer could not be checked." {
		t.Fatalf("got %+v", exp)
	}
	if calls != 2 {
		t.Fatalf("want exactly one retry (2 calls), got %d", calls)
	}
}

func TestExplainAgreedHasNoIdentifiers(t *testing.T) {
	leaky := `{"verdict":"drifted","agreed":"codeTTL was changed.","built":"It now lasts longer.","why":"The value changed."}`
	calls := 0
	respond := func(string) (string, error) {
		calls++
		if calls == 1 {
			return leaky, nil
		}
		return goodExplainReply, nil
	}
	exp, err := Explain(testExplainInput(), respond, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("a reply with a code identifier in \"agreed\" should be rejected and retried, got %d calls", calls)
	}
	if exp.Verdict != Drifted {
		t.Fatalf("the corrected retry should be accepted: got %+v", exp)
	}
}

// TestValidateExplainAllowsOrdinaryWordMatchingABareIdentifier is the
// real false positive a second gin field-test round found: gin's own
// function New made the ordinary English sentence "a new engine"
// fail the identifier-leak check, purely because "New" lowercases to
// a word that also happens to be a legitimate part of plain English.
func TestValidateExplainAllowsOrdinaryWordMatchingABareIdentifier(t *testing.T) {
	in := testExplainInput()
	in.Identifiers = []string{"New"}
	reply := `{"verdict":"drifted","agreed":"A new engine is created with different defaults.","built":"The new engine now has a higher limit.","why":"A default value changed."}`
	calls := 0
	exp, err := Explain(in, func(string) (string, error) {
		calls++
		return reply, nil
	}, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("the ordinary word \"new\" should not trigger a retry, got %d calls", calls)
	}
	if exp.Verdict != Drifted {
		t.Fatalf("got %+v", exp)
	}
}

// TestValidateExplainStillRejectsCompoundIdentifierLeak checks the
// other half: a compound, camelCase identifier (an internal capital)
// is specific enough that it is still caught, unlike a single plain
// word.
func TestValidateExplainStillRejectsCompoundIdentifierLeak(t *testing.T) {
	in := testExplainInput()
	in.Identifiers = []string{"ShouldBindJSON"}
	leaky := `{"verdict":"drifted","agreed":"ShouldBindJSON now rejects empty bodies.","built":"It used to accept them.","why":"The check was tightened."}`
	calls := 0
	respond := func(string) (string, error) {
		calls++
		if calls == 1 {
			return leaky, nil
		}
		return goodExplainReply, nil
	}
	exp, err := Explain(in, respond, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("a compound identifier leaked into \"agreed\" should still be rejected and retried, got %d calls", calls)
	}
	if exp.Verdict != Drifted {
		t.Fatalf("got %+v", exp)
	}
}

// TestValidateExplainAllowsIdentifierAlreadyInRequirementText is a
// fifth gin round's own finding: a compound identifier the leak check
// would otherwise reject (ClientIP has an internal capital, so
// isLeakableIdentifier alone does not excuse it the way "New" is)
// is not a leak at all when the requirement's own text already names
// it -- the agent is echoing the document, not describing the diff.
// Before this, every such mention cost a full wasted retry for a
// correct answer, the same false-positive isLeakableIdentifier
// already avoids for a different reason (a short common word).
func TestValidateExplainAllowsIdentifierAlreadyInRequirementText(t *testing.T) {
	in := testExplainInput()
	in.ReqText = "ClientIP returns the caller's real IP address."
	in.Quote = "ClientIP returns the caller's real IP address."
	in.Identifiers = []string{"ClientIP"}
	reply := `{"verdict":"drifted","agreed":"ClientIP now also checks X-Real-IP.","built":"It previously only checked X-Forwarded-For.","why":"A header was added."}`
	calls := 0
	exp, err := Explain(in, func(string) (string, error) {
		calls++
		return reply, nil
	}, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("an identifier the requirement's own text already names should not trigger a retry, got %d calls", calls)
	}
	if exp.Verdict != Drifted {
		t.Fatalf("got %+v", exp)
	}
}

// TestValidateExplainStillRejectsIdentifierNotInRequirementText is
// the control: the SAME compound identifier, when the requirement's
// own text does NOT name it, must still be caught -- the exemption is
// for echoing the doc, not a blanket pass for every compound
// identifier.
func TestValidateExplainStillRejectsIdentifierNotInRequirementText(t *testing.T) {
	in := testExplainInput()
	in.Identifiers = []string{"ClientIP"}
	leaky := `{"verdict":"drifted","agreed":"ClientIP now also checks X-Real-IP.","built":"It previously only checked X-Forwarded-For.","why":"A header was added."}`
	calls := 0
	respond := func(string) (string, error) {
		calls++
		if calls == 1 {
			return leaky, nil
		}
		return goodExplainReply, nil
	}
	exp, err := Explain(in, respond, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("an identifier absent from the requirement's own text should still be rejected and retried, got %d calls", calls)
	}
	if exp.Verdict != Drifted {
		t.Fatalf("got %+v", exp)
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, _, err := store.Init(t.TempDir(), store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestExplainCached(t *testing.T) {
	st := newTestStore(t)
	calls := 0
	respond := func(string) (string, error) {
		calls++
		if calls > 1 {
			return "", errors.New("should not be called again")
		}
		return goodExplainReply, nil
	}
	key := ExplainCacheKey("req text", "quote", "oldfp", "newfp")

	exp1, err := ExplainCached(st, key, testExplainInput(), respond, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if exp1.Cached {
		t.Fatalf("a fresh computation should not be marked cached: %+v", exp1)
	}

	exp2, err := ExplainCached(st, key, testExplainInput(), respond, "fake", explainNow)
	if err != nil {
		t.Fatal(err)
	}
	if !exp2.Cached {
		t.Fatalf("the second call should be served from cache: %+v", exp2)
	}
	if calls != 1 {
		t.Fatalf("the cache hit should not call the agent again, got %d calls", calls)
	}
	if exp2.Verdict != exp1.Verdict || exp2.Why != exp1.Why {
		t.Fatalf("cached answer should match the original: %+v vs %+v", exp1, exp2)
	}
}

func TestExplainCacheKeyChangesWithCode(t *testing.T) {
	a := ExplainCacheKey("req text", "quote", "oldfp1", "newfp1")
	b := ExplainCacheKey("req text", "quote", "oldfp1", "newfp2")
	if a == b {
		t.Fatal("a different new fingerprint should produce a different cache key")
	}
	c := ExplainCacheKey("req text", "quote", "oldfp9", "newfp1")
	if a == c {
		t.Fatal("a different old fingerprint should produce a different cache key")
	}
}

func TestExplainPromptHasOldAndNewCode(t *testing.T) {
	var gotPrompt string
	respond := func(prompt string) (string, error) {
		gotPrompt = prompt
		return goodExplainReply, nil
	}
	in := testExplainInput()
	if _, err := Explain(in, respond, "fake", explainNow); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotPrompt, in.OldCode) {
		t.Fatalf("prompt missing the old code:\n%s", gotPrompt)
	}
	if !strings.Contains(gotPrompt, in.NewCode) {
		t.Fatalf("prompt missing the new code:\n%s", gotPrompt)
	}
	if !strings.Contains(gotPrompt, in.ReqText) || !strings.Contains(gotPrompt, in.How) {
		t.Fatalf("prompt missing requirement context:\n%s", gotPrompt)
	}
}

// TestExplainReportParallel checks D10's --parallel: several
// requirements' explanations actually run concurrently (not just that
// the flag is accepted), and the result is still correct and race-free
// regardless.
func TestExplainReportParallel(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A expires after 5 minutes.", Quote: "A expires after 5 minutes."},
		{ID: "O-2", Kind: "outcome", Text: "B expires after 5 minutes.", Quote: "B expires after 5 minutes."},
		{ID: "O-3", Kind: "outcome", Text: "C expires after 5 minutes.", Quote: "C expires after 5 minutes."},
		{ID: "O-4", Kind: "outcome", Text: "D expires after 5 minutes.", Quote: "D expires after 5 minutes."},
	}
	reply := `{"items":[` +
		`{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.A","role":"implements"}]},` +
		`{"req":"O-2","status":"implemented","how":"x","symbols":[{"id":"x.B","role":"implements"}]},` +
		`{"req":"O-3","status":"implemented","how":"x","symbols":[{"id":"x.C","role":"implements"}]},` +
		`{"req":"O-4","status":"implemented","how":"x","symbols":[{"id":"x.D","role":"implements"}]}]}`
	st, r, _ := setup(t, "package x\n\nconst A = 5\nconst B = 5\nconst C = 5\nconst D = 5\n", reqs, reply)
	r.Write("f.go", "package x\n\nconst A = 6\nconst B = 6\nconst C = 6\nconst D = 6\n")
	r.Commit("double everything")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"O-1", "O-2", "O-3", "O-4"} {
		if reqByID(t, rep, id).State != ReqChanged {
			t.Fatalf("setup should have made %s changed", id)
		}
	}

	var mu sync.Mutex
	inFlight, maxInFlight := 0, 0
	respond := func(string) (string, error) {
		mu.Lock()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()

		time.Sleep(20 * time.Millisecond)

		mu.Lock()
		inFlight--
		mu.Unlock()
		return goodExplainReply, nil
	}

	if err := ExplainReport(st, r.Dir, rep, respond, "fake", explainNow, 4, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := maxInFlight
	mu.Unlock()
	if got <= 1 {
		t.Fatalf("want actual concurrency with --parallel 4, got max %d in flight", got)
	}
	if got > MaxExplainParallel {
		t.Fatalf("got %d concurrent calls, want at most MaxExplainParallel (%d)", got, MaxExplainParallel)
	}
	for _, id := range []string{"O-1", "O-2", "O-3", "O-4"} {
		if reqByID(t, rep, id).Explanation == nil {
			t.Fatalf("%s should have an explanation", id)
		}
	}
}

// TestExplainReportParallelCapped checks that an over-large --parallel
// value is clamped to MaxExplainParallel rather than honored as-is.
func TestExplainReportParallelCapped(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A expires after 5 minutes.", Quote: "A expires after 5 minutes."},
		{ID: "O-2", Kind: "outcome", Text: "B expires after 5 minutes.", Quote: "B expires after 5 minutes."},
		{ID: "O-3", Kind: "outcome", Text: "C expires after 5 minutes.", Quote: "C expires after 5 minutes."},
		{ID: "O-4", Kind: "outcome", Text: "D expires after 5 minutes.", Quote: "D expires after 5 minutes."},
		{ID: "O-5", Kind: "outcome", Text: "E expires after 5 minutes.", Quote: "E expires after 5 minutes."},
		{ID: "O-6", Kind: "outcome", Text: "F expires after 5 minutes.", Quote: "F expires after 5 minutes."},
	}
	reply := `{"items":[` +
		`{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.A","role":"implements"}]},` +
		`{"req":"O-2","status":"implemented","how":"x","symbols":[{"id":"x.B","role":"implements"}]},` +
		`{"req":"O-3","status":"implemented","how":"x","symbols":[{"id":"x.C","role":"implements"}]},` +
		`{"req":"O-4","status":"implemented","how":"x","symbols":[{"id":"x.D","role":"implements"}]},` +
		`{"req":"O-5","status":"implemented","how":"x","symbols":[{"id":"x.E","role":"implements"}]},` +
		`{"req":"O-6","status":"implemented","how":"x","symbols":[{"id":"x.F","role":"implements"}]}]}`
	st, r, _ := setup(t, "package x\n\nconst A = 5\nconst B = 5\nconst C = 5\nconst D = 5\nconst E = 5\nconst F = 5\n", reqs, reply)
	r.Write("f.go", "package x\n\nconst A = 6\nconst B = 6\nconst C = 6\nconst D = 6\nconst E = 6\nconst F = 6\n")
	r.Commit("double everything")
	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	inFlight, maxInFlight := 0, 0
	respond := func(string) (string, error) {
		mu.Lock()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()
		time.Sleep(15 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		return goodExplainReply, nil
	}
	if err := ExplainReport(st, r.Dir, rep, respond, "fake", explainNow, 99, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := maxInFlight
	mu.Unlock()
	if got > MaxExplainParallel {
		t.Fatalf("--parallel 99 should be clamped to %d, got %d concurrent calls", MaxExplainParallel, got)
	}
}

// TestExplainDoesNotClearState checks the actual risk D4 calls out:
// that an explanation (even a reassuring "still_matches") never
// clears a requirement's drift state by itself, through the one place
// that attaches Explanation to a real Report.
func TestExplainDoesNotClearState(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeTTL = 10\n")
	r.Commit("double the expiry")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	before := reqByID(t, rep, "O-1").State
	if before != ReqChanged {
		t.Fatalf("setup should have produced a changed requirement, got %v", before)
	}

	stillMatches := `{"verdict":"still_matches","agreed":"A code expires after 5 minutes.","built":"A code still expires on time.","why":"The change was unrelated."}`
	respond := func(string) (string, error) { return stillMatches, nil }
	if err := ExplainReport(st, r.Dir, rep, respond, "fake", explainNow, 1, nil); err != nil {
		t.Fatal(err)
	}

	after := reqByID(t, rep, "O-1")
	if after.State != before {
		t.Fatalf("explaining must not change State: before=%v after=%v", before, after.State)
	}
	if after.Explanation == nil || after.Explanation.Verdict != StillMatches {
		t.Fatalf("got %+v", after.Explanation)
	}
}

// TestBuildExplainInputDedupesCommitSubjects is a real field-testing
// find: a requirement linked to two symbols (here, a func and the
// helper it calls) that both change in the very same commit blamed
// that one commit's subject once per symbol -- shown to the agent
// twice in --explain's own prompt.
func TestBuildExplainInputDedupesCommitSubjects(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Login succeeds for a valid user.", Quote: "Login succeeds for a valid user."},
	}
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Login","role":"implements"},{"id":"x.Helper","role":"implements"}]}]}`
	src := "package x\n\nfunc Helper() int {\n\treturn 1\n}\n\nfunc Login() bool {\n\treturn Helper() > 0\n}\n"
	st, r, _ := setup(t, src, reqs, reply)

	r.Write("f.go", "package x\n\nfunc Helper() int {\n\treturn 2\n}\n\nfunc Login() bool {\n\treturn Helper() > 0\n}\n")
	r.Commit("bump Helper")

	ix := buildIndex(t, r.Dir)
	rep, err := Check(st, ix)
	if err != nil {
		t.Fatal(err)
	}
	if err := fillBlame(st, r.Dir, &rep.Docs[0], ix); err != nil {
		t.Fatal(err)
	}

	d, err := st.Doc("doc")
	if err != nil {
		t.Fatal(err)
	}
	ls := d.ApprovedLinkSet()
	all, err := st.LinkItems("doc", ls.K)
	if err != nil {
		t.Fatal(err)
	}
	items := byReq(all)
	oldIx, err := codeindex.BuildAt(r.Dir, ls.Commit)
	if err != nil {
		t.Fatal(err)
	}

	rr := reqByID(t, rep, "O-1")
	if len(rr.Symbols) != 2 {
		t.Fatalf("want both Login and Helper in O-1's symbols, got %+v", rr.Symbols)
	}
	in, _, _ := buildExplainInput(rr, items["O-1"], always(oldIx), ix, nil)
	if len(in.CommitSubjects) != 1 || in.CommitSubjects[0] != "bump Helper" {
		t.Fatalf("want the commit's subject exactly once, got %v", in.CommitSubjects)
	}
}

// TestExplainReportSkipsTheAgentForAMovedRequirement is the real gin
// case (X14, G51): a pure rename (same shape as TestRenameIsMoved) is
// reported `moved` only when the current body's own fingerprint
// already equals the ref's own baseline one exactly -- old and new
// are, by construction, byte-for-byte identical, so asking an agent
// whether they still match can only ever come back "yes," at the
// cost of one real call every time. ExplainReport must synthesize
// still_matches directly, never calling respond at all.
func TestExplainReportSkipsTheAgentForAMovedRequirement(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nconst codeTTL = 5\n", reqsTTL, replyTTL)
	r.Write("f.go", "package x\n\nconst codeLifetime = 5\n")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if reqByID(t, rep, "O-1").State != ReqMoved {
		t.Fatalf("setup should have made O-1 moved, got %v", reqByID(t, rep, "O-1").State)
	}

	called := false
	respond := func(string) (string, error) {
		called = true
		return goodExplainReply, nil
	}
	if err := ExplainReport(st, r.Dir, rep, respond, "fake", explainNow, 1, nil); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("want the agent never called for a moved requirement")
	}
	exp := reqByID(t, rep, "O-1").Explanation
	if exp == nil || exp.Verdict != StillMatches {
		t.Fatalf("want a synthesized still_matches explanation, got %+v", exp)
	}
}

// always is buildExplainInput's old for links approved at one commit.
func always(ix *codeindex.Index) func(string) *codeindex.Index {
	return func(string) *codeindex.Index { return ix }
}
