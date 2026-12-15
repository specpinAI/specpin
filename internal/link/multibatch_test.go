package link

import (
	"errors"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

// newMultiBatchDoc sets up a doc with two requirements whose relevant
// code lives in two different, unrelated packages -- so
// batchRequirements always splits them into two separate batches,
// letting these tests exercise real multi-batch orchestration instead
// of the single-batch path every other link_test.go fixture takes.
func newMultiBatchDoc(t *testing.T) (*store.Store, string) {
	t.Helper()
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("auth/auth.go", "package auth\n\n// Login validates credentials.\nfunc Login() bool { return true }\n")
	r.Write("billing/billing.go", "package billing\n\n// Invoice bills customers.\nfunc Invoice() bool { return true }\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Import([]byte("# Doc\n- A user's login is checked.\n- An invoice is created."), "doc", "Doc", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user's login is checked.", Quote: "A user's login is checked."},
		{ID: "O-2", Kind: "outcome", Text: "An invoice is created.", Quote: "An invoice is created."},
	}
	if err := st.SaveRequirements("doc", 1, reqs, nil); err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc("doc")
	if err != nil {
		t.Fatal(err)
	}
	d.Versions[0].Status = store.Tagged
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	d.Versions[0].Status = store.Approved
	d.Versions[0].BaselineCommit = commit
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	return st, commit
}

const o1Reply = `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x/auth.Login","role":"implements"}]}]}`
const o2Reply = `{"items":[{"req":"O-2","status":"implemented","how":"Creates an invoice.","symbols":[{"id":"x/billing.Invoice","role":"implements"}]}]}`

// batchAwareRespond returns o1Reply for the batch whose prompt asks
// about O-1 and o2Reply for the one asking about O-2 -- a real
// respond function sees a different, scoped prompt per batch, so it
// must answer accordingly, not with one fixed reply for every call.
func batchAwareRespond(t *testing.T, calls *int) Respond {
	return func(prompt string) (string, error) {
		*calls++
		if strings.Contains(prompt, "- O-1 (") {
			return o1Reply, nil
		}
		if strings.Contains(prompt, "- O-2 (") {
			return o2Reply, nil
		}
		t.Fatalf("prompt matched neither batch:\n%s", prompt)
		return "", nil
	}
}

func TestLinkAsksEachBatchIndependently(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	var calls int
	res, err := Link(st, "doc", batchAwareRespond(t, &calls), "fake", commit, Options{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("want 2 separate respond calls (one per batch), got %d", calls)
	}
	if len(res.Items) != 2 {
		t.Fatalf("want both requirements linked, got %+v", res.Items)
	}
	if len(res.FailedReqs) != 0 {
		t.Fatalf("want no failures, got %v", res.FailedReqs)
	}
}

func TestLinkPartialFailureSavesOtherBatchesResults(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	respond := func(prompt string) (string, error) {
		if strings.Contains(prompt, "- O-1 (") {
			return "not valid json at all", nil // O-1's batch fails every attempt
		}
		return o2Reply, nil
	}
	res, err := Link(st, "doc", respond, "fake", commit, Options{}, t0)
	if err != nil {
		t.Fatalf("a partial success should not return an error, got %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Req != "O-2" {
		t.Fatalf("want only O-2 saved, got %+v", res.Items)
	}
	if len(res.FailedReqs) != 1 || res.FailedReqs[0] != "O-1" {
		t.Fatalf("want FailedReqs [O-1], got %v", res.FailedReqs)
	}
}

func TestLinkAllBatchesFailReturnsErrRejectedWithNothingSaved(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	respond := func(prompt string) (string, error) { return "not valid json at all", nil }
	_, err := Link(st, "doc", respond, "fake", commit, Options{}, t0)
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	d, derr := st.Doc("doc")
	if derr != nil {
		t.Fatal(derr)
	}
	if len(d.LinkSets) != 0 {
		t.Fatalf("nothing should have been saved, got link sets %+v", d.LinkSets)
	}
}

func TestLinkFailedReqsNamesExactIDs(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	respond := func(prompt string) (string, error) {
		if strings.Contains(prompt, "- O-1 (") {
			return "not valid json at all", nil
		}
		return o2Reply, nil
	}
	res, err := Link(st, "doc", respond, "fake", commit, Options{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.FailedReqs) != 1 || res.FailedReqs[0] != "O-1" {
		t.Fatalf("got %v, want exactly [O-1]", res.FailedReqs)
	}
}

func TestLinkZeroBatchesWhenEverythingCarriedOver(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	var calls int
	if _, err := Link(st, "doc", batchAwareRespond(t, &calls), "fake", commit, Options{}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}
	calls = 0
	res, err := Link(st, "doc", batchAwareRespond(t, &calls), "fake", commit, Options{OnlyChanged: true}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("nothing changed; want zero agent calls, got %d", calls)
	}
	if len(res.Items) != 2 {
		t.Fatalf("want both requirements carried over, got %+v", res.Items)
	}
}

func TestLinkRespondTransportErrorAbortsWholeRun(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	wantErr := errors.New("agent CLI crashed")
	respond := func(prompt string) (string, error) {
		if strings.Contains(prompt, "- O-1 (") {
			return "", wantErr
		}
		return o2Reply, nil
	}
	res, err := Link(st, "doc", respond, "fake", commit, Options{}, t0)
	if !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
	if res != nil {
		t.Fatalf("want a nil result on a transport error, got %+v", res)
	}
}

const combinedReply = `{"items":[` +
	`{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x/auth.Login","role":"implements"}]},` +
	`{"req":"O-2","status":"implemented","how":"Creates an invoice.","symbols":[{"id":"x/billing.Invoice","role":"implements"}]}` +
	`]}`

// TestAcceptRoutesCombinedReplyToMatchingBatches is the manual
// workflow's whole point: one file, written in one sitting, covering
// every batch's requirements together -- exactly as --print-prompt
// showed them -- produces the same result an automated multi-call run
// would.
func TestAcceptRoutesCombinedReplyToMatchingBatches(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	res, err := Accept(st, "doc", combinedReply, "you", commit, Options{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("want both requirements linked from the one combined reply, got %+v", res.Items)
	}
	if len(res.FailedReqs) != 0 {
		t.Fatalf("want no failures, got %v", res.FailedReqs)
	}
}

// TestAcceptPartialReplyFailsOnlyItsOwnBatch checks that a combined
// reply missing one batch's requirement only fails that batch --
// Validate's existing "this requirement was not linked" check catches
// it, and the other batch's result is still saved.
func TestAcceptPartialReplyFailsOnlyItsOwnBatch(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	onlyO2 := `{"items":[{"req":"O-2","status":"implemented","how":"Creates an invoice.","symbols":[{"id":"x/billing.Invoice","role":"implements"}]}]}`
	res, err := Accept(st, "doc", onlyO2, "you", commit, Options{}, t0)
	if err != nil {
		t.Fatalf("a partial success should not return an error, got %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Req != "O-2" {
		t.Fatalf("want only O-2 saved, got %+v", res.Items)
	}
	if len(res.FailedReqs) != 1 || res.FailedReqs[0] != "O-1" {
		t.Fatalf("want FailedReqs [O-1] (missing from the reply), got %v", res.FailedReqs)
	}
}

// TestAcceptSingleBatchUnchangedFromBeforeMultiCall checks the common
// case (every repo this project tested before gin): a single-batch
// doc's Accept behaves exactly as it did before M7 existed.
func TestAcceptSingleBatchUnchangedFromBeforeMultiCall(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	res, err := Accept(st, "doc", goodReply, "you", commit, Options{}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Req != "O-1" {
		t.Fatalf("got %+v", res.Items)
	}
	if len(res.FailedReqs) != 0 {
		t.Fatalf("want no failures, got %v", res.FailedReqs)
	}
}

func TestLinkProgressCalledOncePerBatchInOrder(t *testing.T) {
	st, commit := newMultiBatchDoc(t)
	var calls int
	type call struct {
		i, n int
		ids  []string
	}
	var progress []call
	opts := Options{Progress: func(i, n int, ids []string) {
		progress = append(progress, call{i, n, append([]string{}, ids...)})
	}}
	if _, err := Link(st, "doc", batchAwareRespond(t, &calls), "fake", commit, opts, t0); err != nil {
		t.Fatal(err)
	}
	if len(progress) != 2 {
		t.Fatalf("want 2 progress calls, got %d: %+v", len(progress), progress)
	}
	if progress[0].i != 1 || progress[0].n != 2 || progress[1].i != 2 || progress[1].n != 2 {
		t.Fatalf("want batch indices 1/2 then 2/2 in order, got %+v", progress)
	}
}
