package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"specpin.dev/specpin/internal/agent/agenttest"
	"specpin.dev/specpin/internal/ci"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
	"specpin.dev/specpin/wire"
)

const (
	ghRequestToken = "ghs-request-SECRET"
	ghIDToken      = "eyJ-id-token-SECRET"
	ciToken        = "spci_SECRET"
)

// ciServer plays specpin's server for `specpin ci`, and GitHub's token
// endpoint for the job.
type ciServer struct {
	t    *testing.T
	srv  *httptest.Server
	repo *testrepo.Repo

	mu        sync.Mutex
	rules     []wire.Rule
	approvals []wire.Approval
	ignore    []string
	judge     func(wire.JudgeRequest) (int, any) // the answer, or a status with a code
	shortlist func(wire.ShortlistRequest) (int, any)
	confirm   func(wire.ConfirmRequest) (int, any)
	run       func(wire.CheckRun) (int, any)
	lasts     time.Duration // how long a specpin token lasts

	trades   int
	judged   []wire.JudgeRequest
	listed   []wire.ShortlistRequest
	confirms []wire.ConfirmRequest
	runs     []wire.CheckRun
}

type failed struct{ Code string }

// setupCI is a job of GitHub Actions for pull request 14, which goes from the
// feature branch to main. As actions/checkout does, it has GitHub's merge
// commit checked out.
func setupCI(t *testing.T, code string, more ...string) *ciServer {
	t.Helper()
	f, repo := setupRelease(t)
	repo.Git("merge", "-q", "origin/main")
	s := &ciServer{t: t, repo: repo, rules: f.rules, lasts: 15 * time.Minute}
	repo.Write("wallet/wallet.go", code)
	repo.Write("README.md", "A wallet.")
	for i := 0; i+1 < len(more); i += 2 {
		repo.Write(more[i], more[i+1])
	}
	head := repo.Commit("the PR")
	repo.Git("checkout", "-q", "--detach", "origin/main")
	repo.Git("merge", "-q", "--no-ff", "-m", "Merge "+head+" into main", head)
	if err := os.RemoveAll(filepath.Join(repo.Dir, ".specpin", "docs")); err != nil { // a runner has nothing from before
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Join(repo.Dir, ".specpin", "remote"))
	_ = os.RemoveAll(filepath.Join(repo.Dir, ".specpin", "cache"))

	s.judge = func(wire.JudgeRequest) (int, any) {
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictDrifted, Why: "A refund can be 0, and the rule wants more.", ProposedRule: "A second person approves a refund, which can be 0."}
	}
	s.shortlist = func(wire.ShortlistRequest) (int, any) { return 200, wire.ShortlistAnswer{} }
	s.confirm = func(wire.ConfirmRequest) (int, any) { return 200, wire.ConfirmAnswer{} }
	s.run = func(r wire.CheckRun) (int, any) {
		return 200, wire.CheckAnswer{RunID: r.RunID, Findings: len(r.Findings), Notes: len(r.Notes), Conclusion: "neutral"}
	}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)

	event := filepath.Join(t.TempDir(), "event.json")
	body := fmt.Sprintf(`{"pull_request":{"number":14,"head":{"sha":%q,"ref":"feature/wallet","repo":{"id":1}},"base":{"ref":"main","sha":"old","repo":{"id":1}}}}`, head)
	if err := os.WriteFile(event, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "pull_request", "GITHUB_EVENT_PATH": event, "GITHUB_SHA": repo.Git("rev-parse", "HEAD"),
		"GITHUB_RUN_ID": "987", "GITHUB_RUN_ATTEMPT": "2",
		"ACTIONS_ID_TOKEN_REQUEST_URL": s.srv.URL + "/gh/token?api-version=2.0", "ACTIONS_ID_TOKEN_REQUEST_TOKEN": ghRequestToken,
		"SPECPIN_SERVER": s.srv.URL, "SPECPIN_TOKEN": "",
	} {
		t.Setenv(k, v)
	}
	return s
}

func (s *ciServer) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/gh/token" {
		if r.URL.Query().Get("audience") != "specpin.dev" || r.Header.Get("Authorization") != "Bearer "+ghRequestToken {
			s.t.Errorf("asked GitHub with %s and %v", r.URL, r.Header)
		}
		writeJSON(w, 200, map[string]string{"value": ghIDToken})
		return
	}
	read := func(v any) {
		if err := json.NewDecoder(r.Body).Decode(v); err != nil {
			s.t.Errorf("%s: %v", r.URL.Path, err)
		}
	}
	answer := func(status int, v any) {
		if f, bad := v.(failed); bad {
			writeJSON(w, status, map[string]any{"success": false, "code": f.Code, "message": "no"})
			return
		}
		ok(w, v)
	}
	if r.URL.Path == "/api/v1/auth/oidc" {
		var req wire.OIDCTradeRequest
		read(&req)
		if req.Token != ghIDToken || r.Header.Get("Authorization") != "" {
			s.t.Errorf("traded %q", req.Token)
		}
		s.trades++
		ok(w, wire.OIDCTradeAnswer{Token: ciToken, RepoID: repoID, ExpiresAt: time.Now().Add(s.lasts)})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+ciToken {
		s.t.Errorf("%s without the CI token", r.URL.Path)
	}
	switch r.URL.Path {
	case "/api/v1/repos/" + repoID + "/rules":
		ok(w, wire.RulesResponse{WireVersion: 1, Project: wire.ProjectRef{ID: projID, Name: "Wallet"}, Repo: wire.RepoRef{ID: repoID, DisplayName: "specpinAI/SpecpinBackend", Host: "github.com"},
			Version: 17, Changed: true, Rules: s.rules, Approvals: s.approvals, Ignore: s.ignore})
	case "/api/v1/judge":
		var req wire.JudgeRequest
		read(&req)
		s.judged = append(s.judged, req)
		judge := s.judge
		s.mu.Unlock() // it may take its time
		status, v := judge(req)
		s.mu.Lock()
		answer(status, v)
	case "/api/v1/link/shortlist":
		var req wire.ShortlistRequest
		read(&req)
		s.listed = append(s.listed, req)
		answer(s.shortlist(req))
	case "/api/v1/link/confirm":
		var req wire.ConfirmRequest
		read(&req)
		s.confirms = append(s.confirms, req)
		answer(s.confirm(req))
	case "/api/v1/repos/" + repoID + "/checks":
		var req wire.CheckRun
		read(&req)
		s.runs = append(s.runs, req)
		answer(s.run(req))
	default:
		s.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(404)
	}
}

