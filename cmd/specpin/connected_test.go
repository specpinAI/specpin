package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/agent/agenttest"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
	"specpin.dev/specpin/wire"
)

// Tests of the local commands in a connected repo, against the real verify
// and link code. The server only plays its part in pull.

const walletCode = `package wallet

func ApproveRefund(by, approver string) bool { return by != approver }

func PayRefund(amount int) bool { return amount > 0 }

func OldLimit() int { return 1000 }

func Notify(user string) string { return "Hello " + user }

func Log(s string) string { return "log: " + s }
`

var walletLinks = `{"items":[
	{"req":"FR-1","status":"implemented","how":"Compares the two people.","symbols":[{"id":"x/wallet.ApproveRefund","role":"implements"},{"id":"x/wallet.PayRefund","role":"implements"}]},
	{"req":"FR-2","status":"implemented","how":"Greets the user.","symbols":[{"id":"x/wallet.Notify","role":"implements"}]},
	{"req":"FR-7","status":"implemented","how":"Returns the limit.","symbols":[{"id":"x/wallet.OldLimit","role":"implements"}]},
	{"req":"NFR-1","status":"implemented","how":"Writes a line.","symbols":[{"id":"x/wallet.Log","role":"implements"}]}]}`

func walletRules() []wire.Rule {
	notify, wide := r("FR-2", 1, "A user is told about a refund."), r("NFR-1", 1, "Everything is logged.")
	notify.Module, wide.Module = "Notifications", ""
	wide.Kind = wire.KindNonFunctional
	return []wire.Rule{r("FR-1", 2, "A second person approves a refund."), notify, r("FR-7", 1, "The old limit is 1,000."), wide}
}

// setupConnected is a repo that is connected, pulled, linked and approved,
// with the clock on 30 December 2026.
func setupConnected(t *testing.T) (*repoServer, *testrepo.Repo, *store.Store) {
	t.Helper()
	f := newRepoServer(t)
	repo := inRepo(t, "origin", "https://github.com/specpinAI/SpecpinBackend")
	setNow(t, time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC))
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Write("wallet/wallet.go", walletCode)
	if err := projectfile.Write(repo.Dir, projectfile.File{Project: projID, ProjectName: "Wallet", Repo: repoID}); err != nil {
		t.Fatal(err)
	}
	repo.Commit("first")
	f.rules = walletRules()
	mustRun(t, "pull")
	mustRun(t, "init")
	linkAndApprove(t, walletLinks)
	return f, repo, store.At(repo.Dir)
}

func setNow(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func linkAndApprove(t *testing.T, reply string, args ...string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "links.json")
	if err := os.WriteFile(path, []byte(reply), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, append([]string{"link", "--from", path}, args...)...)
	mustRun(t, "approve", "--links")
}

func verifyReport(t *testing.T) (*drift.Report, error) {
	t.Helper()
	var out bytes.Buffer
	err := run([]string{"verify", "--json"}, &out, io.Discard)
	var rep drift.Report
	if jerr := json.Unmarshal(out.Bytes(), &rep); jerr != nil {
		t.Fatalf("%v (%v)\n%s", jerr, err, out.String())
	}
	return &rep, err
}

func stateOf(rep *drift.Report, id string) drift.ReqState {
	for _, d := range rep.Docs {
		for _, r := range d.Requirements {
			if r.ID == id {
				return r.State
			}
		}
	}
	return "absent"
}

func TestVerifyUsesPulledRules(t *testing.T) {
	_, repo, st := setupConnected(t)
	localLink(t, st, "old-doc", "FR-50", "Only in the local doc.", "x/wallet.Gone")

	rep, err := verifyReport(t)
	if err != nil {
		t.Fatalf("a clean report exits 0: %v", err)
	}
	if len(rep.Docs) != 1 || rep.Docs[0].Doc != store.PulledDoc || rep.Summary.OK != 4 || stateOf(rep, "FR-50") != "absent" {
		t.Fatalf("only the pulled rules count: %+v", rep.Summary)
	}
	if rep.Rules == nil || rep.Rules.Version != 15 || rep.Rules.Project != "Wallet" {
		t.Fatalf("the report says which rules it used: %+v", rep.Rules)
	}

	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 0", 1))
	repo.Commit("allow a refund of 0")
	if rep, err = verifyReport(t); !errors.Is(err, errNeedsAttention) || stateOf(rep, "FR-1") != drift.ReqChanged {
		t.Fatalf("drift is still drift: %v %+v", err, rep.Summary)
	}

	// Without specpin.yaml (an older branch, say) the local docs count again.
	repo.Remove(projectfile.Name)
	repo.Commit("disconnect")
	if rep, _ = verifyReport(t); rep.Rules != nil || stateOf(rep, "FR-50") != drift.ReqMissing || stateOf(rep, "FR-1") != "absent" {
		t.Fatalf("got %+v", rep)
	}
}

