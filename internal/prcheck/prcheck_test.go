package prcheck

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
	"specpin.dev/specpin/wire"
)

const wallet = `package wallet

const maxTopUp = 50

func TopUp(amount int) bool {
	ok := amount <= maxTopUp
	return ok
}

func Refund(amount int) bool {
	ok := amount > 0
	return ok
}
`

// fixture is a repo with the wallet package on main, linked and committed.
type fixture struct {
	t     *testing.T
	repo  *testrepo.Repo
	st    *store.Store
	rules *remote.Copy
	base  string // the commit to compare with
}

func rule(key string, version int, text string) wire.Rule {
	sum := sha256.Sum256([]byte(text))
	return wire.Rule{Key: key, Version: version, Kind: wire.KindFunctional, Text: text, Module: "Wallet", TextHash: "sha256:" + hex.EncodeToString(sum[:])}
}

func setup(t *testing.T) *fixture {
	t.Helper()
	repo := testrepo.New(t)
	f := &fixture{t: t, repo: repo, st: store.At(repo.Dir), rules: &remote.Copy{Rules: []wire.Rule{
		rule("WAL-3", 1, "A top-up is at most 50."), rule("WAL-20", 1, "A refund is more than 0."),
	}}}
	repo.GoModule("x")
	repo.Write("wallet/wallet.go", wallet)
	repo.Commit("code")
	f.link("WAL-3", "x/wallet.TopUp")
	f.link("WAL-20", "x/wallet.Refund")
	f.base = repo.Commit("links")
	return f
}

// link links a rule to symbols as they are now, the way `specpin link` does.
func (f *fixture) link(key string, symbols ...string) {
	f.t.Helper()
	ix, err := codeindex.Build(f.repo.Dir, codeindex.Options{})
	if err != nil {
		f.t.Fatal(err)
	}
	r, _ := f.rules.Rule(key)
	item := store.LinkItem{Req: key, Status: store.Implemented, How: "It does."}
	for _, s := range symbols {
		item.Symbols = append(item.Symbols, store.SymbolRef{ID: s, Role: store.Implements})
	}
	items, _ := link.Fill([]store.LinkItem{item}, []store.Requirement{{ID: key, Text: r.Text}}, ix)
	links := linkfile.Flatten(items)
	for i := range links {
		links[i].RuleMark = store.RuleMark{RuleVersion: r.Version, RuleTextHash: r.TextHash, State: store.LinkCurrent, Commit: gitx.Head(f.repo.Dir)}
	}
	have, err := linkfile.Load(f.repo.Dir)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, l := range have {
		if l.RuleKey != key {
			links = append(links, l)
		}
	}
	f.save(links)
}

func (f *fixture) save(links []linkfile.Link) {
	f.t.Helper()
	if _, err := linkfile.Save(f.repo.Dir, links, func(string) (string, bool) { return "Wallet", true }); err != nil {
		f.t.Fatal(err)
	}
}

// replace changes the wallet code and commits it.
func (f *fixture) replace(old, new string) {
	f.t.Helper()
	if !strings.Contains(wallet, old) {
		f.t.Fatalf("no %q in the code", old)
	}
	f.repo.Write("wallet/wallet.go", strings.ReplaceAll(wallet, old, new))
	f.repo.Commit("change")
}

func (f *fixture) check(judge drift.Judge) []wire.Finding {
	f.t.Helper()
	return f.run(judge).Findings
}

func (f *fixture) run(judge drift.Judge) *Result {
	f.t.Helper()
	c, err := Compare(f.st, gitx.Head(f.repo.Dir), f.base, "main")
	if err != nil {
		f.t.Fatal(err)
	}
	c.Watch(f.rules)
	res, err := c.Check(f.rules, judge, func(err error) { f.t.Errorf("the judge failed: %v", err) })
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func short(fs []wire.Finding) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, fmt.Sprint(f.Kind, " ", f.RuleKey, " ", Short(f.Symbol)))
	}
	return out
}

func want(t *testing.T, fs []wire.Finding, w ...string) {
	t.Helper()
	if got := short(fs); !reflect.DeepEqual(got, append([]string{}, w...)) {
		t.Fatalf("got  %q\nwant %q\n%+v", got, w, fs)
	}
}