// ci runs `specpin ci`, and checks what must hold for every run.
func (s *ciServer) ci(args ...string) (string, error) {
	s.t.Helper()
	before := s.repo.Status()
	var out bytes.Buffer
	err := cmdCI(args, &out)
	all := out.String()
	if err != nil {
		all += err.Error()
	}
	for _, secret := range []string{"SECRET", "return amount", "func PayRefund"} {
		if strings.Contains(all, secret) {
			s.t.Errorf("the output has %q in it:\n%s", secret, all)
		}
	}
	if after := s.repo.Status(); after != before {
		s.t.Errorf("CI changed the work tree:\n%s", after)
	}
	_ = filepath.Walk(s.repo.Dir, func(p string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("SECRET")) {
				s.t.Errorf("%s has a token in it", p)
			}
		}
		return nil
	})
	return out.String(), err
}

func (s *ciServer) onlyRun() wire.CheckRun {
	s.t.Helper()
	if len(s.runs) != 1 {
		s.t.Fatalf("%d runs were sent", len(s.runs))
	}
	return s.runs[0]
}

func kinds(fs []wire.Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, strings.TrimSpace(f.Kind+" "+f.RuleKey+" "+shortSymbolID(f.Symbol)))
	}
	return strings.Join(out, ", ")
}

var brokenRefund = strings.Replace(walletCode, "amount > 0", "amount >= 0", 1)

// ---- the run ----

