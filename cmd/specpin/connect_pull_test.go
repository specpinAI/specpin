package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"specpin.dev/specpin/internal/auth"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
	"specpin.dev/specpin/wire"
)

const (
	projID = "7d2c9e4a-1b3f-4c55-9a0e-2f6b8d1c3e70"
	repoID = "0a91f3c2-6e4d-4b7a-8c15-d93e2b7f4a16"
	repo2  = "11111111-2222-4333-8444-555555555555"
)

// repoServer plays the step two routes.
type repoServer struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	hits     []string
	repo     string // the repo /rules answers for
	resolve  wire.ResolveResponse
	status   int    // forced status for /rules
	code     string // forced code for /rules
	version  int64
	rules    []wire.Rule
	filter   wire.Filter
	releases []wire.ReleaseAnswers
	gotSince string
	gotKeys  []string
	cutAt    time.Time
	sawCreds bool
	sent     map[string]bool // remotes in the last resolve
}

func newRepoServer(t *testing.T) *repoServer {
	f := &repoServer{t: t, repo: repoID, version: 15, filter: wire.Filter{Mode: wire.FilterStrict, Modules: []string{"Wallet"}, Role: "backend", ContractRules: 1}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	t.Setenv(auth.EnvServer, f.srv.URL)
	t.Setenv(auth.EnvToken, "spn_test")
	return f
}

func ok(w http.ResponseWriter, v any) { writeJSON(w, 200, map[string]any{"success": true, "data": v}) }

func (f *repoServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	if bytes.Contains(body, []byte("SECRET")) || strings.Contains(r.URL.String(), "SECRET") {
		f.sawCreds = true
	}
	if r.Header.Get("X-Specpin-Wire") != "1" {
		f.t.Errorf("%s %s without X-Specpin-Wire", r.Method, r.URL.Path)
	}
	f.hits = append(f.hits, r.Method+" "+r.URL.EscapedPath())
	repo := wire.RepoRef{ID: f.repo, DisplayName: "specpinAI/SpecpinBackend", Host: "github.com", DefaultBranch: "main", ReleasePattern: "release/*"}
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/v1/me":
		ok(w, map[string]any{"id": "u1", "email": "rahul@acme.in", "name": "Rahul"})
	case r.Method == "GET" && r.URL.Path == "/api/v1/repos/"+f.repo:
		if f.status != 0 {
			writeJSON(w, f.status, map[string]any{"success": false, "code": f.code, "message": "no"})
			return
		}
		ok(w, wire.RepoStatus{Repo: repo, Project: wire.ProjectRef{ID: projID, Name: "Wallet"}, Role: "owner", RulesVersion: f.version})
	case r.Method == "POST" && r.URL.Path == "/api/v1/repos/resolve":
		var req wire.ResolveRequest
		_ = json.Unmarshal(body, &req)
		f.sent = map[string]bool{}
		for _, rm := range req.Remotes {
			f.sent[rm.Name] = true
		}
		res := wire.ResolveResponse{Unmatched: f.resolve.Unmatched}
		for _, m := range f.resolve.Matches {
			if f.sent[m.Remote] {
				res.Matches = append(res.Matches, m)
			}
		}
		ok(w, res)
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/rules"):
		f.gotSince = r.URL.Query().Get("since")
		if f.status != 0 {
			writeJSON(w, f.status, map[string]any{"success": false, "code": f.code, "message": "no"})
			return
		}
		if f.gotSince == itoa(f.version) {
			ok(w, wire.RulesResponse{WireVersion: 1, Version: f.version, Changed: false})
			return
		}
		ok(w, wire.RulesResponse{WireVersion: 1, Project: wire.ProjectRef{ID: projID, Name: "Wallet"}, Repo: repo,
			Version: f.version, Changed: true, Filter: f.filter, Rules: f.rules, Releases: f.releases})
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/missing"):
		var req wire.ReleaseMissingRequest
		_ = json.Unmarshal(body, &req)
		if f.status != 0 {
			writeJSON(w, f.status, map[string]any{"success": false, "code": f.code, "message": "no"})
			return
		}
		f.gotKeys, f.cutAt = req.RuleKeys, req.CutAt
		var as []wire.RuleDecision
		for _, k := range req.RuleKeys {
			d := wire.DecisionPending
			if k == "FR-9" {
				d = wire.DecisionSkip
			}
			as = append(as, wire.RuleDecision{RuleKey: k, Decision: d})
		}
		ok(w, wire.ReleaseMissingResponse{Answers: as})
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(404)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func match(remoteName, id string) wire.Match {
	return wire.Match{Remote: remoteName, Repo: wire.RepoRef{ID: id, DisplayName: "specpinAI/SpecpinBackend", Host: "github.com", GitHubRepoID: 812345678},
		Project: wire.ProjectRef{ID: projID, Name: "Wallet"}, Role: "owner"}
}

// inRepo makes a git repo with the given remotes and runs commands there.
func inRepo(t *testing.T, remotes ...string) *testrepo.Repo {
	t.Helper()
	setup(t)
	repo := testrepo.New(t)
	for i := 0; i+1 < len(remotes); i += 2 {
		repo.AddRemote(remotes[i], remotes[i+1])
	}
	repo.Chdir(t)
	return repo
}

func exitCode(err error) int {
	var x *exitError
	if errors.As(err, &x) {
		return x.code
	}
	var u usageError
	if errors.As(err, &u) {
		return 2
	}
	if err != nil {
		return 1
	}
	return 0
}

func TestConnectOneMatch(t *testing.T) {
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "https://x-access-token:ghs_SECRET@github.com/specpinAI/SpecpinBackend.git")
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{match("origin", repoID)}}
	var out bytes.Buffer
	if err := cmdConnect(nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Looking up origin -> github.com/specpinai/specpinbackend", "Connected: project Wallet, repo specpinAI/SpecpinBackend.", "You are: owner.", "Next: specpin pull"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if f.sawCreds || strings.Contains(out.String(), "SECRET") {
		t.Fatal("a credential from the remote URL reached the server or the output")
	}
	pf, _, err := projectfile.Read(repo.Dir)
	if err != nil || pf.Repo != repoID || pf.GitHubRepoID != 812345678 {
		t.Fatalf("specpin.yaml: %+v %v", pf, err)
	}
	ex, _ := os.ReadFile(filepath.Join(repo.Dir, ".git", "info", "exclude"))
	if !strings.HasSuffix(string(ex), "\n.specpin/*\n!.specpin/links/\n") {
		t.Fatalf("exclude: %q", ex)
	}
	if at, _ := os.ReadFile(filepath.Join(repo.Dir, ".gitattributes")); string(at) != ".specpin/links/** linguist-generated=true\n" || !strings.Contains(out.String(), "git add specpin.yaml .gitattributes") {
		t.Fatalf(".gitattributes from day one: %q\n%s", at, out.String())
	}
	if _, err := os.Stat(filepath.Join(repo.Dir, ".gitignore")); err == nil {
		t.Fatal("connect must never write .gitignore")
	}
}