func TestVerifyConnectedNoCopy(t *testing.T) {
	newRepoServer(t)
	repo := connected(t)
	for _, args := range [][]string{{"verify"}, {"link"}, {"docs"}} {
		if err := run(args, io.Discard, io.Discard); exitCode(err) != 1 || !strings.Contains(err.Error(), "this repo is connected but has no rules yet. Run specpin pull") {
			t.Errorf("specpin %v: %v", args, err)
		}
	}
	mustRun(t, "init") // .specpin/ exists now, but still without rules
	if _, err := runVerify(t); exitCode(err) != 1 || !strings.Contains(err.Error(), "Run specpin pull") {
		t.Errorf("after init: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo.Dir, ".specpin", "docs", store.PulledDoc)); err == nil {
		t.Error("nothing was pulled, so there is no doc")
	}
}

func TestVerifyReportsRecheckSeparately(t *testing.T) {
	f, _, _ := setupConnected(t)
	f.version = 17
	f.rules = walletRules()
	f.rules[0] = r("FR-1", 3, "Two other people approve a refund.")
	f.rules = append(f.rules[:2], f.rules[3]) // FR-7 is retired
	mustRun(t, "pull")

	out, err := runVerify(t)
	if err != nil {
		t.Fatalf("links to recheck never change the exit code: %v", err)
	}
	checkGolden(t, "verify_connected_recheck", out)

	rep, _ := verifyReport(t)
	s := rep.Summary
	if s.OK != 2 || s.NeedsRecheck != 1 || s.Orphaned != 1 || s.Stale+s.Changed+s.Missing != 0 {
		t.Fatalf("neither drift nor passing: %+v", s)
	}
	if n := len(rep.Docs[0].LinksToCheck); n != 3 {
		t.Fatalf("two links to FR-1 and one to FR-7: %+v", rep.Docs[0].LinksToCheck)
	}
}

// Code that drifted is drift, whatever happened to the rule meanwhile.
func TestRecheckDoesNotHideDrift(t *testing.T) {
	f, repo, _ := setupConnected(t)
	f.version, f.rules[0] = 16, r("FR-1", 3, "Two other people approve a refund.")
	mustRun(t, "pull")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 0", 1))
	repo.Commit("allow a refund of 0")
	rep, err := verifyReport(t)
	if !errors.Is(err, errNeedsAttention) || stateOf(rep, "FR-1") != drift.ReqChanged || len(rep.Docs[0].LinksToCheck) != 2 {
		t.Fatalf("%v %+v", err, rep.Docs[0])
	}
}

// Its module was archived and came back. Nobody looked at the link meanwhile.
func TestRuleThatCameBackNeedsRecheck(t *testing.T) {
	f, _, _ := setupConnected(t)
	f.version, f.rules = 16, append(walletRules()[:2], walletRules()[3])
	mustRun(t, "pull")
	f.version, f.rules = 17, walletRules()
	mustRun(t, "pull")
	out, err := runVerify(t)
	if err != nil || !strings.Contains(out, "  FR-7  (it was retired for a while)  wallet.OldLimit\n        now: The old limit is 1,000.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	mustRun(t, "recheck", "FR-7", "--yes")
	if out, _ = runVerify(t); strings.Contains(out, "FR-7") {
		t.Fatalf("got\n%s", out)
	}
}

func TestVerifyStaleWarning(t *testing.T) {
	f, _, _ := setupConnected(t)
	setNow(t, time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)) // 6 days later
	if out, err := runVerify(t); err != nil || !strings.HasPrefix(out, "Rules v15, pulled 6 days ago.\n") || strings.Contains(out, "last checked") {
		t.Fatalf("%v\n%s", err, out)
	}
	setNow(t, time.Date(2027, 1, 8, 10, 0, 0, 0, time.UTC)) // 9 days later
	out, err := runVerify(t)
	if err != nil {
		t.Fatalf("old rules never block: %v", err)
	}
	if !strings.HasPrefix(out, "Rules v15, pulled 9 days ago.\nRules last checked 9 days ago. Run specpin pull.\n") {
		t.Fatalf("got\n%s", out)
	}
	if got := mustRun(t, "pull"); got != "Rules v15, already current.\n" {
		t.Fatalf("got %q", got)
	}
	if out, _ = runVerify(t); strings.Contains(out, "last checked") {
		t.Fatalf("pull asked just now, even with nothing new:\n%s", out)
	}
	_ = f
}

func TestVerifyGroupsByModule(t *testing.T) {
	_, repo, _ := setupConnected(t)
	repo.Write("wallet/wallet.go", strings.NewReplacer("Hello", "Hi", "log: ", "l: ", "amount > 0", "amount >= 0").Replace(walletCode))
	repo.Commit("change three things")
	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	checkGolden(t, "verify_connected_modules", out)
	order := []int{strings.Index(out, "\nNotifications\n"), strings.Index(out, "\nWallet\n"), strings.Index(out, "\nProject-wide\n")}
	if order[0] < 0 || order[1] < order[0] || order[2] < order[1] {
		t.Fatalf("modules by name, project-wide last: %v\n%s", order, out)
	}
}

func TestVerifyReleaseBranchAnswers(t *testing.T) {
	f, repo, _ := setupConnected(t)
	f.version = 16
	f.releases = []wire.ReleaseAnswers{{Release: "release/1.2", Answers: []wire.RuleDecision{
		{RuleKey: "FR-1", Decision: wire.DecisionSkip}, {RuleKey: "FR-2", Decision: wire.DecisionBackport}, {RuleKey: "NFR-1", Decision: wire.DecisionPending},
	}}}
	mustRun(t, "pull")
	repo.Commit("links")
	repo.Checkout("release/1.2")
	repo.Write("wallet/wallet.go", "package wallet\n\nfunc OldLimit() int { return 1000 }\n") // the rest isn't on this branch
	repo.Commit("the release without the newer code")

	out, err := runVerify(t)
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("a backported rule is required: %v", err)
	}
	checkGolden(t, "verify_connected_release", out)
	rep, _ := verifyReport(t)
	if stateOf(rep, "FR-1") != drift.ReqSkipped || stateOf(rep, "FR-2") != drift.ReqMissing || stateOf(rep, "NFR-1") != drift.ReqMissing || rep.Summary.Skipped != 1 {
		t.Fatalf("got %+v", rep.Summary)
	}

	repo.Checkout("main")
	rep, err = verifyReport(t)
	if err != nil || rep.Summary.OK != 4 || rep.Rules.Release != "" {
		t.Fatalf("on main every rule is required, and here: %v %+v", err, rep.Summary)
	}
	repo.Checkout("release/1.3")
	if rep, err = verifyReport(t); err != nil || rep.Summary.OK != 4 {
		t.Fatalf("answers count for one release only: %v %+v", err, rep.Summary)
	}
}