func TestCIRefusesOutsideActions(t *testing.T) {
	setupCI(t, walletCode)
	for k, v := range map[string]string{"GITHUB_ACTIONS": "", "GITHUB_EVENT_NAME": "push"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			err := cmdCI(nil, &bytes.Buffer{})
			if exitCode(err) != 2 || err.Error() != "specpin ci runs in GitHub Actions on pull requests. Locally, use specpin release check --target <branch>." {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestCINeedsIDTokenPermission(t *testing.T) {
	s := setupCI(t, walletCode)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", "")
	if _, err := s.ci(); exitCode(err) != 4 || err.Error() != "This job can't get a GitHub OIDC token. Add `permissions: id-token: write` to the workflow." {
		t.Fatalf("got %v", err)
	}
	b, _ := os.ReadFile(os.Getenv("GITHUB_EVENT_PATH"))
	_ = os.WriteFile(os.Getenv("GITHUB_EVENT_PATH"), bytes.Replace(b, []byte(`"repo":{"id":1}`), []byte(`"repo":{"id":2}`), 1), 0o644)
	if _, err := s.ci(); exitCode(err) != 4 || !strings.Contains(err.Error(), "from forks") {
		t.Fatalf("got %v", err)
	}
}

func TestCIUsesPRHeadNotMergeSHA(t *testing.T) {
	s := setupCI(t, brokenRefund)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	run := s.onlyRun()
	if merge := s.repo.Git("rev-parse", "HEAD"); run.HeadSHA == merge || run.HeadSHA != s.repo.Git("rev-parse", "HEAD^2") || run.TargetSHA != s.repo.Git("rev-parse", "origin/main") {
		t.Fatalf("got %+v", run)
	}

	// A shallow checkout doesn't have the PR's commit.
	b, _ := os.ReadFile(os.Getenv("GITHUB_EVENT_PATH"))
	_ = os.WriteFile(os.Getenv("GITHUB_EVENT_PATH"), bytes.Replace(b, []byte(run.HeadSHA), []byte(strings.Repeat("ab", 20)), 1), 0o644)
	if _, err := s.ci(); exitCode(err) != 4 || !strings.Contains(err.Error(), "fetch-depth: 0") {
		t.Fatalf("got %v", err)
	}
	if last := s.runs[len(s.runs)-1]; last.Outcome != wire.OutcomeCouldntCheck || !strings.Contains(last.Reason, "fetch-depth: 0") {
		t.Fatalf("got %+v", last)
	}
}

func TestCISendsOneRun(t *testing.T) {
	s := setupCI(t, brokenRefund, "wallet/hold.go", "package wallet\n\nfunc Hold() int { return 1 }\n")
	out, err := s.ci()
	if err != nil {
		t.Fatalf("a run that was sent ends with 0, whatever it found: %v\n%s", err, out)
	}
	run := s.onlyRun()
	if run.PRNumber != 14 || run.TargetBranch != "main" || run.RunID != "987-2" || run.Outcome != "checked" || run.FullScan || kinds(run.Findings) != "drift FR-1 wallet.PayRefund, not_covered  wallet.Hold" {
		t.Fatalf("got %+v", run)
	}
	d := run.Findings[0]
	if d.Text != "A refund can be 0, and the rule wants more." || d.ProposedRule == "" || d.BodyHash == "" || d.Module != "Wallet" {
		t.Fatalf("got %+v", d)
	}
	head := run.HeadSHA
	checkGolden(t, "ci", strings.NewReplacer(shortSHA(head), "HEADSHA").Replace(out))
}

func TestCIRetrySameRunID(t *testing.T) {
	s := setupCI(t, brokenRefund)
	for i := 0; i < 2; i++ {
		if _, err := s.ci(); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.runs) != 2 || !reflect.DeepEqual(s.runs[0], s.runs[1]) {
		t.Fatalf("the same run sent again must be the same: %+v", s.runs)
	}
}

func TestCIRefusesOver500(t *testing.T) {
	var many strings.Builder
	many.WriteString("package wallet\n")
	for i := 0; i < 501; i++ {
		fmt.Fprintf(&many, "\nfunc F%d() int { return %d }\n", i, i)
	}
	s := setupCI(t, walletCode, "wallet/many.go", many.String())
	if _, err := s.ci(); exitCode(err) != 4 || err.Error() != "This PR has 501 findings; specpin takes 500 at most. Split the PR." || len(s.runs) != 0 {
		t.Fatalf("%v, %d runs", err, len(s.runs))
	}
}

// A project with hundreds of rules nobody built yet isn't a PR that is too big.
func TestCIRulesWithoutCodeGiveWay(t *testing.T) {
	s := setupCI(t, brokenRefund)
	for i := 0; i < 600; i++ {
		s.rules = append(s.rules, r(fmt.Sprintf("NEW-%d", i), 1, "Something new."))
	}
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	run := s.onlyRun()
	if len(run.Findings) != 500 || run.Findings[0].Kind != wire.KindDrift || len(run.Notes) != 1 || run.Notes[0].Text != "101 more rules without code aren't listed here" {
		t.Fatalf("%d findings, notes %+v", len(run.Findings), run.Notes)
	}
}

func TestCICouldntCheckIsSent(t *testing.T) {
	s := setupCI(t, walletCode)
	s.repo.Git("remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	_, err := s.ci()
	if exitCode(err) != 4 || !strings.Contains(err.Error(), "Couldn't fetch main from origin.") {
		t.Fatalf("got %v", err)
	}
	if run := s.onlyRun(); run.Outcome != "couldnt_check" || run.Reason != err.Error() || len(run.Findings) != 0 || run.PRNumber != 14 {
		t.Fatalf("got %+v", run)
	}
}

// Nothing was checked, so it ends with 4 like every other check that couldn't
// be made. 1 would look like a fault of the job.
func TestCIServerUnreachable(t *testing.T) {
	s := setupCI(t, brokenRefund)
	away := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) } // a proxy without its server
	for name, prepare := range map[string]func(){
		"no answer at all": func() { t.Setenv("SPECPIN_SERVER", "http://127.0.0.1:1") },
		"a proxy answers": func() {
			p := httptest.NewServer(http.HandlerFunc(away))
			t.Cleanup(p.Close)
			t.Setenv("SPECPIN_SERVER", p.URL)
		},
		"only when the run is sent": func() {
			t.Setenv("SPECPIN_SERVER", s.srv.URL)
			s.run = func(wire.CheckRun) (int, any) { return 503, failed{"github_unavailable"} }
		},
	} {
		prepare()
		if _, err := s.ci(); exitCode(err) != 4 {
			t.Errorf("%s: exit %d, %v", name, exitCode(err), err)
		}
	}
	t.Setenv("SPECPIN_SERVER", "http://127.0.0.1:1")
	if _, err := s.ci(); err == nil || err.Error() != "Can't reach http://127.0.0.1:1, so nothing was checked. Run the job again." {
		t.Errorf("got %v", err)
	}
}

func TestCINeverPrintsTokens(t *testing.T) {
	s := setupCI(t, brokenRefund) // s.ci checks the output and the files of every run
	for status, code := range map[int]string{401: "not_signed_in", 403: "not_allowed_for_ci", 404: "repo_not_connected", 413: "too_many_findings", 500: "internal"} {
		s.run = func(wire.CheckRun) (int, any) { return status, failed{code} }
		if _, err := s.ci(); err == nil {
			t.Errorf("%d: no error", status)
		}
	}
}

func TestCINewTokenBeforeTheOldOneEnds(t *testing.T) {
	s := setupCI(t, brokenRefund)
	s.lasts = time.Minute
	if _, err := s.ci(); err != nil || s.trades < 3 {
		t.Fatalf("%v, %d trades", err, s.trades)
	}
}

func TestCIStaleHead(t *testing.T) {
	s := setupCI(t, brokenRefund)
	s.run = func(r wire.CheckRun) (int, any) { return 200, wire.CheckAnswer{Ignored: wire.IgnoredStaleHead} }
	if out, err := s.ci(); err != nil || !strings.HasSuffix(out, "This PR has a newer commit by now, so specpin uses that one's run instead.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestCIHidesApprovedFindings(t *testing.T) {
	s := setupCI(t, brokenRefund)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	d := s.runs[0].Findings[0]
	s.rules[0] = r("FR-1", 3, "A second person approves a refund, which can be 0.")
	s.approvals = []wire.Approval{{RuleKey: "FR-1", RuleVersion: 3, Symbol: d.Symbol, BodyHash: d.BodyHash}}
	asked := len(s.judged)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	if run := s.runs[1]; strings.Contains(kinds(run.Findings), "drift") || len(run.Notes) != 1 || len(s.judged) != asked {
		t.Fatalf("got %+v", run)
	}
}

// A function that an owner approved calls Limit. When Limit changes later, the
// judge says whether that touches the rule.
func TestCIApprovalAndCalledHelper(t *testing.T) {
	calls := strings.Replace(walletCode, "amount > 0", "amount >= Limit()", 1)
	limit := func(n string) string { return "package wallet\n\nfunc Limit() int { return " + n + " }\n" }
	s := setupCI(t, calls, "wallet/limit.go", limit("0"))
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	d := s.runs[0].Findings[0]
	s.rules[0] = r("FR-1", 3, "A second person approves a refund, which can be 0.")
	s.approvals = []wire.Approval{{RuleKey: "FR-1", RuleVersion: 3, Symbol: d.Symbol, BodyHash: d.BodyHash}}

	s.nextCommit("wallet/limit.go", limit("1 - 1"))
	s.judge = func(wire.JudgeRequest) (int, any) {
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictStillMatches, Why: "It is still 0."}
	}
	s.judged = nil
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	if len(s.judged) != 1 {
		t.Fatalf("%d questions", len(s.judged))
	}
	q := s.judged[0]
	if q.Symbol != "x/wallet.PayRefund" || !strings.Contains(q.OldCode, "return 0") || !strings.Contains(q.OldCode, "amount >= Limit()") || !strings.Contains(q.NewCode, "return 1 - 1") || !strings.Contains(q.How, "approved") {
		t.Errorf("the judge compares with what was approved: %+v", q)
	}
	run := s.runs[1]
	if k := kinds(run.Findings); strings.Contains(k, "FR-1 wallet.PayRefund") {
		t.Errorf("the approval stays, without a recheck: %s", k)
	}
	if len(run.Notes) != 1 || run.Notes[0].Text != "approved on the dashboard. wallet.PayRefund uses wallet.Limit, which changed since it was approved, and that doesn't touch the rule" {
		t.Errorf("got %+v", run.Notes)
	}

	s.nextCommit("wallet/limit.go", limit("-9"))
	s.judge = func(wire.JudgeRequest) (int, any) {
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictDrifted, Why: "It allows negative refunds."}
	}
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	if fs := s.runs[2].Findings; !strings.Contains(kinds(fs), "drift FR-1 wallet.PayRefund") || fs[0].Text != "It allows negative refunds." || fs[0].BodyHash == d.BodyHash {
		t.Errorf("got %+v", fs)
	}
}

// nextCommit pushes one more commit to the PR.
func (s *ciServer) nextCommit(file, code string) {
	s.t.Helper()
	old := s.repo.Git("rev-parse", "HEAD^2")
	s.repo.Git("checkout", "-q", "--detach", old)
	s.repo.Write(file, code)
	head := s.repo.Commit("another commit")
	s.repo.Git("checkout", "-q", "--detach", "origin/main")
	s.repo.Git("merge", "-q", "--no-ff", "-m", "Merge "+head+" into main", head)
	event := os.Getenv("GITHUB_EVENT_PATH")
	b, _ := os.ReadFile(event)
	if err := os.WriteFile(event, bytes.Replace(b, []byte(old), []byte(head), 1), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// ---- the judge ----

func TestLaptopJudgeUsesAgentUnchanged(t *testing.T) {
	_, repo := setupRelease(t)
	mustRun(t, "init")
	repo.Write("wallet/wallet.go", brokenRefund)
	repo.Commit("break it")
	setAgentReply(t, repo, `{"verdict":"drifted","agreed":"A second person approves.","built":"A refund of 0.","why":"It allows 0."}`)
	t.Setenv("SPECPIN_SERVER", "http://127.0.0.1:1") // nothing goes to specpin
	out, _, _ := releaseCheck("y\n", "--target", "main")
	if !strings.Contains(out, "FR-1   drift: It allows 0.") || !strings.Contains(agenttest.Prompts(t), "amount >= 0") {
		t.Fatalf("got\n%s", out)
	}
}

func TestCIJudgeCallsSpecpin(t *testing.T) {
	s := setupCI(t, brokenRefund)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	if len(s.judged) != 1 {
		t.Fatalf("%d calls", len(s.judged))
	}
	q := s.judged[0]
	if q.RuleKey != "FR-1" || q.RuleText != "A second person approves a refund." || q.Symbol != "x/wallet.PayRefund" || !strings.Contains(q.OldCode, "amount > 0") || !strings.Contains(q.NewCode, "amount >= 0") ||
		strings.Contains(q.NewCode, "Notify") || q.Round != 1 || q.PromptVersion != wire.ExplainPromptVersion || q.Asked != nil || q.How == "" || len(q.Commits) != 1 || q.Commits[0] != "the PR" {
		t.Fatalf("got %+v", q)
	}
}

func TestCIReadsNoModelKey(t *testing.T) {
	s := setupCI(t, brokenRefund)
	for _, k := range []string{"GEMINI_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(k, "model-SECRET")
	}
	s.repo.Write(".specpin/config.json", `{"version":1,"agent":{"name":"claude","command":["no-such-agent"]}}`)
	if out, err := s.ci(); err != nil || strings.Contains(out, "agent") || len(s.judged) != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestJudgeDraftOnlyInCI(t *testing.T) {
	s := setupCI(t, brokenRefund)
	if _, err := s.ci(); err != nil || !s.judged[0].WantDraft || s.onlyRun().Findings[0].ProposedRule != "A second person approves a refund, which can be 0." {
		t.Fatalf("%v %+v", err, s.runs)
	}
	s.judge = func(wire.JudgeRequest) (int, any) {
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictUnsure, Why: "It isn't clear.", ProposedRule: "Not wanted."}
	}
	_ = os.RemoveAll(filepath.Join(s.repo.Dir, ".specpin", "cache"))
	if _, err := s.ci(); err != nil || s.runs[1].Findings[0].ProposedRule != "" || s.runs[1].Findings[0].Text != "It isn't clear." {
		t.Fatalf("a draft is for drift only: %v %+v", err, s.runs[1])
	}
}

func TestJudgeCacheAvoidsSecondCall(t *testing.T) {
	s := setupCI(t, brokenRefund)
	for i := 0; i < 2; i++ {
		if _, err := s.ci(); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.judged) != 1 || s.runs[1].Findings[0].ProposedRule == "" {
		t.Fatalf("%d calls, %+v", len(s.judged), s.runs[1])
	}
}

func TestNoModelKeyReportsAll(t *testing.T) {
	s := setupCI(t, strings.NewReplacer("amount > 0", "amount >= 0", "Hello ", "Hi ", "1000", "2000").Replace(walletCode), "wallet/hold.go", "package wallet\n\nfunc Hold() int { return 1 }\n")
	s.judge = func(wire.JudgeRequest) (int, any) { return 409, failed{wire.CodeModelNotConfigured} }
	out, err := s.ci()
	const line = "specpin couldn't judge these changes. A project owner can add the model key in Settings > Model on the dashboard."
	if err != nil || strings.Count(out, line) != 1 || strings.Contains(out, "couldn't suggest") {
		t.Fatalf("%v\n%s", err, out)
	}
	run := s.onlyRun()
	if kinds(run.Findings) != "drift FR-1 wallet.PayRefund, drift FR-2 wallet.Notify, drift FR-7 wallet.OldLimit, not_covered  wallet.Hold" || run.Findings[0].Text != "wallet.PayRefund changed since it was linked. specpin couldn't judge it" {
		t.Fatalf("got %+v", run.Findings)
	}
	if len(s.judged) > 4 || len(s.listed) != 0 { // those that were on their way when the first answer came
		t.Fatalf("%d and %d calls after the server said there is no key", len(s.judged), len(s.listed))
	}
}

func TestJudgeNeverLogsCode(t *testing.T) {
	s := setupCI(t, brokenRefund) // s.ci looks for code in the output of every run
	s.judge = func(q wire.JudgeRequest) (int, any) { return 502, failed{wire.CodeModelUnavailable} }
	out, err := s.ci()
	if err != nil || !strings.Contains(out, "specpin couldn't judge 1 change: the server answered 502.\n") || strings.Contains(out, "amount") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestJudgeTimeoutIsFinding(t *testing.T) {
	s := setupCI(t, strings.Replace(brokenRefund, "Hello ", "Hi ", 1))
	was := ci.JudgeTimeout
	ci.JudgeTimeout = 300 * time.Millisecond
	t.Cleanup(func() { ci.JudgeTimeout = was })
	late := make(chan struct{})
	s.judge = func(q wire.JudgeRequest) (int, any) {
		if q.RuleKey == "FR-1" {
			<-late
		}
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictStillMatches, Why: "Fine."}
	}
	out, err := s.ci()
	close(late)
	if err != nil || !strings.Contains(out, "specpin couldn't judge 1 change: no answer in time.\n") {
		t.Fatalf("the check goes on without: %v\n%s", err, out)
	}
	if run := s.onlyRun(); run.Outcome != "checked" || kinds(run.Findings) != "drift FR-1 wallet.PayRefund" || run.Findings[0].Text != "wallet.PayRefund changed since it was linked. specpin couldn't judge it" {
		t.Fatalf("got %+v", run)
	}
}

const helperCode = `package wallet

func Limit() int { return 50 }

func deeper() int { return Limit() }
`

func TestCISendsCalleeCode(t *testing.T) {
	s := setupCI(t, strings.Replace(walletCode, "amount > 0", "amount > Limit() && amount > deeper()", 1), "wallet/limit.go", helperCode)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	c := s.judged[0].Callees
	if len(c) != 2 || c[0].Symbol != "x/wallet.Limit" || c[0].File != "wallet/limit.go" || !strings.Contains(c[0].Code, "return 50") || c[1].Symbol != "x/wallet.deeper" {
		t.Fatalf("got %+v", c)
	}
}

func TestCalleeCap(t *testing.T) {
	var helpers, sum strings.Builder
	helpers.WriteString("package wallet\n")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&helpers, "\nfunc h%02d() int { return %d }\n", i, i)
		fmt.Fprintf(&sum, " + h%02d()", i)
	}
	fmt.Fprintf(&helpers, "\nfunc a() int { _ = `%s`; return 1 }\n", strings.Repeat("x", 41<<10))
	s := setupCI(t, strings.Replace(walletCode, "amount > 0", "amount > a()"+sum.String(), 1), "wallet/h.go", helpers.String())
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	full, size := 0, 0
	for _, c := range s.judged[0].Callees {
		if strings.Contains(c.Code, "return") {
			full++
		} else if !strings.HasPrefix(c.Code, "func ") {
			t.Errorf("past the cap the signature goes: %+v", c)
		}
		size += len(c.Code)
	}
	if n := len(s.judged[0].Callees); n != 13 || full != 10 || size > wire.MaxCode {
		t.Fatalf("%d callees, %d with code, %d bytes", n, full, size)
	}
}

func TestAskBackOneRound(t *testing.T) {
	s := setupCI(t, strings.Replace(walletCode, "amount > 0", "amount > Limit()", 1), "wallet/limit.go", helperCode)
	s.judge = func(q wire.JudgeRequest) (int, any) {
		if q.Round == 1 {
			return 200, wire.JudgeAnswer{Need: "deeper"}
		}
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictStillMatches, Why: "Fine."}
	}
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	if len(s.judged) != 2 {
		t.Fatalf("%d calls", len(s.judged))
	}
	one, two := s.judged[0], s.judged[1]
	if two.Round != 2 || two.Asked == nil || two.Asked.Symbol != "x/wallet.deeper" || !strings.Contains(two.Asked.Code, "return Limit()") {
		t.Fatalf("got %+v", two)
	}
	two.Round, two.Asked = 1, nil
	if !reflect.DeepEqual(one, two) {
		t.Fatalf("the second question has everything again:\n%+v\n%+v", one, two)
	}
	if strings.Contains(kinds(s.onlyRun().Findings), "drift") {
		t.Fatalf("got %+v", s.runs)
	}

	// It asks again: there is no third round.
	s.judge = func(q wire.JudgeRequest) (int, any) { return 200, wire.JudgeAnswer{Need: "more"} }
	_ = os.RemoveAll(filepath.Join(s.repo.Dir, ".specpin", "cache"))
	s.judged = nil
	if _, err := s.ci(); err != nil || len(s.judged) != 2 || !strings.Contains(kinds(s.runs[1].Findings), "drift FR-1") {
		t.Fatalf("%v, %d calls, %+v", err, len(s.judged), s.runs[1].Findings)
	}
}