func TestConnectAlreadyConnected(t *testing.T) {
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "git@github.com:specpinAI/SpecpinBackend.git")
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{match("origin", repoID)}}
	_ = projectfile.Write(repo.Dir, projectfile.File{Project: projID, Repo: repoID})
	var out bytes.Buffer
	if err := cmdConnect(nil, &out, &out); err != nil || !strings.Contains(out.String(), "Already connected to Wallet. Added a line to .gitattributes") {
		t.Fatalf("connected by an earlier version: %v\n%s", err, out.String())
	}
	if err := cmdConnect(nil, &out, &out); err != nil || !strings.Contains(out.String(), "Already connected to Wallet. Nothing to do.") {
		t.Fatalf("same repo: %v\n%s", err, out.String())
	}
	_ = projectfile.Write(repo.Dir, projectfile.File{Project: projID, Repo: repo2})
	err := cmdConnect(nil, &out, &out)
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("different repo needs --force: %v", err)
	}
	if err := cmdConnect([]string{"--force"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if pf, _, _ := projectfile.Read(repo.Dir); pf.Repo != repoID {
		t.Fatalf("--force didn't replace: %+v", pf)
	}
}

func TestConnectTwoMatches(t *testing.T) {
	f := newRepoServer(t)
	inRepo(t, "origin", "https://github.com/me/x", "upstream", "https://github.com/acme/x")
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{match("origin", repo2), match("upstream", repoID)}}
	err := cmdConnect(nil, io.Discard, io.Discard)
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "origin and upstream") || !strings.Contains(err.Error(), "--remote") {
		t.Fatalf("got %v", err)
	}
	if err := cmdConnect([]string{"--remote", "upstream"}, io.Discard, io.Discard); err != nil {
		t.Fatalf("--remote upstream: %v", err)
	}
}