func TestLinkStampsVersion(t *testing.T) {
	f, _, st := setupConnected(t)
	for _, l := range pulledLinks(t, st) {
		want := map[string]int{"FR-1": 2, "FR-2": 1, "FR-7": 1, "NFR-1": 1}[l.RuleKey]
		if l.RuleVersion != want || l.RuleTextHash == "" || l.State != store.LinkCurrent {
			t.Errorf("%+v", l)
		}
	}

	// Linking again after a change asks about that rule only, takes its new
	// version, and keeps the orphaned link.
	f.version = 17
	f.rules = walletRules()
	f.rules[0] = r("FR-1", 3, "Two other people approve a refund.")
	f.rules = append(f.rules[:2], f.rules[3])
	mustRun(t, "pull")
	prompt := mustRun(t, "link", "--only", "changed", "--print-prompt")
	if !strings.Contains(prompt, "- FR-1 ") || strings.Contains(prompt, "- FR-2 (") {
		t.Fatalf("only FR-1 changed:\n%s", prompt)
	}
	linkAndApprove(t, `{"items":[{"req":"FR-1","status":"not_implemented","how":"Only one other person is asked for.","symbols":[]}]}`, "--only", "changed")
	states := map[string]store.RuleMark{}
	for _, l := range pulledLinks(t, st) {
		states[l.RuleKey] = l.RuleMark
	}
	if states["FR-1"].RuleVersion != 3 || states["FR-1"].State != store.LinkCurrent || states["FR-7"].State != store.LinkOrphaned || states["FR-2"].RuleVersion != 1 {
		t.Fatalf("got %+v", states)
	}
}