func TestFindingCarriesBodyHash(t *testing.T) {
	f := setup(t)
	f.replace("amount > 0", "amount >= 0")
	fs := f.check(nil)
	want(t, fs, "drift WAL-20 wallet.Refund")
	if d := fs[0]; !strings.HasPrefix(d.BodyHash, "b1:") || d.File != "wallet/wallet.go" || d.Module != "Wallet" || d.RuleVersion != 1 || d.Side != "changed" {
		t.Fatalf("got %+v", d)
	}
	if again := f.check(nil); !reflect.DeepEqual(again, fs) {
		t.Fatal("two runs on the same commit differ")
	}

	// What the function uses changed, while the function didn't. Each value
	// has a hash of its own, or approving one would approve them all.
	f.replace("maxTopUp = 50", "maxTopUp = 60")
	sixty := f.check(nil)
	want(t, sixty, "drift WAL-3 wallet.TopUp")
	f.replace("maxTopUp = 50", "maxTopUp = 70")
	if seventy := f.check(nil); seventy[0].BodyHash == sixty[0].BodyHash {
		t.Fatal("another limit has the same hash")
	}

	f.replace("func Refund(amount int) bool {\n\tok := amount > 0\n\treturn ok\n}\n", "")
	if gone := f.check(nil); len(gone) != 1 || gone[0].BodyHash != "" {
		t.Fatalf("a function that is gone has no hash: %+v", gone)
	}
}

const renamed = `package wallet

const maxTopUp = 50

func %s(amount int) bool {
	ok := amount %s maxTopUp
	return ok
}

func Refund(amount int) bool {
	ok := amount > 0
	return ok
}
`

func (f *fixture) write(files map[string]string) {
	f.t.Helper()
	for name, src := range files {
		if src == "" {
			f.repo.Remove(name)
			continue
		}
		f.repo.Write(name, src)
	}
	f.repo.Commit("change")
}

func noJudge(t *testing.T) drift.Judge {
	return func(in drift.ExplainInput) (*drift.Explanation, error) {
		t.Errorf("the judge was asked about\n%s", in.NewCode)
		return &drift.Explanation{Verdict: drift.Drifted, Why: "?"}, nil
	}
}

func TestDeletedFunctionIsBrokenLink(t *testing.T) {
	f := setup(t)
	f.replace("func Refund(amount int) bool {\n\tok := amount > 0\n\treturn ok\n}\n", "")
	fs := f.check(noJudge(t))
	want(t, fs, "broken_link WAL-20 wallet.Refund")
	if fs[0].Text != "Refund isn't in the code any more (wallet/wallet.go)" || fs[0].MovedTo != "" {
		t.Fatalf("got %+v", fs[0])
	}
}

func TestDeletedFileIsBrokenLinkNotDrift(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{"wallet/wallet.go": "", "main.go": "package main\n"})
	want(t, f.check(noJudge(t)), "broken_link WAL-3 wallet.TopUp", "broken_link WAL-20 wallet.Refund")
}

func TestPlainRenameIsANote(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{"wallet/wallet.go": fmt.Sprintf(renamed, "TopUpWallet", "<=")})
	res := f.run(noJudge(t))
	want(t, res.Findings)
	n := res.Notes
	if len(n) != 1 || n[0].RuleKey != "WAL-3" || n[0].NewSymbol != "x/wallet.TopUpWallet" || n[0].NewFile != "wallet/wallet.go" ||
		n[0].Text != "renamed to TopUpWallet in wallet/wallet.go, same code. Update the link with specpin link" {
		t.Fatalf("got %+v", n)
	}

	// The name moved, and what it uses changed too: that must not hide.
	f.write(map[string]string{"wallet/wallet.go": strings.Replace(fmt.Sprintf(renamed, "TopUpWallet", "<="), "= 50", "= 5000", 1)})
	want(t, f.check(nil), "drift WAL-3 wallet.TopUp")
}