func TestConnectNoMatchAndNotMember(t *testing.T) {
	f := newRepoServer(t)
	inRepo(t, "origin", "https://github.com/acme/x")
	f.resolve = wire.ResolveResponse{Unmatched: []wire.Unmatched{{Remote: "origin", Reason: wire.ReasonNotConnected}}}
	err := cmdConnect(nil, io.Discard, io.Discard)
	if exitCode(err) != 4 || !strings.Contains(err.Error(), "isn't in a specpin project yet") {
		t.Fatalf("not connected: %v", err)
	}
	f.resolve = wire.ResolveResponse{Unmatched: []wire.Unmatched{{Remote: "origin", Reason: wire.ReasonNotMember}}}
	err = cmdConnect(nil, io.Discard, io.Discard)
	if exitCode(err) != 4 || !strings.Contains(err.Error(), "Ask its owner to add rahul@acme.in") {
		t.Fatalf("not member must give the caller's own email: %v", err)
	}
}

func TestConnectNoRemoteAndNotRepo(t *testing.T) {
	newRepoServer(t)
	inRepo(t)
	if err := cmdConnect(nil, io.Discard, io.Discard); exitCode(err) != 1 || !strings.Contains(err.Error(), "has no remote") {
		t.Fatalf("no remote: %v", err)
	}
	if err := os.Chdir(t.TempDir()); err != nil { // inRepo goes back afterwards
		t.Fatal(err)
	}
	if err := cmdConnect(nil, io.Discard, io.Discard); exitCode(err) != 1 || !strings.Contains(err.Error(), "inside a git repository") {
		t.Fatalf("not a repo: %v", err)
	}
}

func TestConnectNotLoggedIn(t *testing.T) {
	newRepoServer(t)
	inRepo(t, "origin", "https://github.com/acme/x")
	t.Setenv(auth.EnvToken, "")
	if err := cmdConnect(nil, io.Discard, io.Discard); exitCode(err) != 4 || !strings.Contains(err.Error(), "specpin login") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectAddsExclude(t *testing.T) {
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "https://github.com/specpinAI/SpecpinBackend")
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{match("origin", repoID)}}
	for i := 0; i < 2; i++ { // the second run is "already connected" and must not add the line again
		if err := cmdConnect(nil, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	ex, _ := os.ReadFile(filepath.Join(repo.Dir, ".git", "info", "exclude"))
	if strings.Count(string(ex), "\n.specpin/*\n!.specpin/links/\n") != 1 || strings.Count(string(ex), ".specpin/") != 2 {
		t.Fatalf("the two lines must be in .git/info/exclude exactly once: %q", ex)
	}
	if _, err := os.Stat(filepath.Join(repo.Dir, ".gitignore")); !os.IsNotExist(err) {
		t.Fatal("never .gitignore")
	}
}

func TestConnectOutputGolden(t *testing.T) {
	f := newRepoServer(t)
	inRepo(t, "origin", "git@github.com:specpinAI/SpecpinBackend.git")
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{match("origin", repoID)}}
	checkGolden(t, "connect", mustRun(t, "connect"))
}