// A repo that isn't connected stores links exactly as before.
func TestLinkStampsNothingWhenNotConnected(t *testing.T) {
	repo := setupApprovedDocForLink(t)
	setAgentReply(t, repo, linkReplyGood)
	mustRun(t, "link", "doc")
	b, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "doc", "links", "l1.json"))
	if err != nil || strings.Contains(string(b), "rule_version") || strings.Contains(string(b), `"state"`) {
		t.Fatalf("%v\n%s", err, b)
	}
}

func TestLinkStoreKeepsOtherFields(t *testing.T) {
	_, _, st := setupConnected(t)
	read := func() []store.LinkItem {
		t.Helper()
		links, err := linkfile.Load(st.Root)
		if err != nil {
			t.Fatal(err)
		}
		return linkfile.Items(links)
	}
	before := read()
	mustRun(t, "recheck", "FR-7", "--unlink")
	after := read()
	want := []store.LinkItem{before[0], before[1], before[3]}
	if !reflect.DeepEqual(after, want) || after[0].Symbols[0].Fingerprint == "" || after[0].How == "" {
		t.Fatalf("only FR-7's link goes, the rest stays as it was:\n%+v\nwant\n%+v", after, want)
	}
}

func TestLocalApproveRefusedWhenConnected(t *testing.T) {
	_, repo, _ := setupConnected(t)
	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\nA rule.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"approve", "doc"}, {"approve"}, {"tag", "doc"}, {"tag", "doc", "--print-prompt"}, {"import", doc}} {
		err := run(args, io.Discard, io.Discard)
		if exitCode(err) != 2 || err.Error() != "Rules for this repo are approved on the dashboard." {
			t.Errorf("specpin %v: exit %d, %v", args, exitCode(err), err)
		}
	}
	repo.Remove(projectfile.Name)
	mustRun(t, "import", doc) // not connected: as before
}

func TestRecheckConfirmsLink(t *testing.T) {
	f, repo, st := setupConnected(t)
	f.version, f.rules[0] = 16, r("FR-1", 3, "Two other people approve a refund.")
	mustRun(t, "pull")

	var out bytes.Buffer
	if err := cmdRecheck([]string{"fr-1"}, strings.NewReader("y\nu\n"), &out); err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "recheck", out.String())
	var got []string
	for _, l := range pulledLinks(t, st) {
		if l.RuleKey == "FR-1" {
			got = append(got, l.ID)
			if l.State != store.LinkCurrent || l.RuleVersion != 3 {
				t.Errorf("confirming takes the new version: %+v", l)
			}
		}
	}
	if len(got) != 1 || got[0] != "x/wallet.ApproveRefund" {
		t.Fatalf("confirm one, unlink the other: %v", got)
	}
	if out, err := runVerify(t); err != nil || strings.Contains(out, "Needs recheck") {
		t.Fatalf("%v\n%s", err, out)
	}
	ds, _ := st.Decisions()
	if last := ds[len(ds)-1]; last.Kind != "recheck" || last.Req != "FR-1" || last.By != "Aashish" {
		t.Fatalf("got %+v", last)
	}

	// The wording it was made against goes with the next pull: no link needs it.
	f.version = 17
	mustRun(t, "pull")
	b, _ := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "remote", "rules.json"))
	if strings.Contains(string(b), `"previous"`) {
		t.Fatalf("old wording kept without a reason:\n%s", b)
	}
}

func TestRecheckOtherAnswers(t *testing.T) {
	f, _, st := setupConnected(t)
	f.version = 16
	f.rules[0] = r("FR-1", 3, "Two other people approve a refund.")
	f.rules = append(f.rules[:2], f.rules[3])
	mustRun(t, "pull")
	files := func() string {
		b, _ := os.ReadFile(filepath.Join(st.Root, ".specpin", "links", "wallet.yaml"))
		return string(b)
	}
	was := files()

	if err := cmdRecheck([]string{"FR-1"}, strings.NewReader("n\n"), io.Discard); err != nil || files() != was { // then EOF
		t.Fatalf("not now changes nothing: %v", err)
	}
	for args, want := range map[string]string{
		"FR-7":                "was retired",
		"FR-99":               "Nothing here is linked to FR-99",
		"FR-1 --yes --unlink": "not both",
		"":                    "takes one rule",
	} {
		if err := cmdRecheck(strings.Fields(args), strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("recheck %s: %v", args, err)
		}
	}
	if out := mustRun(t, "recheck", "FR-1", "--yes"); !strings.Contains(out, "FR-1: 2 links confirmed against v3.") {
		t.Errorf("got %s", out)
	}
	if out := mustRun(t, "recheck", "FR-7", "--unlink"); !strings.Contains(out, "FR-7: 1 link removed.") {
		t.Errorf("got %s", out)
	}
	if rep, err := verifyReport(t); err != nil || len(rep.Docs[0].LinksToCheck) != 0 {
		t.Errorf("%v %+v", err, rep.Docs[0].LinksToCheck)
	}
}

