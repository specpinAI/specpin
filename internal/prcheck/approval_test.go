package prcheck

import (
	"errors"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/wire"
)

// approve has an owner approve the one drift there is, with new wording for
// the rule.
func (f *fixture) approve(key, text string) {
	f.t.Helper()
	fs := f.check(nil)
	if len(fs) != 1 || fs[0].Kind != wire.KindDrift || fs[0].RuleKey != key {
		f.t.Fatalf("nothing to approve: %+v", fs)
	}
	for i, r := range f.rules.Rules {
		if r.Key == key {
			f.rules.Rules[i] = rule(key, r.Version+1, text)
			f.rules.Approvals = append(f.rules.Approvals, wire.Approval{RuleKey: key, RuleVersion: r.Version + 1, Symbol: fs[0].Symbol, BodyHash: fs[0].BodyHash})
		}
	}
}

// says is a judge with one answer, which keeps what it was asked.
func says(v drift.Verdict, asked *[]drift.ExplainInput) drift.Judge {
	return func(in drift.ExplainInput) (*drift.Explanation, error) {
		*asked = append(*asked, in)
		return &drift.Explanation{Verdict: v, Why: "Because."}, nil
	}
}

const withHelper = `package wallet

func TopUp(amount int) bool {
	ok := amount <= limit(1)
	return ok
}

func Refund(amount int) bool {
	ok := amount > 0
	return ok
}
`

// The function changed and was approved. It calls something that it didn't
// when it was linked, and that changes in the next pull request.
func TestApprovalCoversNewHelper(t *testing.T) {
	f := setup(t)
	f.rules.Ignore = []string{"wallet/limit.go"} // it has no rule of its own, which isn't the point here
	f.write(map[string]string{"wallet/wallet.go": withHelper, "wallet/limit.go": "package wallet\n\nfunc limit(n int) int { return 90 * n }\n"})
	f.approve("WAL-3", "A top-up is at most 90.")
	want(t, f.check(noJudge(t)))
	f.base = gitx.Head(f.repo.Dir) // merged

	f.write(map[string]string{"wallet/limit.go": "package wallet\n\nfunc limit(n int) int { return 9 * 10 * n }\n"})
	var asked []drift.ExplainInput
	res := f.run(says(drift.StillMatches, &asked))
	want(t, res.Findings)
	if len(asked) != 1 || asked[0].Symbol != "x/wallet.TopUp" || asked[0].ReqText != "A top-up is at most 90." || !strings.Contains(asked[0].OldCode, "return 90 * n") || !strings.Contains(asked[0].NewCode, "return 9 * 10 * n") || strings.Join(asked[0].CommitSubjects, "") != "change" {
		t.Fatalf("asked %+v", asked)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0].Text, "doesn't touch the rule") {
		t.Fatalf("notes %+v", res.Notes)
	}

	// The same question isn't asked twice, and another change is one more.
	f.run(says(drift.Drifted, &asked))
	if len(asked) != 1 {
		t.Fatalf("asked %d times", len(asked))
	}
	f.write(map[string]string{"wallet/limit.go": "package wallet\n\nfunc limit(n int) int { return 500 * n }\n"})
	fs := f.check(says(drift.Drifted, &asked))
	want(t, fs, "drift WAL-3 wallet.TopUp")
	if fs[0].Text != "Because." || len(asked) != 2 || !strings.Contains(asked[1].OldCode, "return 90 * n") {
		t.Fatalf("%+v, asked %+v", fs, asked)
	}

	// Without an answer it is for a person to look at.
	f.write(map[string]string{"wallet/limit.go": "package wallet\n\nfunc limit(n int) int { return 501 * n }\n"})
	fs = f.check(nil)
	want(t, fs, "drift WAL-3 wallet.TopUp")
	if fs[0].Text != "wallet.TopUp uses wallet.limit, which changed since it was approved" {
		t.Fatalf("got %q", fs[0].Text)
	}
	c, err := Compare(f.st, gitx.Head(f.repo.Dir), f.base, "main")
	if err != nil {
		t.Fatal(err)
	}
	c.Watch(f.rules)
	failed := 0
	res, err = c.Check(f.rules, func(drift.ExplainInput) (*drift.Explanation, error) { return nil, errors.New("away") }, func(error) { failed++ })
	if err != nil || failed != 1 || !strings.HasSuffix(res.Findings[0].Text, "specpin couldn't judge it") {
		t.Fatalf("%v, %d, %+v", err, failed, res)
	}
}

