package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/testrepo"
)

// releaseCheck runs the command with a person who types answer, or, when
// answer is "", with nobody there.
func releaseCheck(answer string, args ...string) (out, errOut string, err error) {
	old := inTerminal
	inTerminal = func() bool { return answer != "" }
	defer func() { inTerminal = old }()
	var o, e bytes.Buffer
	err = cmdRelease(append([]string{"check"}, args...), strings.NewReader(answer), &o, &e)
	return o.String(), e.String(), err
}

// setupRelease is a connected repo whose origin is a real one, with main
// pushed there and feature/wallet checked out. On the feature branch FR-2 got
// a new link, main has a link the branch doesn't, and the code of FR-1 broke.
func setupRelease(t *testing.T) (*repoServer, *testrepo.Repo) {
	t.Helper()
	f, repo, _ := setupConnected(t)
	f.version = 16
	f.rules = append(f.rules, r("FR-20", 1, "A refund needs a reason."))
	mustRun(t, "pull")
	if err := os.Remove(filepath.Join(repo.Dir, ".specpin", "config.json")); err != nil {
		t.Fatal(err) // no agent, unless a test sets one
	}
	repo.Commit("links")
	origin := testrepo.New(t)
	origin.Git("config", "receive.denyCurrentBranch", "ignore")
	repo.Git("remote", "set-url", "origin", origin.Dir)
	repo.Git("push", "-q", "origin", "main")
	repo.Checkout("feature/wallet")

	// Someone links FR-20 on main meanwhile.
	repo.Git("checkout", "-q", "main")
	editLinks(t, repo, func(ls []linkfile.Link) []linkfile.Link {
		l := ls[0]
		l.RuleKey, l.RuleVersion, l.RuleTextHash = "FR-20", 1, r("FR-20", 1, "A refund needs a reason.").TextHash
		return append(ls, l)
	})
	repo.Commit("link FR-20")
	repo.Git("push", "-q", "origin", "main")
	repo.Git("reset", "-q", "--hard", "HEAD~1") // the local main is behind
	repo.Git("checkout", "-q", "feature/wallet")
	return f, repo
}