// ack writes the code side of a link anew. It must not lose the rule side.
func TestAckKeepsTheRuleMark(t *testing.T) {
	f, repo, st := setupConnected(t)
	f.version, f.rules[0] = 16, r("FR-1", 3, "Two other people approve a refund.")
	mustRun(t, "pull")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 0", 1))
	repo.Commit("allow a refund of 0")
	mustRun(t, "ack", "FR-1")
	for _, l := range pulledLinks(t, st) {
		if l.RuleKey == "FR-1" && (l.RuleVersion != 2 || l.State != store.LinkNeedsRecheck) {
			t.Errorf("got %+v", l)
		}
	}
	if rep, err := verifyReport(t); err != nil || stateOf(rep, "FR-1") != drift.ReqNeedsRecheck {
		t.Errorf("%v %+v", err, rep.Summary)
	}
}

func TestWhoamiShowsProject(t *testing.T) {
	f, repo, _ := setupConnected(t)
	if out := mustRun(t, "whoami"); !strings.Contains(out, "Project: Wallet - repo specpinAI/SpecpinBackend - you are owner - rules v15\n") {
		t.Fatalf("got\n%s", out)
	}
	for code, want := range map[string]string{
		"not_a_member":       "Project: Wallet - you're not a member\n",
		"repo_not_connected": "Project: Wallet - this repo was removed from it\n",
		"":                   "Project: Wallet - couldn't check it: ",
	} {
		f.status, f.code = 500, code
		if out := mustRun(t, "whoami"); !strings.Contains(out, want) {
			t.Errorf("%q: whoami itself still answers, got\n%s", code, out)
		}
	}
	repo.Remove(projectfile.Name)
	if out := mustRun(t, "whoami"); strings.Contains(out, "Project:") {
		t.Fatalf("outside a connected repo:\n%s", out)
	}
}

func TestInitMentionsConnect(t *testing.T) {
	const line = "To get your team's approved rules, run specpin connect.\n"
	setup(t)
	repo := testrepo.New(t)
	repo.Chdir(t)
	if out := mustRun(t, "init"); strings.Contains(out, "connect") {
		t.Errorf("without a remote there is nothing to connect:\n%s", out)
	}
	inRepo(t, "origin", "https://github.com/acme/x")
	if out := mustRun(t, "init"); !strings.HasSuffix(out, "Next: specpin import <file>\n"+line) {
		t.Errorf("got\n%s", out)
	}
	newRepoServer(t)
	connected(t)
	if out := mustRun(t, "init"); !strings.HasSuffix(out, "\nNext: specpin pull\n") {
		t.Errorf("already connected:\n%s", out)
	}
}

func TestLocalCommandsStayOffline(t *testing.T) {
	f, _, _ := setupConnected(t)
	f.version, f.rules[0] = 16, r("FR-1", 3, "Two other people approve a refund.")
	mustRun(t, "pull")
	f.hits = nil
	mustRun(t, "init")
	linkAndApprove(t, walletLinks)
	mustRun(t, "verify")
	mustRun(t, "recheck", "FR-1", "--yes")
	for _, args := range [][]string{{"docs"}, {"show"}, {"links"}, {"history"}, {"export"}} {
		mustRun(t, args...)
	}
	if len(f.hits) != 0 {
		t.Fatalf("local commands asked the server: %v", f.hits)
	}
}

// setupRelease is setupConnected with release/1.2 cut on 20 November 2026.
// Every rule is older than the cut except those the test says.
func setupRelease(t *testing.T, newer ...string) (*repoServer, *testrepo.Repo) {
	t.Helper()
	f, repo, _ := setupConnected(t)
	cut := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	repo.CommitAt("base", cut)
	repo.Checkout("release/1.2")
	repo.Checkout("main")
	repo.CommitAt("later", cut.Add(48*time.Hour))
	f.version = 16
	for i := range f.rules {
		f.rules[i].ApprovedAt = cut.Add(-time.Hour)
		for _, key := range newer {
			if f.rules[i].Key == key {
				f.rules[i].ApprovedAt = cut.Add(time.Duration(i+1) * time.Hour)
			}
		}
	}
	return f, repo
}