func TestConnectJSON(t *testing.T) {
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "https://github.com/specpinAI/SpecpinBackend", "backup", "/srv/git/x.git")
	m := match("origin", repoID)
	m.Warning = wire.WarningDifferentRoot
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{m}}
	for _, changed := range []bool{true, false} {
		var out, errOut bytes.Buffer
		if err := run([]string{"connect", "--json"}, &out, &errOut); err != nil {
			t.Fatal(err)
		}
		var res connectResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.Connected || res.Changed != changed || res.Match.Project.Name != "Wallet" {
			t.Fatalf("%v %s", err, out.String())
		}
		if !strings.Contains(errOut.String(), "looks like a different repository") {
			t.Fatalf("the warning goes to stderr, away from the JSON: %q", errOut.String())
		}
	}
	if f.sent["backup"] {
		t.Fatal("a folder on this computer was sent to the server")
	}
	if pf, _, err := projectfile.Read(repo.Dir); err != nil || pf.Repo != repoID {
		t.Fatalf("%+v %v", pf, err)
	}
}

func TestConnectBrokenFile(t *testing.T) {
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "https://github.com/specpinAI/SpecpinBackend")
	f.resolve = wire.ResolveResponse{Matches: []wire.Match{match("origin", repoID)}}
	repo.Write("specpin.yaml", "version: 1\nproject: Wallet\n")
	if err := cmdConnect(nil, io.Discard, io.Discard); exitCode(err) != 1 || !strings.Contains(err.Error(), "specpin.yaml line 2") {
		t.Fatalf("got %v", err)
	}
	if err := cmdConnect([]string{"--force"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if pf, _, err := projectfile.Read(repo.Dir); err != nil || pf.Repo != repoID {
		t.Fatalf("%+v %v", pf, err)
	}
}

// --- pull ---

// hashOf is the server's hash of a rule's text.
func hashOf(text string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text)))
}

func r(key string, v int, text string) wire.Rule {
	return wire.Rule{ID: key, Key: key, Version: v, Kind: wire.KindFunctional, Text: text, TextHash: hashOf(text), Module: "Wallet", Roles: []string{"backend"}}
}

func connected(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := inRepo(t, "origin", "https://github.com/specpinAI/SpecpinBackend")
	_ = projectfile.Write(repo.Dir, projectfile.File{Project: projID, ProjectName: "Wallet", Repo: repoID})
	return repo
}