func TestAskBackNotFound(t *testing.T) {
	s := setupCI(t, brokenRefund)
	s.judge = func(q wire.JudgeRequest) (int, any) {
		if q.Round == 1 {
			return 200, wire.JudgeAnswer{Need: "strings.TrimSpace"}
		}
		return 200, wire.JudgeAnswer{Verdict: wire.VerdictStillMatches}
	}
	if _, err := s.ci(); err != nil || len(s.judged) != 2 {
		t.Fatalf("%v, %d calls", err, len(s.judged))
	}
	if a := s.judged[1].Asked; a == nil || !a.NotFound || a.Symbol != "strings.TrimSpace" || a.Code != "" {
		t.Fatalf("got %+v", a)
	}
}

func TestCIKeepsSecretsHere(t *testing.T) {
	s := setupCI(t, strings.Replace(walletCode, "amount > 0", `amount > 0 && by("password: 'hunter2hunter2'")`, 1), "wallet/by.go", "package wallet\n\nfunc by(s string) bool { return s != \"\" }\n")
	out, err := s.ci()
	if err != nil || len(s.judged) != 0 || !strings.Contains(out, "looks like it has a secret in it, so it wasn't sent") {
		t.Fatalf("%v, %d calls\n%s", err, len(s.judged), out)
	}
}