func editLinks(t *testing.T, repo *testrepo.Repo, edit func([]linkfile.Link) []linkfile.Link) {
	t.Helper()
	ls, err := linkfile.Load(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	mods := map[string]string{"FR-2": "Notifications", "NFR-1": ""}
	if _, err := linkfile.Save(repo.Dir, edit(ls), func(k string) (string, bool) {
		if m, ok := mods[k]; ok {
			return m, true
		}
		return "Wallet", true
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseCheckAgainstBranch(t *testing.T) {
	f, repo := setupRelease(t)
	// FR-7 is approved again with another wording, and pulled.
	f.version = 17
	f.rules[2] = r("FR-7", 2, "The old limit is 2,000.")
	mustRun(t, "pull")
	// NFR-1 gets a second link, and FR-1's code breaks without its link changing.
	editLinks(t, repo, func(ls []linkfile.Link) []linkfile.Link {
		l := ls[len(ls)-1]
		if l.RuleKey != "NFR-1" {
			t.Fatalf("got %+v", l)
		}
		l.ID, l.Fingerprint = "x/wallet.Notify", ls[2].Fingerprint
		return append(ls, l)
	})
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 0", 1))
	repo.Commit("feature")
	f.hits = nil

	out, _, err := releaseCheck("y\n", "--target", "main")
	if !errors.Is(err, errNeedsAttention) {
		t.Fatalf("problems exit 3: %v\n%s", err, out)
	}
	head, target := repo.Git("rev-parse", "HEAD"), repo.Git("rev-parse", "refs/remotes/origin/main")
	checkGolden(t, "release_check", strings.NewReplacer(shortSHA(head), "HEADSHA", shortSHA(target), "MAINSHA").Replace(out))
	if len(f.hits) != 0 {
		t.Fatalf("a release check asked the server: %v", f.hits)
	}
	if target == repo.Git("rev-parse", "main") {
		t.Fatal("the target is the remote's latest commit, not the local branch")
	}

	out, errOut, err := releaseCheck("", "--target", "main", "--yes", "--json")
	var res releaseResult
	if jerr := json.Unmarshal([]byte(out), &res); jerr != nil || !errors.Is(err, errNeedsAttention) {
		t.Fatalf("%v %v\n%s", jerr, err, out)
	}
	if res.Head != head || res.Target != target || res.TargetKind != "branch" || res.Added != 1 || res.Changed != 1 || res.OnlyOnTarget != 1 || res.CodeChanged != 1 || res.RulesChecked != 4 || len(res.Findings) != 3 {
		t.Fatalf("got %+v", res)
	}
	if !strings.Contains(errOut, "Fetching main ... done") {
		t.Fatalf("with --json the words go to stderr: %q", errOut)
	}
}

func TestReleaseCheckAgainstCommit(t *testing.T) {
	_, repo := setupRelease(t)
	first := repo.Git("rev-parse", "HEAD")
	repo.Write("wallet/wallet.go", strings.Replace(walletCode, "amount > 0", "amount >= 0", 1))
	repo.Commit("feature")
	repo.Git("remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone")) // a known commit needs no fetch
	out, _, err := releaseCheck("yes\n", "--target", first[:8])
	if !errors.Is(err, errNeedsAttention) || !strings.Contains(out, "against commit "+first[:7]+"? [y/N] ") || strings.Contains(out, "Fetching") || !strings.HasSuffix(out, "Checking 1 rule ...\n  FR-1  drift: wallet.PayRefund changed since it was linked\n1 rule has no code (warning): FR-20\n1 problem. Nothing was sent; your PR's check will report the same.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestReleaseCheckAnswerNoRunsNothing(t *testing.T) {
	setupRelease(t)
	for _, answer := range []string{"n\n", "\n", "maybe\n"} {
		out, _, err := releaseCheck(answer, "--target", "main")
		if err != nil || !strings.HasSuffix(out, "[y/N] Not run.\n") {
			t.Errorf("%q: %v\n%s", answer, err, out)
		}
	}
}

func TestReleaseCheckNeedsYesWithoutTerminal(t *testing.T) {
	setupRelease(t)
	_, _, err := releaseCheck("", "--target", "main")
	if exitCode(err) != 2 || err.Error() != "release check asks before it runs. Add --yes to run it without asking, for example in CI." {
		t.Fatalf("got %v", err)
	}
	// Something that looks like a terminal and has nobody behind it.
	inTerminal = func() bool { return true }
	defer func() { inTerminal = func() bool { return false } }()
	if err := cmdRelease([]string{"check", "--target", "main"}, strings.NewReader(""), io.Discard, io.Discard); exitCode(err) != 2 {
		t.Fatalf("got %v", err)
	}
	out, _, err := releaseCheck("", "--target", "main", "--yes", "--json")
	if !errors.Is(err, errNeedsAttention) || !strings.Contains(out, `"kind": "only_on_target"`) {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestReleaseCheckUnknownTarget(t *testing.T) {
	_, repo := setupRelease(t)
	for _, target := range []string{"nope", "-x", "a:refs/heads/main", "refs/*", "abcdef1"} {
		_, _, err := releaseCheck("y\n", "--target="+target)
		if exitCode(err) != 4 || err.Error() != "Couldn't find "+target+": it isn't a branch on origin or a commit git knows." {
			t.Errorf("%s: exit %d, %v", target, exitCode(err), err)
		}
	}
	if _, _, err := releaseCheck("y\n"); exitCode(err) != 2 {
		t.Errorf("no target: %v", err)
	}
	repo.Git("remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	if _, _, err := releaseCheck("y\n", "--target", "main"); exitCode(err) != 4 || err.Error() != "Couldn't fetch main from origin. Check your connection and access, then try again." {
		t.Errorf("no access: %v", err)
	}
}

func TestReleaseCheckSameCommit(t *testing.T) {
	_, repo := setupRelease(t)
	repo.Git("push", "-q", "origin", "feature/wallet:dev")
	if out, _, err := releaseCheck("", "--target", "dev"); err != nil || !strings.HasSuffix(out, "feature/wallet is at the same commit as dev. Nothing to check.\n") {
		t.Fatalf("no prompt and no --yes needed: %v\n%s", err, out)
	}
	repo.Write("README.md", "x")
	repo.Commit("only a readme")
	if out, _, err := releaseCheck("y\n", "--target", "dev"); err != nil || !strings.HasSuffix(out, "The links and the linked code are the same as on dev.\n1 rule has no code (warning): FR-20\nNo problems. Nothing was sent.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestReleaseCheckWarnsUncommitted(t *testing.T) {
	_, repo := setupRelease(t)
	const warning = "You have uncommitted changes. They aren't checked; commit them to include them.\n"
	repo.Write("untracked.txt", "x")
	if out, _, _ := releaseCheck("n\n", "--target", "main"); strings.Contains(out, warning) {
		t.Fatalf("an untracked file is no change:\n%s", out)
	}
	editLinks(t, repo, func(ls []linkfile.Link) []linkfile.Link { return ls[1:] })
	if out, _, _ := releaseCheck("n\n", "--target", "main"); !strings.HasPrefix(out, warning) {
		t.Fatalf("links count too:\n%s", out)
	}
}

// verify looks at the work tree. The release check looks at HEAD.
func TestReleaseCheckUsesVerifyAtHead(t *testing.T) {
	_, repo := setupRelease(t)
	broken := strings.Replace(walletCode, "amount > 0", "amount >= 0", 1)
	repo.Write("wallet/wallet.go", broken)
	repo.Commit("break it")
	repo.Write("wallet/wallet.go", walletCode) // the fix isn't committed
	if out, err := runVerify(t); err != nil {
		t.Fatalf("verify sees the fix: %v\n%s", err, out)
	}
	if out, _, err := releaseCheck("y\n", "--target", "main"); !errors.Is(err, errNeedsAttention) || !strings.Contains(out, "FR-1   drift: ") {
		t.Fatalf("an uncommitted fix must not hide drift: %v\n%s", err, out)
	}
	repo.Commit("fix it")
	repo.Write("wallet/wallet.go", broken)
	if out, _, _ := releaseCheck("y\n", "--target", "main"); strings.Contains(out, "drift") {
		t.Fatalf("and uncommitted drift isn't reported:\n%s", out)
	}
}

// The developer's own agent judges a change to linked code.
func TestReleaseCheckAsksTheAgent(t *testing.T) {
	_, repo := setupRelease(t)
	mustRun(t, "init")
	repo.Write("wallet/wallet.go", strings.NewReplacer("amount > 0", "amount >= 1", "Hello ", "Bye ").Replace(walletCode))
	repo.Commit("two changes")
	verdict := func(v, why string) string {
		return `{"verdict":"` + v + `","agreed":"What was agreed.","built":"What is built.","why":"` + why + `"}`
	}
	setAgentReply(t, repo, verdict("still_matches", "The same for whole numbers."), verdict("drifted", "The user is sent away, not told about the refund."))
	out, _, err := releaseCheck("y\n", "--target", "main")
	if !errors.Is(err, errNeedsAttention) || !strings.Contains(out, "\n  FR-2   drift: The user is sent away, not told about the refund.\n") || strings.Contains(out, "FR-1 ") {
		t.Fatalf("%v\n%s", err, out)
	}
	// The verdicts are kept: the fake agent has no more replies.
	if again, _, _ := releaseCheck("y\n", "--target", "main"); again != out {
		t.Fatalf("got\n%s\nwant\n%s", again, out)
	}
	repo.Write("wallet/wallet.go", strings.NewReplacer("amount > 0", "amount >= 2").Replace(walletCode))
	repo.Commit("another")
	out, errOut, err := releaseCheck("y\n", "--target", "main")
	if !errors.Is(err, errNeedsAttention) || !strings.Contains(out, "FR-1   drift: wallet.PayRefund changed since it was linked") || strings.Count(errOut, "Your agent couldn't judge a change") != 1 {
		t.Fatalf("an agent that fails hides nothing: %v\n%s\n%s", err, out, errOut)
	}
}

func TestReleaseCheckRefusals(t *testing.T) {
	if err := cmdRelease(nil, nil, io.Discard, io.Discard); exitCode(err) != 2 {
		t.Errorf("no subcommand: %v", err)
	}
	newRepoServer(t)
	repo := connected(t)
	if _, _, err := releaseCheck("y\n", "--target", "main"); exitCode(err) != 1 || !strings.Contains(err.Error(), "Run specpin pull") {
		t.Errorf("not pulled: %v", err)
	}
	repo.Commit("x")
	repo.Remove(projectfile.Name)
	if _, _, err := releaseCheck("y\n", "--target", "main"); exitCode(err) != 1 || !strings.Contains(err.Error(), "Run specpin connect") {
		t.Errorf("not connected: %v", err)
	}
}

func TestReleaseCheckBrokenLinksFile(t *testing.T) {
	_, repo := setupRelease(t)
	repo.Write(".specpin/links/wallet.yaml", "<<<<<<< HEAD\n")
	repo.Commit("a conflict")
	if _, _, err := releaseCheck("y\n", "--target", "main"); exitCode(err) != 4 || !strings.Contains(err.Error(), ".specpin/links/wallet.yaml can't be read") {
		t.Fatalf("got %v", err)
	}
	repo.Git("push", "-q", "origin", "feature/wallet:dev")
	repo.Git("reset", "-q", "--hard", "HEAD~1")
	if _, _, err := releaseCheck("y\n", "--target", "dev"); exitCode(err) != 4 || !strings.HasPrefix(err.Error(), "on dev, .specpin/links/wallet.yaml") {
		t.Fatalf("got %v", err)
	}
}

func TestGapsDontChangeExitCode(t *testing.T) {
	_, repo := setupRelease(t)
	repo.Git("merge", "-q", "origin/main")
	repo.Write("wallet/more.go", "package wallet\n\nfunc Hold() int { return 1 }\n\nfunc Free() int { return 2 }\n")
	repo.Commit("two functions without a rule")
	out, _, err := releaseCheck("y\n", "--target", "main")
	if err != nil || !strings.HasSuffix(out, "\n2 functions changed with no rule linked (warnings): wallet.Free, wallet.Hold\nNo problems. Nothing was sent.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	out, _, err = releaseCheck("", "--target", "main", "--yes", "--json")
	if err != nil || strings.Count(out, `"kind": "not_covered"`) != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
}