func TestWrapperRenameIsANote(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{"wallet/wallet.go": fmt.Sprintf(renamed, "TopUpWallet", "<=") + "\nfunc TopUp(amount int) bool { return TopUpWallet(amount) }\n"})
	res := f.run(noJudge(t))
	want(t, res.Findings)
	if len(res.Notes) != 1 || res.Notes[0].NewSymbol != "x/wallet.TopUpWallet" {
		t.Fatalf("got %+v", res.Notes)
	}
}

func TestRenameWithChangedCodeIsBrokenLink(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{"wallet/wallet.go": fmt.Sprintf(renamed, "TopUpWallet", "<")})
	want(t, f.check(noJudge(t)), "broken_link WAL-3 wallet.TopUp", "not_covered  wallet.TopUpWallet")
}

func TestMovedSameNameDifferentBody(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{
		"wallet/wallet.go": strings.Replace(wallet, wallet[strings.Index(wallet, "func TopUp"):strings.Index(wallet, "func Refund")], "", 1),
		"pay/pay.go":       "package pay\n\nfunc TopUp(amount int) bool { return amount < 9 }\n",
	})
	fs := f.check(noJudge(t))
	want(t, fs, "broken_link WAL-3 wallet.TopUp", "not_covered  pay.TopUp")
	if fs[0].MovedTo != "pay/pay.go" || fs[0].Text != "TopUp isn't in wallet/wallet.go any more. There is one in pay/pay.go, with other code" {
		t.Fatalf("got %+v", fs[0])
	}
}

func TestNotCoveredListsUnlinkedChangedFunctions(t *testing.T) {
	f := setup(t)
	f.repo.Write("wallet/more.go", "package wallet\n\nfunc Hold() int { return 1 }\n\nfunc Same() int { return 7 }\n\ntype T int\n\nconst C = 1\n")
	f.base = f.repo.Commit("two without a rule")
	f.replace("amount > 0", "amount > 1")
	f.write(map[string]string{"wallet/more.go": "package wallet\n\nfunc Hold() int { return 2 }\n\n// Same is the same.\nfunc Same() int { return 7 }\n\nfunc (T) New() int { return 3 }\n\ntype T string\n\nconst C = 2\n"})
	fs := f.check(func(drift.ExplainInput) (*drift.Explanation, error) {
		return &drift.Explanation{Verdict: drift.StillMatches}, nil
	})
	want(t, fs, "not_covered  wallet.Hold", "not_covered  wallet.T.New")
	if g := fs[0]; g.Text != "wallet.Hold changed and no rule is linked to it" || g.File != "wallet/more.go" || g.Module != "Wallet" || g.Side != "changed" || g.BodyHash == "" || fs[1].Side != "added" {
		t.Fatalf("got %+v", fs)
	}
	for _, g := range fs {
		if !Warning(g) {
			t.Errorf("a gap never fails a check: %+v", g)
		}
	}
}

// What the target got meanwhile isn't this branch's change.
func TestNotCoveredComparesWithTheMergeBase(t *testing.T) {
	f := setup(t)
	f.repo.Write("wallet/more.go", "package wallet\n\nfunc Hold() int { return 1 }\n")
	f.repo.Commit("a function")
	f.repo.Checkout("feature")
	f.repo.Checkout("main")
	f.repo.Write("wallet/more.go", "package wallet\n\nfunc Hold() int { return 2 }\n")
	f.base = f.repo.Commit("changed on main")
	f.repo.Checkout("feature")
	f.write(map[string]string{"wallet/mine.go": "package wallet\n\nfunc Mine() {}\n"})
	want(t, f.check(nil), "not_covered  wallet.Mine")
}

func TestNotCoveredSkipsTestsAndGenerated(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{
		"wallet/w_test.go":     "package wallet\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n\nfunc helper() {}\n",
		"wallet/gen.go":        "// Code generated by x. DO NOT EDIT.\n\npackage wallet\n\nfunc Gen() {}\n",
		"vendor/y/y.go":        "package y\n\nfunc Y() {}\n",
		"wallet/testdata/a.go": "package a\n\nfunc A() {}\n",
		"wallet/real.go":       "package wallet\n\nfunc Real() {}\n",
	})
	want(t, f.check(nil), "not_covered  wallet.Real")
}