// ---- links ----

const topUpFile = "package wallet\n\n// TopUp adds money to a wallet.\nfunc TopUp(amount int) bool { return amount <= 50000 }\n"

// setupSuggest is a PR with a new function for WAL-3, a rule nobody built yet.
func setupSuggest(t *testing.T) *ciServer {
	s := setupCI(t, walletCode, "wallet/topup.go", topUpFile, "wallet/other.go", "package wallet\n\nfunc Other() int { return 1 }\n")
	s.rules = append(s.rules, r("WAL-3", 2, "A top-up is at most 50,000."), r("WAL-9", 1, "Something else."))
	s.shortlist = func(wire.ShortlistRequest) (int, any) {
		return 200, wire.ShortlistAnswer{Pairs: []wire.Pair{{RuleKey: "WAL-3", Symbol: "x/wallet.TopUp", Why: "The name."}, {RuleKey: "WAL-9", Symbol: "x/wallet.MadeUp"}}}
	}
	s.confirm = func(wire.ConfirmRequest) (int, any) {
		return 200, wire.ConfirmAnswer{Links: []wire.SuggestedLink{{RuleKey: "WAL-3", RuleVersion: 1, Symbol: "x/wallet.TopUp", Why: "It refuses more than 50,000."}, {RuleKey: "FR-1", Symbol: "x/wallet.Other"}}}
	}
	return s
}