func TestReleaseCheck(t *testing.T) {
	f, repo := setupRelease(t, "FR-2")
	for _, key := range []string{"FR-9", "FR-20", "FR-21"} {
		nu := r(key, 1, map[string]string{"FR-9": "Login locks after 5 failed tries", "FR-20": "Refund needs a reason code", "FR-21": "Wallet top-up limit is 50,000"}[key])
		nu.ApprovedAt = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		f.rules = append(f.rules, nu)
	}
	f.releases = []wire.ReleaseAnswers{{Release: "release/1.2", Answers: []wire.RuleDecision{{RuleKey: "FR-21", Decision: wire.DecisionPending}}}}
	mustRun(t, "pull")

	if err := cmdRelease([]string{"check"}, io.Discard); exitCode(err) != 2 || err.Error() != "release check runs on a release branch (release/*). You're on main." {
		t.Fatalf("on main: %v", err)
	}
	repo.Checkout("release/1.2")
	f.hits = nil
	checkGolden(t, "release_check", mustRun(t, "release", "check"))
	if got := strings.Join(f.gotKeys, ","); got != "FR-9,FR-20,FR-21" {
		t.Fatalf("only newer rules that nothing is linked to are sent (FR-2 is linked, FR-1 is older): %s", got)
	}
	if got := strings.Join(f.hits, "\n"); got != "POST /api/v1/repos/"+repoID+"/releases/release%2F1.2/missing" {
		t.Fatalf("one call, and no code or file name in it: %s", got)
	}
	if !f.cutAt.Equal(time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("cut at %s", f.cutAt)
	}

	var res releaseResult
	if err := json.Unmarshal([]byte(mustRun(t, "release", "check", "--json")), &res); err != nil || len(res.Answers) != 3 || res.Newer != 4 || res.Release != "release/1.2" {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestReleaseCheckUsesVerify(t *testing.T) {
	f, repo := setupRelease(t, "FR-1", "FR-2")
	mustRun(t, "pull")
	repo.Checkout("release/1.2")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "func Notify(user string) string { return \"Hello \" + user }\n\n", "", 1))
	repo.Commit("the release never got Notify")
	mustRun(t, "release", "check")
	if got := strings.Join(f.gotKeys, ","); got != "FR-2" {
		t.Fatalf("FR-2 is linked, but its code isn't on this branch: %s", got)
	}
}

func TestReleaseCheckNothingMissing(t *testing.T) {
	f, repo := setupRelease(t, "FR-1", "FR-2")
	mustRun(t, "pull")
	repo.Checkout("release/1.2")
	f.hits = nil
	if out := mustRun(t, "release", "check"); !strings.HasSuffix(out, "Nothing to ask: this branch has every rule approved since then (2).\n") {
		t.Fatalf("got\n%s", out)
	}
	if out := mustRun(t, "release", "check", "--json"); !strings.Contains(out, `"answers": []`) {
		t.Fatalf("got\n%s", out)
	}
	if len(f.hits) != 0 {
		t.Fatalf("with nothing to ask, nobody is asked: %v", f.hits)
	}
}

func TestReleaseCheckRefusals(t *testing.T) {
	if err := cmdRelease(nil, io.Discard); exitCode(err) != 2 {
		t.Errorf("no subcommand: %v", err)
	}
	f, repo := setupRelease(t, "FR-1")
	mustRun(t, "pull")
	repo.Checkout("release/1.2")
	repo.Write("wallet/wallet.go", "package wallet\n")
	f.status, f.code = 403, "not_a_member"
	if err := cmdRelease([]string{"check"}, io.Discard); exitCode(err) != 4 || !strings.Contains(err.Error(), "no longer a member of Wallet") {
		t.Errorf("got %v", err)
	}
	repo.Remove(projectfile.Name)
	if err := cmdRelease([]string{"check"}, io.Discard); exitCode(err) != 1 || !strings.Contains(err.Error(), "Run specpin connect") {
		t.Errorf("not connected: %v", err)
	}
}

