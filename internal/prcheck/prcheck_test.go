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
