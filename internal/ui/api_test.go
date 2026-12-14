package ui

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/agent/agenttest"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
	"specpin.dev/specpin/internal/testrepo"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// TestFakeAgentHelper lets this package's test binary act as a fake
// agent for agenttest.Command; see internal/agent/agenttest. It does
// nothing in an ordinary test run.
func TestFakeAgentHelper(t *testing.T) { agenttest.Helper(t) }

const testAddr = "127.0.0.1:12345"

// seedLinkedDoc builds a repo with one Go func, a doc baselined at v1
// (O-1), linked and approved -- the fixture most route tests share.
func seedLinkedDoc(t *testing.T) (*store.Store, *testrepo.Repo, string) {
	t.Helper()
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nfunc Login() {}\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Import([]byte("# Doc\n- A user can log in."), "doc", "Doc", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("doc", 1, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in.", Quote: "A user can log in."},
	}, nil); err != nil {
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
	d.Versions[0].Status, d.Versions[0].BaselineCommit = store.Approved, commit
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}

	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x.Login","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}
	return st, r, commit
}

func doReq(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(data)
	} else {
		r = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, r)
	req.Host = testAddr
	if token != "" {
		req.Header.Set("X-SpecPin-Token", token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v\nbody: %s", err, w.Body.String())
	}
	return v
}

func TestGetSummaryBeforeVerify(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/summary", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	resp := decodeBody[summaryResponse](t, w)
	if resp.Agent != "fake" || resp.LastVerifyAt != nil {
		t.Fatalf("got %+v", resp)
	}
}

func TestGetSummaryAfterVerify(t *testing.T) {
	st, r, _ := seedLinkedDoc(t)
	r.Write("f.go", "package x\n\nfunc Login() { _ = 1 }\n")
	r.Commit("change it")
	a := &api{st: st, now: func() time.Time { return t0 }, jobs: newJobManager()}
	if _, err := a.runVerify(); err != nil {
		t.Fatal(err)
	}
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/summary", "tok", nil)
	resp := decodeBody[summaryResponse](t, w)
	if resp.NeedsDecision != 1 || resp.LastVerifyAt == nil {
		t.Fatalf("got %+v", resp)
	}
}

func TestListDocs(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	docs := decodeBody[[]docSummary](t, w)
	if len(docs) != 1 || docs[0].Slug != "doc" || docs[0].Baseline != 1 || docs[0].RequirementCount != 1 {
		t.Fatalf("got %+v", docs)
	}
	if docs[0].Kind != "functional" || docs[0].HasDrift {
		t.Fatalf("got %+v", docs)
	}
}

func TestListDocsHasDriftAfterVerify(t *testing.T) {
	st, r, _ := seedLinkedDoc(t)
	r.Write("f.go", "package x\n\nfunc Login() { _ = 1 }\n")
	r.Commit("change it")
	a := &api{st: st, now: func() time.Time { return t0 }, jobs: newJobManager()}
	if _, err := a.runVerify(); err != nil {
		t.Fatal(err)
	}
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs", "tok", nil)
	docs := decodeBody[[]docSummary](t, w)
	if len(docs) != 1 || !docs[0].HasDrift {
		t.Fatalf("got %+v", docs)
	}
}

// TestPartialRequirementNeedsDecision locks in the real fix found by
// field-testing against a real repo: before it, a requirement linked
// as "partial" fell through to being checked exactly like
// "implemented", so as long as its linked symbol's own code never
// changed again, it silently read as a plain match -- needs_decision
// stayed 0 and has_drift stayed false even though the link itself is
// an on-record admission of a known gap.
func TestPartialRequirementNeedsDecision(t *testing.T) {
	r := testrepo.New(t)
	r.SetConfig("user.name", "Aashish")
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nfunc Login() {}\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Import([]byte("# Doc\n- A password must be at least 10 characters."), "doc", "Doc", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("doc", 1, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A password must be at least 10 characters.", Quote: "A password must be at least 10 characters."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc("doc")
	if err != nil {
		t.Fatal(err)
	}
	d.Versions[0].Status, d.Versions[0].BaselineCommit = store.Approved, commit
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	reply := `{"items":[{"req":"O-1","status":"partial","how":"Checks 8 characters rather than the agreed 10.","symbols":[{"id":"x.Login","role":"implements"}]}]}`
	res, err := link.Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, link.Options{}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}
	if _, err := link.ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}

	a := &api{st: st, now: func() time.Time { return t0 }, jobs: newJobManager()}
	if _, err := a.runVerify(); err != nil {
		t.Fatal(err)
	}
	h := newHandler(st, "tok", testAddr)

	sw := doReq(t, h, http.MethodGet, "/api/summary", "tok", nil)
	summary := decodeBody[summaryResponse](t, sw)
	if summary.NeedsDecision != 1 {
		t.Fatalf("a partial requirement with unchanged code should still need a decision: got %+v", summary)
	}

	dw := doReq(t, h, http.MethodGet, "/api/docs", "tok", nil)
	docs := decodeBody[[]docSummary](t, dw)
	if len(docs) != 1 || !docs[0].HasDrift {
		t.Fatalf("got %+v", docs)
	}
}