// A link approved here is in a file git sees, and nothing else of .specpin/ is.
func TestLinkCommandWritesCommittedFile(t *testing.T) {
	_, repo, st := setupConnected(t)
	status := repo.Git("status", "--porcelain", "-uall")
	want := []string{"?? .gitattributes", "?? .specpin/links/notifications.yaml", "?? .specpin/links/project.yaml", "?? .specpin/links/wallet.yaml"}
	if got := strings.Split(strings.TrimSpace(status), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("git status:\n%s", status)
	}
	b, _ := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "links", "wallet.yaml"))
	if n := strings.Count(string(b), "\n  - {rule: "); n != 3 || !strings.Contains(string(b), `{rule: "FR-1", symbol: "x/wallet.ApproveRefund", rule_version: 2, `) || !strings.Contains(string(b), `commit: "`+repo.Git("rev-parse", "HEAD")+`"`) {
		t.Fatalf("got\n%s", b)
	}
	if d, _ := st.Doc(store.PulledDoc); len(d.LinkSets) != 0 {
		t.Fatalf("the approved proposal is gone: %+v", d.LinkSets)
	}
	if out := mustRun(t, "links"); !strings.HasPrefix(out, "Wallet, approved links (.specpin/links):\n") {
		t.Fatalf("got\n%s", out)
	}

	// A teammate's fresh clone checks the same links after a pull.
	repo.Commit("links")
	clone := repo.Clone(t)
	clone.Chdir(t)
	for _, args := range [][]string{{"verify"}, {"link", "--print-prompt"}, {"links"}} {
		if err := run(args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "Run specpin pull") {
			t.Errorf("before the pull, specpin %v: %v", args, err)
		}
	}
	mustRun(t, "pull")
	if rep, err := verifyReport(t); err != nil || rep.Summary.OK != 4 {
		t.Fatalf("%v %+v", err, rep.Summary)
	}
	if s := clone.Status(); s != "" {
		t.Fatalf("a pull with nothing new leaves the clone clean:\n%s", s)
	}
}

