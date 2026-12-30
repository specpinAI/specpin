package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"specpin.dev/specpin/internal/auth"
	"specpin.dev/specpin/internal/projectfile"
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
	resolve  wire.ResolveResponse
	status   int    // forced status for /rules
	code     string // forced code for /rules
	version  int64
	rules    []wire.Rule
	filter   wire.Filter
	releases []wire.ReleaseAnswers
	gotSince string
	gotKeys  []string
	sawCreds bool
	sent     map[string]bool // remotes in the last resolve
}

func newRepoServer(t *testing.T) *repoServer {
	f := &repoServer{t: t, version: 15, filter: wire.Filter{Mode: wire.FilterStrict, Modules: []string{"Wallet"}, Role: "backend", ContractRules: 1}}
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
	repo := wire.RepoRef{ID: repoID, DisplayName: "specpinAI/SpecpinBackend", Host: "github.com", DefaultBranch: "main", ReleasePattern: "release/*"}
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/v1/me":
		ok(w, map[string]any{"id": "u1", "email": "rahul@acme.in", "name": "Rahul"})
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
		f.gotKeys = req.RuleKeys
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
	if strings.Count(string(ex), ".specpin/") != 1 {
		t.Fatalf("exclude: %q", ex)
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
	if strings.Count(string(ex), ".specpin/") != 1 {
		t.Fatalf(".specpin/ must be in .git/info/exclude exactly once: %q", ex)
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