// Only what the function uses was approved. Going back to the code that was
// linked isn't what was approved either.
func TestApprovedValueChangesBack(t *testing.T) {
	f := setup(t)
	f.replace("maxTopUp = 50", "maxTopUp = 90")
	f.approve("WAL-3", "A top-up is at most 90.")
	f.base = gitx.Head(f.repo.Dir)
	f.replace("maxTopUp = 50", "maxTopUp = 50 ") // as it was linked
	f.repo.Write("wallet/wallet.go", wallet)
	f.repo.Commit("back to 50")
	var asked []drift.ExplainInput
	want(t, f.check(says(drift.Drifted, &asked)), "drift WAL-3 wallet.TopUp")
	if len(asked) != 1 || !strings.Contains(asked[0].OldCode, "maxTopUp = 90") || !strings.Contains(asked[0].NewCode, "maxTopUp = 50") {
		t.Fatalf("asked %+v", asked)
	}
	// Nor does a pull take it for approved.
	ix, err := codeindex.Build(f.repo.Dir, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	links, _ := linkfile.Load(f.repo.Dir)
	for _, l := range links {
		if l.RuleKey == "WAL-3" && (drift.KeepApproved(ix, f.rules, links)(l) || drift.Standings(ix, f.rules, links)(l) != drift.UsesChanged) {
			t.Error("a pull wouldn't ask for a recheck")
		}
	}
}

// When the function itself changes, the approval is over, as before.
func TestApprovalEndsWithTheFunction(t *testing.T) {
	f := setup(t)
	f.replace("amount > 0", "amount >= 0")
	f.approve("WAL-20", "A refund is 0 or more.")
	want(t, f.check(noJudge(t)))
	f.replace("amount > 0", "amount >= -1")
	var asked []drift.ExplainInput
	want(t, f.check(says(drift.Drifted, &asked)), "drift WAL-20 wallet.Refund")
	if len(asked) != 1 || !strings.Contains(asked[0].OldCode, "amount > 0") {
		t.Fatalf("asked %+v", asked)
	}
}

func TestApprovalHash(t *testing.T) {
	f := setup(t)
	hash := func(files map[string]string, symbol string) string {
		f.write(files)
		ix, err := codeindex.BuildAt(f.repo.Dir, gitx.Head(f.repo.Dir))
		if err != nil {
			t.Fatal(err)
		}
		return drift.ApprovalHash(ix, symbol)
	}
	limit := func(body string) map[string]string {
		return map[string]string{"wallet/wallet.go": withHelper, "wallet/limit.go": "package wallet\n\n// limit.\nfunc limit(n int) int { return " + body + " }\n"}
	}
	a, b := hash(limit("90 * n"), "x/wallet.TopUp"), hash(limit("91 * n"), "x/wallet.TopUp")
	ownA, usesA, _ := strings.Cut(a, "+")
	ownB, usesB, _ := strings.Cut(b, "+")
	if ownA != ownB || usesA == usesB || len(usesA) != 24 || !strings.HasPrefix(a, "b1:") || len(a) > 100 {
		t.Errorf("%s and %s", a, b)
	}
	moved := limit("90 * n")
	moved["wallet/other.go"] = strings.Replace(moved["wallet/limit.go"], "// limit.", "// Another comment.", 1)
	moved["wallet/limit.go"] = ""
	if c := hash(moved, "x/wallet.TopUp"); c != a {
		t.Errorf("a helper in another file, with another comment: %s, not %s", c, a)
	}
	delete(moved, "wallet/limit.go") // gone by now
	moved["wallet/wallet.go"] += "\n"
	if d := hash(moved, "x/wallet.Refund"); strings.Contains(d, "+") || d == "" {
		t.Errorf("a function that uses nothing: %s", d)
	}
	moved["wallet/wallet.go"] += "\nvar more int\n"
	if hash(moved, "x/wallet.Gone") != "" {
		t.Error("a function that is gone has a hash")
	}
}