func TestNotCoveredHonoursIgnoreList(t *testing.T) {
	f := setup(t)
	f.write(map[string]string{
		"internal/gen/a.go": "package gen\n\nfunc A() {}\n",
		"internal/b/b.go":   "package b\n\nfunc B() {}\n",
		"tools/c.go":        "package tools\n\nfunc C() {}\n",
	})
	f.rules.Ignore = []string{"internal/gen/", "# a comment", "", "tools/*.go", "!tools/keep.go"}
	want(t, f.check(nil), "not_covered  b.B")
	f.rules.Ignore = []string{"[z-a]"}
	c, err := Compare(f.st, gitx.Head(f.repo.Dir), f.base, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Check(f.rules, nil, nil); err == nil || !strings.Contains(err.Error(), "[z-a]") {
		t.Fatalf("got %v", err)
	}
}

// The same answers as git gives.
func TestIgnoreMatchesLikeGit(t *testing.T) {
	repo := testrepo.New(t)
	files := []string{"a.go", "gen/a.go", "x/gen/a.go", "x/gen/deep/a.go", "x/a.pb.go", "docs/a.go", "x/docs/a.go", "x/y/z.go", "x/z.go", "keep/a.go", "keep/b.go", "a+b.go", "q1.go", "q22.go"}
	for _, patterns := range [][]string{
		{"gen/"}, {"/gen/"}, {"gen"}, {"*.pb.go"}, {"x/**/z.go"}, {"x/**"}, {"**/docs"}, {"docs/a.go"}, {"keep/*", "!keep/b.go"}, {"keep/", "!keep/b.go"},
		{"q?.go"}, {"q[0-9].go"}, {"q[!0-9].go"}, {"a+b.go"}, {"x/*.go"}, {"/*.go"}, {`\#x`, `a\+b.go`}, {"*"}, {"x/gen/a.go/"},
	} {
		repo.Write(".git/info/exclude", strings.Join(patterns, "\n")+"\n")
		ig, err := newIgnore(patterns)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if got, git := ig.match(f), gitx.Ignored(repo.Dir, f); got != git {
				t.Errorf("%q on %s: %v, git says %v", patterns, f, got, git)
			}
		}
	}
}

func TestNotBuiltListsUnlinkedRules(t *testing.T) {
	f := setup(t)
	contract, nonGoal, nothing := rule("WAL-7", 1, "c"), rule("NG-1", 1, "n"), rule("WAL-8", 1, "z")
	contract.Contract, nonGoal.Kind = true, wire.KindNonGoal
	f.rules.Rules = append(f.rules.Rules, rule("WAL-14", 2, "Something new."), contract, nonGoal, nothing)
	links, _ := linkfile.Load(f.repo.Dir)
	f.save(append(links, linkfile.Link{RuleKey: "WAL-8", Status: store.NotApplicable, How: "Another team does it."},
		linkfile.Link{RuleKey: "WAL-14", Status: store.NotImplemented, How: "Not yet."}))
	f.base = f.repo.Commit("links")
	f.write(map[string]string{"README.md": "x"})
	fs := f.check(nil)
	want(t, fs, "not_built WAL-14 no code")
	if n := fs[0]; n.Text != "WAL-14 has no code linked to it" || n.RuleVersion != 2 || n.Module != "Wallet" || n.LostCode || !Warning(n) {
		t.Fatalf("got %+v", n)
	}
}

func TestNotBuiltLostCode(t *testing.T) {
	f := setup(t)
	f.repo.Checkout("behind")
	f.repo.Checkout("main")
	f.rules.Rules = append(f.rules.Rules, rule("WAL-30", 1, "Later."))
	f.link("WAL-30", "x/wallet.Refund")
	f.base = f.repo.Commit("a rule linked on main")
	f.repo.Checkout("behind")
	links, _ := linkfile.Load(f.repo.Dir)
	f.save(links[1:]) // without WAL-3
	f.repo.Commit("the link goes")
	fs := f.check(nil)
	want(t, fs, "only_on_target WAL-3 wallet.TopUp", "only_on_target WAL-30 wallet.Refund", "not_built WAL-3 no code")
	if !fs[2].LostCode || fs[2].Text != "WAL-3 has no code linked to it any more. On main it has" {
		t.Fatalf("got %+v", fs[2])
	}
}
