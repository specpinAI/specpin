package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
	"specpin.dev/specpin/wire"
)

const refundOfZero = "amount >= 0"

// setupApproved: PayRefund drifted from FR-1 on a feature branch, and an owner
// approved it on the dashboard. That made version 3 of the rule. It returns
// the approval; nothing is pulled yet.
func setupApproved(t *testing.T) (*repoServer, *testrepo.Repo, wire.Approval) {
	t.Helper()
	f, repo := setupRelease(t)
	repo.Git("merge", "-q", "origin/main") // so only the change below differs
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", refundOfZero, 1))
	repo.Commit("allow a refund of 0")
	out, _, err := releaseCheck("", "--target", "main", "--yes", "--json")
	var res releaseResult
	if jerr := json.Unmarshal([]byte(out), &res); jerr != nil || !errors.Is(err, errNeedsAttention) || len(res.Findings) != 1 || res.Findings[0].Kind != wire.KindDrift {
		t.Fatalf("%v %v\n%s", jerr, err, out)
	}
	d := res.Findings[0]
	f.version, f.rules[0] = 17, r("FR-1", 3, "A second person approves a refund, which can be 0.")
	return f, repo, wire.Approval{RuleKey: "FR-1", RuleVersion: 3, Symbol: d.Symbol, BodyHash: d.BodyHash}
}

func TestPullStoresApprovals(t *testing.T) {
	f, repo, a := setupApproved(t)
	f.approvals, f.ignore = []wire.Approval{a}, []string{"internal/gen/"}
	out := mustRun(t, "pull")
	if !strings.Contains(out, "\n1 approval from the dashboard.\n") {
		t.Fatalf("got\n%s", out)
	}
	c, err := remote.Load(repo.Dir)
	if err != nil || !reflect.DeepEqual(c.Approvals, f.approvals) || !reflect.DeepEqual(c.Ignore, f.ignore) {
		t.Fatalf("%v %+v", err, c)
	}
	b, _ := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "remote", "approvals.json"))
	if !strings.Contains(string(b), a.BodyHash) {
		t.Fatalf("got %s", b)
	}
	f.version, f.approvals = 18, nil
	if out := mustRun(t, "pull"); strings.Contains(out, "approval") {
		t.Fatalf("got\n%s", out)
	}
	if c, _ = remote.Load(repo.Dir); len(c.Approvals) != 0 {
		t.Fatalf("approvals of older versions stay behind: %+v", c.Approvals)
	}
	// A copy from before there were approvals.
	if err := os.Remove(filepath.Join(repo.Dir, ".specpin", "remote", "approvals.json")); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "docs")
}

func TestApprovedDriftIsNotAProblem(t *testing.T) {
	f, _, a := setupApproved(t)
	f.approvals = []wire.Approval{a}
	mustRun(t, "pull")
	out, _, err := releaseCheck("y\n", "--target", "main")
	if err != nil || !strings.HasSuffix(out, "Checking 1 rule ...\n  FR-1  approved on the dashboard\nNo problems. Nothing was sent.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = runVerify(t)
	if err != nil || !strings.Contains(out, "Wallet\n  FR-1 approved on the dashboard: A second person approves a refund, which can be 0.\n") || !strings.Contains(out, "1 approved") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestApprovedLinkSkipsRecheck(t *testing.T) {
	f, repo, a := setupApproved(t)
	f.approvals = []wire.Approval{a}
	out := mustRun(t, "pull")
	if !strings.Contains(out, "1 of your links points at changed or retired rules.") {
		t.Fatalf("FR-1's other link needs a recheck, the approved one doesn't:\n%s", out)
	}
	links, _ := linkfile.Load(repo.Dir)
	for _, l := range links {
		want := store.LinkCurrent
		if l.ID == "x/wallet.ApproveRefund" && l.RuleKey == "FR-1" {
			want = store.LinkNeedsRecheck
		}
		if l.State != want {
			t.Errorf("%s %s is %s", l.RuleKey, l.ID, l.State)
		}
	}
	rep, err := verifyReport(t)
	if n := len(rep.Docs[0].LinksToCheck); err != nil || n != 1 || rep.Docs[0].LinksToCheck[0].Symbol != "x/wallet.ApproveRefund" {
		t.Fatalf("%v %+v", err, rep.Docs[0].LinksToCheck)
	}
}

func TestApprovalIgnoredWhenBodyChanged(t *testing.T) {
	f, repo, a := setupApproved(t)
	f.approvals = []wire.Approval{a}
	mustRun(t, "pull")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= -1", 1))
	repo.Commit("and a negative one")
	if out, _, err := releaseCheck("y\n", "--target", "main"); !errors.Is(err, errNeedsAttention) || !strings.Contains(out, "FR-1  drift: wallet.PayRefund changed") {
		t.Fatalf("%v\n%s", err, out)
	}
	if rep, err := verifyReport(t); !errors.Is(err, errNeedsAttention) || stateOf(rep, "FR-1") != drift.ReqChanged {
		t.Fatalf("%v %+v", err, rep.Summary)
	}

	// Nor does an approval of another version of the rule.
	repo.Git("reset", "-q", "--hard", "HEAD~1")
	f.version, f.rules[0] = 18, r("FR-1", 4, "Two people approve a refund.")
	mustRun(t, "pull")
	if rep, err := verifyReport(t); !errors.Is(err, errNeedsAttention) || stateOf(rep, "FR-1") != drift.ReqChanged {
		t.Fatalf("%v %+v", err, rep.Summary)
	}
}

func TestPullNeverWritesLinks(t *testing.T) {
	f, repo, a := setupApproved(t)
	links, _ := linkfile.Load(repo.Dir)
	for i, l := range links {
		if l.RuleKey == "FR-1" && l.ID != a.Symbol { // the approved link is FR-1's only one
			links = append(links[:i], links[i+1:]...)
			break
		}
	}
	editLinks(t, repo, func([]linkfile.Link) []linkfile.Link { return links })
	repo.Commit("one link")
	f.approvals = []wire.Approval{a}
	if out := mustRun(t, "pull"); strings.Contains(out, "Links changed") {
		t.Fatalf("got\n%s", out)
	}
	if s := repo.Status(); s != "" {
		t.Fatalf("an approval must not change the repo:\n%s", s)
	}
}