// localLink links rule key's local requirement (text) to symbol, the way a
// repo did before it was connected.
func localLink(t *testing.T, st *store.Store, slug, key, text, symbol string) {
	t.Helper()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	d, err := st.Doc(slug)
	if errors.Is(err, store.ErrNoDoc) {
		d = &store.Doc{Slug: slug, Title: slug, Versions: []store.Version{{N: 1, Status: store.Approved, ApprovedAt: &at}}}
		err = nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var reqs []store.Requirement
	var items []store.LinkItem
	if len(d.LinkSets) > 0 {
		reqs, _ = st.Requirements(slug, 1)
		items, _ = st.LinkItems(slug, d.LatestLinkSet().K)
	}
	reqs = append(reqs, store.Requirement{ID: key, Kind: "functional", Text: text})
	items = append(items, store.LinkItem{Req: key, Status: store.Implemented, How: "It does.", Symbols: []store.SymbolRef{{ID: symbol, Role: store.Implements}}})
	if err := st.SaveRequirements(slug, 1, reqs, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLinkItems(slug, 1, 1, items); err != nil {
		t.Fatal(err)
	}
	d.LinkSets = []store.LinkSetMeta{{K: 1, DocVersion: 1, Status: store.LinkApproved, CreatedAt: at, ApprovedAt: &at}}
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
}

// pulledLinks reads the links to the pulled rules as they are stored.
func pulledLinks(t *testing.T, st *store.Store) []remote.Link {
	t.Helper()
	cp, err := remote.Load(st.Root)
	if err != nil {
		t.Fatal(err)
	}
	l, err := remote.LoadLinks(st, cp)
	if err != nil {
		t.Fatal(err)
	}
	return l.All
}

func TestPullFirstThenDiffThenUnchanged(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	st := store.At(repo.Dir)
	localLink(t, st, "wallet", "FR-3", "Login locks after 10 failed attempts", "x/wallet.ApproveRefund")
	localLink(t, st, "wallet", "FR-7", "x", "x/wallet.OldThing")
	localLink(t, st, "wallet", "FR-99", "Not in the project", "x/wallet.Local")
	f.rules = []wire.Rule{r("FR-3", 1, "Login locks after 10 failed attempts"), r("FR-7", 1, "x")}

	checkGolden(t, "pull_first", mustRun(t, "pull"))
	if f.gotSince != "0" {
		t.Fatalf("first pull sends since=0, got %q", f.gotSince)
	}
	ls := pulledLinks(t, st)
	if len(ls) != 2 || ls[0].State != store.LinkCurrent || ls[0].RuleVersion != 1 {
		t.Fatalf("same text on first pull stays current, and a rule the project doesn't have isn't taken over: %+v", ls)
	}

	f.version = 17
	f.rules = []wire.Rule{r("FR-3", 2, "Login locks after 5 failed attempts"), r("FR-20", 1, "Refund needs a reason code")}
	checkGolden(t, "pull_changes", mustRun(t, "pull"))
	ls = pulledLinks(t, st)
	if f.gotSince != "15" || ls[0].State != store.LinkNeedsRecheck || ls[1].State != store.LinkOrphaned {
		t.Fatalf("since=%s links=%+v", f.gotSince, ls)
	}
	before, _ := remote.Load(repo.Dir)
	if was, ok := before.PreviousText("FR-3", 1); !ok || was != "Login locks after 10 failed attempts" {
		t.Fatalf("the old wording is kept while a link needs it: %+v", before.Previous)
	}
	d, err := st.Doc(store.PulledDoc)
	if err != nil || len(d.Versions) != 2 || d.Baseline().RulesVersion != 17 || len(d.LinkSets) != 0 || !d.LinksMoved {
		t.Fatalf("%+v %v", d, err)
	}
	if local, _ := st.LocalDocs(); len(local) != 1 {
		t.Fatalf("local docs stay: %+v", local)
	}

	now = func() time.Time { return time.Now().Add(time.Hour) }
	defer func() { now = time.Now }()
	if out := mustRun(t, "pull"); out != "Rules v17, already current.\n" {
		t.Fatalf("unchanged: %q", out)
	}
	after, _ := remote.Load(repo.Dir)
	if !after.CheckedAt.After(before.CheckedAt) || !after.PulledAt.Equal(before.PulledAt) || after.Version != 17 {
		t.Fatalf("only checked_at moves: before %+v after %+v", before, after)
	}
}

// Two docs can both have an FR-3. Only the one with the same words is meant.
func TestPullTakesOverOnlyTheRightLocalLink(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	st := store.At(repo.Dir)
	localLink(t, st, "a", "FR-3", "Something else", "x/a.Wrong")
	localLink(t, st, "b", "FR-3", "Login locks after 5 failed attempts", "x/b.Right")
	localLink(t, st, "a", "FR-4", "One thing", "x/a.One")
	localLink(t, st, "b", "FR-4", "Another thing", "x/b.Another")
	f.rules = []wire.Rule{r("FR-3", 4, "Login locks after 5 failed attempts"), r("FR-4", 1, "A third thing")}
	mustRun(t, "pull")
	if ls := pulledLinks(t, st); len(ls) != 1 || ls[0].ID != "x/b.Right" || ls[0].RuleVersion != 4 || ls[0].State != store.LinkCurrent {
		t.Fatalf("got %+v", ls)
	}
}

// Marking links after a pull must not swallow a proposal that still waits.
func TestPullKeepsAProposalWaiting(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	st := store.At(repo.Dir)
	localLink(t, st, "wallet", "FR-3", "a", "x/wallet.A")
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	mustRun(t, "pull")
	d, _ := st.Doc(store.PulledDoc)
	d.LinkSets = append(d.LinkSets, store.LinkSetMeta{K: 1, DocVersion: 1, Status: store.LinkProposed})
	if err := st.SaveLinkItems(d.Slug, 1, 1, []store.LinkItem{{Req: "FR-3", Status: store.NotImplemented, How: "Waiting."}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}
	f.version, f.rules = 16, []wire.Rule{r("FR-3", 2, "b")}
	mustRun(t, "pull")
	d, _ = st.Doc(store.PulledDoc)
	last := d.LatestLinkSet()
	items, _ := st.LinkItems(d.Slug, last.K)
	if last.K != 1 || last.Status != store.LinkProposed || items[0].How != "Waiting." || pulledLinks(t, st)[0].State != store.LinkNeedsRecheck {
		t.Fatalf("%+v %+v", d.LinkSets, items)
	}
}

// specpin.yaml was replaced: the other project's FR-3 is another rule, even
// when both are at version 1.
func TestPullAfterTheRepoChanged(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	st := store.At(repo.Dir)
	localLink(t, st, "wallet", "FR-3", "a", "x/wallet.A")
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	mustRun(t, "pull")
	_ = projectfile.Write(repo.Dir, projectfile.File{Project: projID, ProjectName: "Shop", Repo: repo2})
	if err := run([]string{"docs"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "names another repo. Run specpin pull") {
		t.Fatalf("the old project's rules must not be used: %v", err)
	}
	f.repo, f.version, f.rules = repo2, 3, []wire.Rule{r("FR-3", 1, "something else")}
	out := mustRun(t, "pull")
	if f.gotSince != "0" || !strings.Contains(out, "Rules v3 (new copy)") {
		t.Fatalf("since=%s\n%s", f.gotSince, out)
	}
	if ls := pulledLinks(t, st); len(ls) != 1 || ls[0].State != store.LinkNeedsRecheck {
		t.Fatalf("got %+v", ls)
	}
}

func TestPullDryRunWritesNothing(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	var out bytes.Buffer
	if err := cmdPull([]string{"--dry-run"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Load(repo.Dir); !errors.Is(err, store.ErrNoRules) || !strings.Contains(out.String(), "dry run") {
		t.Fatalf("dry run wrote a copy or didn't say so: %v\n%s", err, out.String())
	}
}

func TestPullJSON(t *testing.T) {
	f := newRepoServer(t)
	connected(t)
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	var out bytes.Buffer
	if err := cmdPull([]string{"--json"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	var res pullResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || res.Version != 15 || len(res.New) != 1 || res.Saved != 1 {
		t.Fatalf("json: %v %s", err, out.String())
	}
}

func TestPullRemovedKeepsFiles(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	if err := cmdPull(nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	f.status, f.code, f.version = 403, "not_a_member", 16
	err := cmdPull(nil, io.Discard, io.Discard)
	if exitCode(err) != 4 || err.Error() != "You're no longer a member of Wallet. Ask its owner if this is a mistake." {
		t.Fatalf("got %v", err)
	}
	if c, err := remote.Load(repo.Dir); err != nil || c.Version != 15 {
		t.Fatalf("decided Dec 30: nothing is deleted: %+v %v", c, err)
	}
}

func TestPullNeverAMember(t *testing.T) {
	f := newRepoServer(t)
	connected(t)
	f.status, f.code = 403, "not_a_member"
	err := cmdPull(nil, io.Discard, io.Discard)
	if exitCode(err) != 4 || !strings.Contains(err.Error(), "Ask its owner to add rahul@acme.in") {
		t.Fatalf("teammate before being added: %v", err)
	}
}

func TestPullErrorsTable(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   string
		exit   int
	}{
		{404, "repo_not_connected", "This repo was removed from Wallet on the dashboard. Ask the owner, or delete specpin.yaml.", 4},
		{404, "project_not_found", "The project in specpin.yaml no longer exists.", 4},
		{401, "unauthorized", "Your login has ended. Run specpin login.", 4},
		{426, "upgrade_required", "too old for the server", 4},
		{429, "rate_limited", "Too many requests. Try again in a minute.", 1},
		{502, "", "had a problem. Try again in a minute.", 1},
	}
	for _, c := range cases {
		f := newRepoServer(t)
		connected(t)
		f.status, f.code = c.status, c.code
		err := cmdPull(nil, io.Discard, io.Discard)
		if exitCode(err) != c.exit || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d %s: exit %d %v", c.status, c.code, exitCode(err), err)
		}
	}
}

func TestPullOffline(t *testing.T) {
	f := newRepoServer(t)
	connected(t)
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	_ = cmdPull(nil, io.Discard, io.Discard)
	f.srv.Close()
	now = func() time.Time { return time.Now().Add(49 * time.Hour) }
	defer func() { now = time.Now }()
	err := cmdPull(nil, io.Discard, io.Discard)
	if exitCode(err) != 1 || !strings.Contains(err.Error(), "Your rules are v15 from 2 days ago; verify will use them.") {
		t.Fatalf("offline: %v", err)
	}
}

func TestPullNotConnected(t *testing.T) {
	newRepoServer(t)
	inRepo(t, "origin", "https://github.com/acme/x")
	if err := cmdPull(nil, io.Discard, io.Discard); exitCode(err) != 1 || !strings.Contains(err.Error(), "Run specpin connect") {
		t.Fatalf("got %v", err)
	}
}

func TestPullWarnsWhenNoRemoteMatches(t *testing.T) {
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "https://github.com/someone/copy")
	_ = projectfile.Write(repo.Dir, projectfile.File{Project: projID, Repo: repoID})
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	var out bytes.Buffer
	if err := cmdPull(nil, &out, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "specpin.yaml points to specpinAI/SpecpinBackend but no remote here does") {
		t.Fatalf("no warning:\n%s", out.String())
	}
}

func TestPullUntaggedNotice(t *testing.T) {
	f := newRepoServer(t)
	connected(t)
	f.filter = wire.Filter{Mode: wire.FilterStrict, Untagged: true, Role: "backend"}
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	var out bytes.Buffer
	_ = cmdPull(nil, &out, &out)
	if !strings.Contains(out.String(), "isn't tied to modules yet") || !strings.Contains(out.String(), "all modules as backend") {
		t.Fatalf("untagged:\n%s", out.String())
	}
}

func TestPullUnchanged(t *testing.T) {
	f := newRepoServer(t)
	repo := connected(t)
	f.rules = []wire.Rule{r("FR-3", 1, "a")}
	if err := cmdPull(nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	before, _ := remote.Load(repo.Dir)
	now = func() time.Time { return time.Now().Add(time.Hour) }
	defer func() { now = time.Now }()
	var out bytes.Buffer
	if err := cmdPull(nil, &out, &out); err != nil || out.String() != "Rules v15, already current.\n" {
		t.Fatalf("%v %q", err, out.String())
	}
	after, _ := remote.Load(repo.Dir)
	if f.gotSince != "15" || !after.CheckedAt.After(before.CheckedAt) || !after.PulledAt.Equal(before.PulledAt) || len(after.Rules) != 1 {
		t.Fatalf("only checked_at moves: since=%s before=%+v after=%+v", f.gotSince, before, after)
	}
}