func TestGetDoc(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	d := decodeBody[store.Doc](t, w)
	if d.Slug != "doc" || len(d.Versions) != 1 || len(d.LinkSets) != 1 {
		t.Fatalf("got %+v", d)
	}
}

func TestGetDocNotFound(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/no-such-doc", "tok", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("got %s", w.Body)
	}
}

func TestGetVersion(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/v/1", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	v := decodeBody[versionDetail](t, w)
	if v.V != 1 || len(v.Requirements) != 1 || v.Source == "" {
		t.Fatalf("got %+v", v)
	}
}

func TestGetVersionNotFound(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/v/99", "tok", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestGetDiff(t *testing.T) {
	st, _, commit := seedLinkedDoc(t)
	// v2: O-1's wording changes.
	if _, err := st.Import([]byte("# Doc\n- A user can log in with a password."), "doc", "", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("doc", 2, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in with a password.", Quote: "A user can log in with a password."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Doc("doc")
	d.Versions[1].Status = store.Tagged
	st.SaveDoc(d)
	d.Versions[1].Status, d.Versions[1].BaselineCommit = store.Approved, commit
	st.SaveDoc(d)

	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/diff", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	changes := decodeBody[[]tag.Change](t, w)
	if len(changes) != 1 || changes[0].Kind != "changed" {
		t.Fatalf("got %+v", changes)
	}
}

func TestGetDiffNotEnoughVersions(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/diff", "tok", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestGetLinkSet(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/links/1", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	ls := decodeBody[linkSetDetail](t, w)
	if ls.K != 1 || len(ls.Items) != 1 || ls.Items[0].Req != "O-1" {
		t.Fatalf("got %+v", ls)
	}
}

func TestGetLinkSetNotFound(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/links/99", "tok", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestGetExport(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/export", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	ex := decodeBody[exportView](t, w)
	if ex.Doc != "doc" || ex.DocVersion != 1 || ex.LinkSetK != 1 || len(ex.Items) != 1 {
		t.Fatalf("got %+v", ex)
	}
	it := ex.Items[0]
	if it.ID != "O-1" || it.Status != "implemented" || it.How == "" || len(it.Symbols) != 1 || it.Symbols[0].ID != "x.Login" {
		t.Fatalf("got %+v", it)
	}
}

func TestGetExportNoBaseline(t *testing.T) {
	r := testrepo.New(t)
	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Import([]byte("# Doc\n- A user can log in."), "doc", "Doc", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/docs/doc/export", "tok", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestGetVerifyNeverRun(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/verify", "tok", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostVerify(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/verify", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	rep := decodeBody[drift.Report](t, w)
	if rep.Summary.OK != 1 {
		t.Fatalf("got %+v", rep.Summary)
	}

	// GET /api/verify should now see what POST just cached.
	w2 := doReq(t, h, http.MethodGet, "/api/verify", "tok", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w2.Code, w2.Body)
	}
}

func TestPostApprove(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	if _, err := st.Import([]byte("# Doc\n- A user can log in with a password."), "doc", "", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("doc", 2, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in with a password.", Quote: "A user can log in with a password."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Doc("doc")
	d.Versions[1].Status = store.Tagged
	st.SaveDoc(d)

	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/docs/doc/approve", "tok", approveRequest{})
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostApproveConflict(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	// v1 is already approved; approving again must conflict.
	w := doReq(t, h, http.MethodPost, "/api/docs/doc/approve", "tok", approveRequest{})
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostApproveLinksConflict(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	// The one link set is already approved.
	w := doReq(t, h, http.MethodPost, "/api/docs/doc/links/approve", "tok", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostAck(t *testing.T) {
	st, r, _ := seedLinkedDoc(t)
	r.Write("f.go", "package x\n\nfunc Login() { _ = 1 }\n")
	r.Commit("change it")

	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/drift/doc/O-1/ack", "tok", noteRequest{Note: "fine"})
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostAckNothingChanged(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/drift/doc/O-1/ack", "tok", noteRequest{})
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostFix(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/drift/doc/O-1/fix", "tok", noteRequest{Note: "please revert"})
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestPostFixUnknownRequirement(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/drift/doc/O-9/fix", "tok", noteRequest{})
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

func TestGetDriftCode(t *testing.T) {
	st, r, _ := seedLinkedDoc(t)
	r.Write("f.go", "package x\n\nfunc Login() { _ = 1 }\n")
	r.Commit("change it")

	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/drift/doc/O-1/code", "tok", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	cmp := decodeBody[drift.CodeComparison](t, w)
	if cmp.OldCode == "" || cmp.NewCode == "" || cmp.OldCode == cmp.NewCode {
		t.Fatalf("got %+v", cmp)
	}
}

func TestGetDriftCodeUnknownRequirement(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodGet, "/api/drift/doc/O-9/code", "tok", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
}

// --- jobs ---

func configureFakeAgent(t *testing.T, st *store.Store, replies ...string) {
	t.Helper()
	cfg, err := st.Config()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.Command = agenttest.Command(t, replies...)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Dir, "config.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestJobEventsStream(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	configureFakeAgent(t, st, `{"items":[{"req":"O-1","status":"implemented","how":"x","symbols":[{"id":"x.Login","role":"implements"}]}]}`)

	h := newHandler(st, "tok", testAddr)
	w := doReq(t, h, http.MethodPost, "/api/jobs", "tok", jobRequest{Kind: jobLink, Doc: "doc"})
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	jobResp := decodeBody[map[string]string](t, w)
	jobID := jobResp["job"]
	if jobID == "" {
		t.Fatal("no job id returned")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/jobs/"+jobID+"/events", nil)
	req.Host = testAddr
	req.Header.Set("X-SpecPin-Token", "tok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "event: progress") || !strings.Contains(body, "event: done") {
		t.Fatalf("got %s", body)
	}
}

func TestOnlyOneAgentJobAtATime(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	configureFakeAgent(t, st, "!sleep 300ms", `{"items":[]}`)

	h := newHandler(st, "tok", testAddr)
	w1 := doReq(t, h, http.MethodPost, "/api/jobs", "tok", jobRequest{Kind: jobLink, Doc: "doc"})
	if w1.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w1.Code, w1.Body)
	}

	w2 := doReq(t, h, http.MethodPost, "/api/jobs", "tok", jobRequest{Kind: jobLink, Doc: "doc"})
	if w2.Code != http.StatusConflict {
		t.Fatalf("a second job while one is running should 409, got %d: %s", w2.Code, w2.Body)
	}

	// Let the first job finish so it doesn't leak past the test.
	time.Sleep(500 * time.Millisecond)
}

// TestEventsOnChange uses a real httptest.Server (a real TCP
// connection, read by a real http.Client) rather than a bare
// httptest.ResponseRecorder: a Recorder is a plain buffer with no
// synchronization, so a server goroutine writing to it while this
// test's goroutine reads its Body concurrently is a real data race
// (caught by -race), not just an artifact of how the handler's
// written.
func TestEventsOnChange(t *testing.T) {
	old := eventsPollInterval
	eventsPollInterval = 20 * time.Millisecond
	defer func() { eventsPollInterval = old }()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()

	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", addr)
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: h}}
	srv.Start()
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-SpecPin-Token", "tok")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d", resp.StatusCode)
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = st.WriteCache("touch.json", map[string]bool{"x": true})
	}()

	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		buf := make([]byte, 4096)
		var all strings.Builder
		for {
			n, err := resp.Body.Read(buf)
			all.Write(buf[:n])
			if strings.Contains(all.String(), "event: changed") {
				done <- result{body: all.String()}
				return
			}
			if err != nil {
				done <- result{body: all.String(), err: err}
				return
			}
		}
	}()

	select {
	case res := <-done:
		if !strings.Contains(res.body, "event: changed") {
			t.Fatalf("got %q, err=%v", res.body, res.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a changed event")
	}
}