// Links kept by an earlier version move into the files on the first command,
// with every field, and only then.
func TestOldLinksMovedOnce(t *testing.T) {
	_, repo, st := setupConnected(t)
	links, err := linkfile.Load(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	head := links[0].Commit
	old := linkfile.Items(links)
	for i := range old {
		for j := range old[i].Symbols {
			old[i].Symbols[j].Commit = "" // the link set had it
		}
	}
	// As the earlier version left it: link sets l1 and l2, and a proposal l3.
	if err := os.RemoveAll(filepath.Join(repo.Dir, ".specpin", "links")); err != nil {
		t.Fatal(err)
	}
	d, _ := st.Doc(store.PulledDoc)
	d.LinksMoved = false
	at := now()
	for k := 1; k <= 3; k++ {
		m := store.LinkSetMeta{K: k, DocVersion: 1, Status: store.LinkApproved, Commit: head, CreatedAt: at, ApprovedAt: &at}
		if k == 3 {
			m.Status, m.ApprovedAt = store.LinkProposed, nil
		}
		d.LinkSets = append(d.LinkSets, m)
		if err := st.SaveLinkItems(d.Slug, k, 1, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveDoc(d); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "docs") // any command
	moved, err := linkfile.Load(repo.Dir)
	if err != nil || !reflect.DeepEqual(moved, links) {
		t.Fatalf("%v\ngot  %+v\nwant %+v", err, moved, links)
	}
	d, _ = st.Doc(store.PulledDoc)
	left, _ := filepath.Glob(filepath.Join(repo.Dir, ".specpin", "docs", store.PulledDoc, "links", "*"))
	if !d.LinksMoved || len(d.LinkSets) != 1 || d.LinkSets[0].Status != store.LinkProposed || len(left) != 1 {
		t.Fatalf("only the proposal stays: %+v %v", d.LinkSets, left)
	}

	// On a branch without links they don't come back.
	if err := os.RemoveAll(filepath.Join(repo.Dir, ".specpin", "links")); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "pull")
	if again, _ := linkfile.Load(repo.Dir); len(again) != 0 {
		t.Fatalf("moved twice: %+v", again)
	}
}

// Two branches link different rules of one module, and git merges them.
func TestLinksMergeAcrossBranches(t *testing.T) {
	f, repo, _ := setupConnected(t)
	f.version = 16
	for _, k := range []string{"FR-3", "FR-20"} {
		f.rules = append(f.rules, r(k, 1, "Rule "+k+"."))
	}
	mustRun(t, "pull")
	repo.Commit("links")
	link := func(branch, rule, fn string) {
		t.Helper()
		repo.Checkout(branch)
		linkAndApprove(t, `{"items":[{"req":"`+rule+`","status":"implemented","how":"It does.","symbols":[{"id":"x/wallet.`+fn+`","role":"implements"}]}]}`, "--only", rule)
		repo.Commit(rule)
	}
	link("one", "FR-3", "Log")
	repo.Checkout("main")
	link("two", "FR-20", "Log")
	repo.Git("merge", "-q", "--no-edit", "one")
	rep, err := verifyReport(t)
	if err != nil || rep.Summary.OK != 6 {
		t.Fatalf("both links are here: %v %+v", err, rep.Summary)
	}

	// A proposal made before a merge only changes the rules it is about.
	path := filepath.Join(t.TempDir(), "links.json")
	if err := os.WriteFile(path, []byte(`{"items":[{"req":"FR-3","status":"implemented","how":"Better.","symbols":[{"id":"x/wallet.Notify","role":"implements"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.Checkout("three")
	mustRun(t, "link", "--from", path, "--only", "FR-3")
	repo.Checkout("one") // without two's link to FR-20
	mustRun(t, "approve", "--links")
	links, _ := linkfile.Load(repo.Dir)
	for _, l := range links {
		if l.RuleKey == "FR-20" || (l.RuleKey == "FR-3" && l.ID != "x/wallet.Notify") {
			t.Errorf("got %s %s", l.RuleKey, l.ID)
		}
	}
}

// A squash leaves the commit a link was approved at out of the history. The
// old code is then found by its fingerprint.
func TestExplainAfterASquash(t *testing.T) {
	_, repo, _ := setupConnected(t)
	repo.Checkout("feature")
	repo.Commit("links")
	repo.Git("checkout", "-q", "--orphan", "squashed")
	repo.Commit("everything in one commit")
	repo.Git("branch", "-D", "feature", "main")
	repo.Git("reflog", "expire", "--expire=now", "--all")
	repo.Git("gc", "-q", "--prune=now")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 0", 1))
	repo.Commit("allow a refund of 0")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 1", 1))
	repo.Commit("and take it back")

	setAgentReply(t, repo, `{"verdict":"drifted","agreed":"A second person approves a refund.","built":"A refund is paid.","why":"It differs."}`)
	var out bytes.Buffer
	if err := run([]string{"verify", "--explain"}, &out, io.Discard); !errors.Is(err, errNeedsAttention) {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if p := agenttest.Prompts(t); !strings.Contains(p, "amount > 0") || !strings.Contains(p, "amount >= 1") {
		t.Fatalf("the agent needs the approved code and the new:\n%s\n%s", p, out.String())
	}
	if s := out.String(); !strings.Contains(s, `"and take it back" (+1 earlier commit(s))`) {
		t.Fatalf("blame starts at the commit found:\n%s", s)
	}
}

// Links that came in with a merge can be newer than the rules pulled here.
func TestVerifyLinksAheadOfThePull(t *testing.T) {
	_, repo, _ := setupConnected(t)
	links, _ := linkfile.Load(repo.Dir)
	links[0].RuleVersion, links[0].RuleTextHash = 3, "sha256:newer"
	links = append(links, linkfile.Link{RuleKey: "FR-40", Module: "Wallet", Status: store.Implemented, SymbolRef: links[0].SymbolRef})
	if _, err := linkfile.Save(repo.Dir, links, func(string) (string, bool) { return "", false }); err != nil {
		t.Fatal(err)
	}
	out, err := runVerify(t)
	if err != nil || !strings.Contains(out, "Run specpin pull:\n  FR-1  wallet.ApproveRefund\n  FR-40  wallet.ApproveRefund\n") || strings.Contains(out, "Orphaned") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestVerifyWithAConflictInTheLinks(t *testing.T) {
	_, repo, _ := setupConnected(t)
	p := filepath.Join(".specpin", "links", "wallet.yaml")
	b, _ := os.ReadFile(p)
	repo.Write(p, "<<<<<<< HEAD\n"+string(b))
	if _, err := runVerify(t); exitCode(err) != 1 || !strings.Contains(err.Error(), ".specpin/links/wallet.yaml can't be read") || !strings.Contains(err.Error(), "merge") {
		t.Fatalf("got %v", err)
	}
}