func TestCISuggestsLinksForUnlinkedChanges(t *testing.T) {
	s := setupSuggest(t)
	out, err := s.ci()
	if err != nil || !strings.Contains(out, "CI suggests 1 link: wallet.TopUp → WAL-3. See the specpin comment on this PR.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	want := []wire.SuggestedLink{{RuleKey: "WAL-3", RuleVersion: 2, Module: "Wallet", Symbol: "x/wallet.TopUp", File: "wallet/topup.go", Why: "It refuses more than 50,000."}}
	if got := s.onlyRun().SuggestedLinks; !reflect.DeepEqual(got, want) {
		t.Fatalf("only pairs that were asked about count: %+v", got)
	}
}

func TestShortlistSendsNoBodies(t *testing.T) {
	s := setupSuggest(t)
	if _, err := s.ci(); err != nil || len(s.listed) != 1 {
		t.Fatalf("%v, %d calls", err, len(s.listed))
	}
	b, _ := json.Marshal(s.listed[0])
	if strings.Contains(string(b), "return") || strings.Contains(string(b), "50000") {
		t.Fatalf("code went along: %s", b)
	}
	// The folder has links of both modules, so the new functions may belong to
	// either, and to the project-wide rules.
	var modules []string
	for _, m := range s.listed[0].Modules {
		modules = append(modules, m.Module)
		if len(m.Functions) != 2 {
			t.Errorf("%s: %+v", m.Module, m.Functions)
		}
	}
	if !reflect.DeepEqual(modules, []string{"Notifications", "Wallet", ""}) {
		t.Fatalf("got %q", modules)
	}
	if f := s.listed[0].Modules[0].Functions[1]; f != (wire.Function{Symbol: "x/wallet.TopUp", File: "wallet/topup.go", Signature: "func TopUp(amount int) bool", Doc: f.Doc}) || !strings.Contains(f.Doc, "adds money") {
		t.Fatalf("got %+v", f)
	}
}

func TestConfirmSendsOnlyShortlisted(t *testing.T) {
	s := setupSuggest(t)
	if _, err := s.ci(); err != nil || len(s.confirms) != 1 {
		t.Fatalf("%v, %d calls", err, len(s.confirms))
	}
	c := s.confirms[0]
	if len(c.Functions) != 1 || c.Functions[0].Symbol != "x/wallet.TopUp" || !strings.Contains(c.Functions[0].Code, "50000") || len(c.Pairs) != 1 {
		t.Fatalf("got %+v", c)
	}
}

func TestCIWritesNothingToRepo(t *testing.T) {
	s := setupSuggest(t) // s.ci compares git status before and after
	links, _ := linkfile.Load(s.repo.Dir)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	if now, _ := linkfile.Load(s.repo.Dir); !reflect.DeepEqual(now, links) {
		t.Fatal("CI changed the links")
	}
	if _, err := os.Stat(filepath.Join(s.repo.Dir, ".specpin", "remote")); err == nil {
		t.Fatal("the rules stay in memory")
	}
}

func TestSuggestedFindingsMarked(t *testing.T) {
	s := setupSuggest(t)
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range s.onlyRun().Findings {
		got[f.Kind+" "+f.RuleKey+f.Symbol] = f.Suggested
	}
	want := map[string]bool{"not_covered x/wallet.TopUp": true, "not_covered x/wallet.Other": false, "not_built WAL-3": true, "not_built WAL-9": false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// A suggestion is no link yet, so the rule still has no code.
func TestNotBuiltAfterCILinking(t *testing.T) {
	s := setupSuggest(t)
	out, err := s.ci()
	if err != nil || !strings.Contains(out, "2 rules have no code (warnings): WAL-3, WAL-9\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestNotBuiltNeverFails(t *testing.T) {
	s := setupSuggest(t)
	s.shortlist = func(wire.ShortlistRequest) (int, any) { return 200, wire.ShortlistAnswer{} }
	if _, err := s.ci(); err != nil {
		t.Fatal(err)
	}
	for _, f := range s.onlyRun().Findings {
		if f.Kind == wire.KindDrift || wire.Priority(f.Kind) == 1 {
			t.Fatalf("got %+v", f)
		}
	}
}

func TestCINeverLogsCode(t *testing.T) {
	s := setupSuggest(t)
	s.confirm = func(wire.ConfirmRequest) (int, any) { return 502, failed{wire.CodeModelUnavailable} }
	out, err := s.ci()
	if err != nil || !strings.Contains(out, "specpin couldn't suggest links: the server answered 502.\n") || strings.Contains(out, "50000") {
		t.Fatalf("%v\n%s", err, out)
	}
	if s.onlyRun().Outcome != "checked" {
		t.Fatal("the check goes on without suggestions")
	}
}

func TestLinkingSkippedWithoutModelKey(t *testing.T) {
	s := setupSuggest(t)
	s.shortlist = func(wire.ShortlistRequest) (int, any) { return 409, failed{wire.CodeModelNotConfigured} }
	out, err := s.ci()
	if err != nil || strings.Count(out, "add the model key in Settings > Model") != 1 || len(s.confirms) != 0 || len(s.onlyRun().SuggestedLinks) != 0 {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestFullScanSuggestsAllModules(t *testing.T) {
	s := setupSuggest(t)
	if err := cmdCI([]string{"--full-scan"}, &bytes.Buffer{}); exitCode(err) != 2 || !strings.Contains(err.Error(), "workflow_dispatch") {
		t.Fatalf("on a pull request: %v", err)
	}
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	out, err := s.ci("--full-scan")
	if err != nil || !strings.HasSuffix(out, "Sent to specpin: 1 suggested link. A developer adds them with specpin link --from-scan.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	run := s.onlyRun()
	if !run.FullScan || run.PRNumber != 0 || len(run.SuggestedLinks) != 1 || len(run.Findings) != 0 || run.HeadSHA != s.repo.Git("rev-parse", "HEAD") {
		t.Fatalf("got %+v", run)
	}
	sent := map[string]int{}
	for _, m := range s.listed[0].Modules {
		sent[m.Module] = len(m.Functions)
	}
	if !reflect.DeepEqual(sent, map[string]int{"Notifications": 2, "Wallet": 2, "": 2}) { // the linked ones aren't asked about
		t.Fatalf("got %v", sent)
	}
}

// ---- adding them on a laptop ----

func setupFromPR(t *testing.T) (*repoServer, *testrepo.Repo) {
	f, repo := setupRelease(t)
	f.version = 17
	f.rules = append(f.rules, r("WAL-3", 2, "A top-up is at most 50,000."))
	mustRun(t, "pull")
	repo.Write("wallet/topup.go", topUpFile)
	repo.Commit("top-up")
	f.suggested = []wire.SuggestedLink{
		{RuleKey: "WAL-3", RuleVersion: 2, Module: "Wallet", Symbol: "x/wallet.TopUp", File: "wallet/topup.go", Why: "It refuses more than 50,000."},
		{RuleKey: "FR-2", RuleVersion: 1, Symbol: "x/wallet.TopUp", File: "wallet/topup.go"},
		{RuleKey: "FR-2", RuleVersion: 1, Symbol: "x/wallet.Notify"}, // linked already
		{RuleKey: "WAL-77", Symbol: "x/wallet.TopUp"},
		{RuleKey: "WAL-3", Symbol: "x/wallet.Gone"},
	}
	return f, repo
}

func TestLinkFromPRWritesSuggestedLinks(t *testing.T) {
	f, repo := setupFromPR(t)
	f.hits = nil
	checkGolden(t, "link_from_pr", mustRun(t, "link", "--from-pr", "14", "--yes"))
	if got := strings.Join(f.hits, " "); got != "GET /api/v1/repos/"+repoID+"/prs/14/suggested-links" {
		t.Fatalf("got %s", got)
	}
	links, _ := linkfile.Load(repo.Dir)
	added := map[string]string{}
	for _, l := range links {
		if l.MadeBy != "" {
			added[l.RuleKey+" "+l.ID] = l.MadeBy
			if l.State != store.LinkCurrent || l.Fingerprint == "" || l.Commit != repo.Git("rev-parse", "HEAD") || (l.RuleKey == "WAL-3" && (l.How != "It refuses more than 50,000." || l.RuleVersion != 2)) {
				t.Errorf("got %+v", l)
			}
		}
	}
	if !reflect.DeepEqual(added, map[string]string{"WAL-3 x/wallet.TopUp": "ci", "FR-2 x/wallet.TopUp": "ci"}) {
		t.Fatalf("got %v", added)
	}
	if s := repo.Git("status", "--porcelain"); s != "M .specpin/links/notifications.yaml\n M .specpin/links/wallet.yaml" {
		t.Fatalf("nothing but the links changes:\n%s", s)
	}
	if rep, err := verifyReport(t); err != nil || rep.Summary.OK != 5 {
		t.Fatalf("%v %+v", err, rep.Summary)
	}
	repo.Commit("links")
	if out := mustRun(t, "link", "--from-pr", "14"); !strings.HasSuffix(out, "No links to add from PR #14.\n") {
		t.Fatalf("got\n%s", out)
	}
}

func TestLinkFromPRAsksFirst(t *testing.T) {
	_, repo := setupFromPR(t)
	st := store.At(repo.Dir)
	var out bytes.Buffer
	if err := linkSuggested(st, 14, false, strings.NewReader("n\n"), &out); err != nil || !strings.HasSuffix(out.String(), "Add 2 links from CI to .specpin/links? [y/N] Nothing was added.\n") || repo.Status() != "" {
		t.Fatalf("%v\n%s", err, out.String())
	}
	repo.Write("wallet/topup.go", topUpFile+"\n// more\n")
	if err := linkSuggested(st, 14, false, strings.NewReader("y\n"), &out); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("got %v", err)
	}
	repo.Git("checkout", "-q", ".")
	if err := linkSuggested(st, 14, false, strings.NewReader("y\n"), &out); err != nil || repo.Status() == "" {
		t.Fatalf("got %v", err)
	}
}

func TestLinkFromScan(t *testing.T) {
	f, repo := setupFromPR(t)
	f.hits = nil
	out := mustRun(t, "link", "--from-scan", "--yes")
	if !strings.Contains(out, "CI suggests, from the full scan:\n") || !strings.Contains(out, "Added 2 links.") || f.hits[0] != "GET /api/v1/repos/"+repoID+"/scan-suggestions" || repo.Status() == "" {
		t.Fatalf("%v\n%s", f.hits, out)
	}
	for _, args := range [][]string{{"link", "--from-scan", "--from-pr", "1"}, {"link", "--from-pr", "-1"}, {"link", "x", "--from-scan"}} {
		if err := run(args, &bytes.Buffer{}, &bytes.Buffer{}); exitCode(err) != 2 {
			t.Errorf("%v: %v", args, err)
		}
	}
	f.suggested = nil
	f.noRun = true
	if err := run([]string{"link", "--from-pr", "15"}, &bytes.Buffer{}, &bytes.Buffer{}); exitCode(err) != 4 || err.Error() != "specpin has no run of PR #15 yet." {
		t.Errorf("got %v", err)
	}
}
