package link

import (
	"errors"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// newLinkableDoc sets up a store, backed by a real repo with a small Go
// module, with slug's doc already tagged and approved at v1 (O-1), so
// Link has something to work against. It returns the store and the
// repo's single commit SHA.
func newLinkableDoc(t *testing.T, slug string) (*store.Store, string) {
	t.Helper()
	r := testrepo.New(t)
	r.Write("go.mod", "module x\n\ngo 1.22\n")
	r.Write("f.go", "package x\n\nfunc Login() {}\n")
	r.Write("f_test.go", "package x\n\nfunc TestLogin() {}\n")
	commit := r.Commit("first")

	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Import([]byte("# Doc\n- A user can log in."), slug, "Doc", "functional", "x", t0); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements(slug, 1, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in.", Quote: "A user can log in."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d, err := st.Doc(slug)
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

const goodReply = `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x.Login","role":"implements"},{"id":"x.TestLogin","role":"verifies"}]}]}`

func TestLinkHappyPath(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	res, err := Link(st, "doc", func(string) (string, error) { return goodReply, nil }, "fake", commit, Options{}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}
	if res.Attempts != 1 || res.K != 1 || len(res.Items) != 1 {
		t.Fatalf("got %+v", res)
	}
	saved, err := st.LinkItems("doc", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].Req != "O-1" || saved[0].Symbols[0].File != "f.go" {
		t.Fatalf("got %+v", saved)
	}
	d, _ := st.Doc("doc")
	ls := d.LatestLinkSet()
	if ls == nil || ls.Status != store.LinkProposed || ls.Commit != commit || ls.By != "fake" {
		t.Fatalf("got %+v", ls)
	}
}

func TestLinkNeedsApprovedDoc(t *testing.T) {
	st, _ := newLinkableDoc(t, "doc")
	// Import a second, untagged doc with no approved version.
	st.Import([]byte("# D2\n- x"), "doc2", "D2", "functional", "x", t0)
	_, err := Link(st, "doc2", func(string) (string, error) { return goodReply, nil }, "fake", "", Options{}, t0)
	if !errors.Is(err, ErrNoApprovedDoc) {
		t.Fatalf("got %v", err)
	}
}

func TestLinkRetryThenSave(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	bad := `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x.NoSuchSymbol","role":"implements"}]}]}`
	calls := 0
	res, err := Link(st, "doc", func(p string) (string, error) {
		calls++
		if calls == 1 {
			return bad, nil
		}
		if !strings.Contains(p, "was rejected") {
			t.Error("the retry prompt should list the problems")
		}
		return goodReply, nil
	}, "fake", commit, Options{}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res)
	}
	if calls != 2 || res.Attempts != 2 {
		t.Fatalf("calls=%d attempts=%d", calls, res.Attempts)
	}
}

func TestLinkRejectedTwiceSavesNothing(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	res, err := Link(st, "doc", func(string) (string, error) { return `{"items":[]}`, nil }, "fake", commit, Options{}, t0)
	if !errors.Is(err, ErrRejected) || res.Attempts != 2 {
		t.Fatalf("err=%v attempts=%d", err, res.Attempts)
	}
	if _, err := st.LinkItems("doc", 1); err == nil {
		t.Fatal("rejected link set was saved")
	}
	d, _ := st.Doc("doc")
	if len(d.LinkSets) != 0 {
		t.Fatalf("doc.json should not record a rejected link set: %+v", d.LinkSets)
	}
}

func TestLinkPrintPromptAndFrom(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	prompt, err := PromptFor(st, "doc", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "O-1") || !strings.Contains(prompt, "x.Login") {
		t.Errorf("prompt is missing expected content:\n%s", prompt)
	}

	res, err := Accept(st, "doc", goodReply, "you", commit, Options{}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}
	if res.Attempts != 1 {
		t.Fatalf("got %+v", res)
	}
}

func TestLinkOnlyChangedCarriesOver(t *testing.T) {
	st, commit := newLinkableDoc(t, "doc")
	// Approve a link set for v1 first.
	if _, err := Link(st, "doc", func(string) (string, error) { return goodReply, nil }, "fake", commit, Options{}, t0); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Doc("doc")
	ls := d.LatestLinkSet()
	now := t0.UTC()
	ls.Status, ls.ApprovedAt, ls.ApprovedBy = store.LinkApproved, &now, "Aashish"
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}

	// Import v2: O-1 unchanged, O-2 added.
	if _, err := st.Import([]byte("# Doc\n- A user can log in.\n- A user can log out."), "doc", "", "functional", "x", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRequirements("doc", 2, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in.", Quote: "A user can log in."},
		{ID: "O-2", Kind: "outcome", Text: "A user can log out.", Quote: "A user can log out."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	d, _ = st.Doc("doc")
	d.Versions[1].Status = store.Tagged
	st.SaveDoc(d)
	d.Versions[1].Status, d.Versions[1].BaselineCommit = store.Approved, commit
	st.SaveDoc(d)

	var sentPrompt string
	res, err := Link(st, "doc", func(p string) (string, error) {
		sentPrompt = p
		return `{"items":[{"req":"O-2","status":"not_implemented","how":"Nothing logs the user out yet.","symbols":[]}]}`, nil
	}, "fake", commit, Options{OnlyChanged: true}, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}
	// "O-1" legitimately still appears in the prompt's "previous links"
	// context block (by L3's design, always included when an approved
	// link set exists) -- what matters is that it's absent from the
	// Requirements section specifically, distinguishable by format
	// ("- O-1 (outcome): ..." vs. the previous-links block's "- O-1: ...").
	if strings.Contains(sentPrompt, "- O-1 (") {
		t.Error("--only changed should not send the unchanged O-1 as a requirement to link")
	}
	if !strings.Contains(sentPrompt, "- O-2 (") {
		t.Error("--only changed should send the added O-2 as a requirement to link")
	}

	byReq := map[string]store.LinkItem{}
	for _, it := range res.Items {
		byReq[it.Req] = it
	}
	if _, ok := byReq["O-1"]; !ok {
		t.Error("O-1's link should have been carried over")
	}
	if it, ok := byReq["O-2"]; !ok || it.Status != store.NotImplemented {
		t.Errorf("got %+v", byReq["O-2"])
	}
}

// newTwoReqLinkedDoc extends newLinkableDoc's baseline with a second
// requirement, O-2, links both, and approves the link set -- ready
// for a test to relink just one of them.
func newTwoReqLinkedDoc(t *testing.T) (*store.Store, string) {
	t.Helper()
	st, commit := newLinkableDoc(t, "doc")
	if err := st.SaveRequirements("doc", 1, []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A user can log in.", Quote: "A user can log in."},
		{ID: "O-2", Kind: "outcome", Text: "A user can log out.", Quote: "A user can log out."},
	}, nil); err != nil {
		t.Fatal(err)
	}
	both := `{"items":[
		{"req":"O-1","status":"implemented","how":"Logs the user in.","symbols":[{"id":"x.Login","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing logs the user out yet.","symbols":[]}
	]}`
	res, err := Link(st, "doc", func(string) (string, error) { return both, nil }, "fake", commit, Options{}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}
	if _, err := ApproveLinks(st, "doc", false, t0); err != nil {
		t.Fatal(err)
	}
	return st, commit
}

func TestRelinkOneRequirement(t *testing.T) {
	st, commit := newTwoReqLinkedDoc(t)

	var sentPrompt string
	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in differently.","symbols":[{"id":"x.Login","role":"implements"}]}]}`
	res, err := Link(st, "doc", func(p string) (string, error) {
		sentPrompt = p
		return reply, nil
	}, "fake", commit, Options{OnlyReqs: []string{"O-1"}}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}

	if strings.Contains(sentPrompt, "- O-2 (") {
		t.Error("relink should not send O-2 as a requirement to link")
	}
	if !strings.Contains(sentPrompt, "- O-1 (") {
		t.Error("relink should send O-1 as a requirement to link")
	}
}

func TestRelinkCarriesOthers(t *testing.T) {
	st, commit := newTwoReqLinkedDoc(t)

	reply := `{"items":[{"req":"O-1","status":"implemented","how":"Logs the user in differently.","symbols":[{"id":"x.Login","role":"implements"}]}]}`
	res, err := Link(st, "doc", func(string) (string, error) { return reply, nil }, "fake", commit, Options{OnlyReqs: []string{"O-1"}}, t0)
	if err != nil {
		t.Fatalf("%v %v", err, res.Problems)
	}

	byReq := map[string]store.LinkItem{}
	for _, it := range res.Items {
		byReq[it.Req] = it
	}
	if it, ok := byReq["O-1"]; !ok || it.How != "Logs the user in differently." {
		t.Errorf("got %+v", byReq["O-1"])
	}
	if it, ok := byReq["O-2"]; !ok || it.Status != store.NotImplemented {
		t.Errorf("O-2's link should have been carried over unchanged: got %+v", byReq["O-2"])
	}
}

func TestRelinkUnknownRequirement(t *testing.T) {
	st, commit := newTwoReqLinkedDoc(t)
	_, err := Link(st, "doc", func(string) (string, error) { return "", errors.New("should not be called") }, "fake", commit, Options{OnlyReqs: []string{"O-9"}}, t0)
	if err == nil || !strings.Contains(err.Error(), `"O-9"`) {
		t.Fatalf("got %v", err)
	}
}
