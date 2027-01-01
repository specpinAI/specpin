package linkfile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

func mk(rule, symbol string, v int) Link {
	return Link{RuleKey: rule, Module: "Wallet", Status: store.Implemented, How: "It does.", SymbolRef: store.SymbolRef{
		ID: symbol, Role: store.Implements, File: "wallet/w.go", Lines: [2]int{3, 9}, Fingerprint: "f00d",
		RuleMark: store.RuleMark{RuleVersion: v, RuleTextHash: "sha256:41ab", State: store.LinkCurrent, Commit: "0123abc"},
	}}
}

func full() Link {
	l := mk("WAL-3", "x/wallet.ApproveRefund", 2)
	l.State, l.MadeBy = store.LinkNeedsRecheck, store.MadeByCI
	l.How = `Says "no" & stops: a, b} # not a comment` + "\nand goes on <here>"
	l.SubStmts, l.SubField, l.SubLines, l.SubFingerprint = &[2]int{1, 2}, "Limit", &[2]int{4, 5}, "beef"
	l.RefFingerprints = map[string]string{"x/wallet.max": "aa", "x/a.B": "bb"}
	l.RefFiles = map[string]string{"x/wallet.max": "wallet/max.go", "x/a.B": "a/b.go"}
	l.InitFingerprint, l.OutsideCallsFingerprint, l.AnchorStmtTotal, l.SiblingOverridesFingerprint = "1", "2", 7, "3"
	return l
}

func TestEncodeOneLinkPerLineSorted(t *testing.T) {
	none := Link{RuleKey: "WAL-4", Status: store.NotImplemented, How: "Nothing yet.", SymbolRef: store.SymbolRef{RuleMark: store.RuleMark{RuleVersion: 1, RuleTextHash: "sha256:9f2c"}}}
	got := string(Encode("Wallet", []Link{mk("WAL-20", "x/wallet.B", 1), none, mk("WAL-3", "x/wallet.Z", 2), mk("WAL-3", "x/wallet.A", 2)}))
	want := `# specpin links for Wallet. Written by specpin; commit this file.
# One link per line, so git can merge most changes on its own.
version: 1
module: "Wallet"
links:
  - {rule: "WAL-3", symbol: "x/wallet.A", rule_version: 2, rule_text_hash: "sha256:41ab", state: current, status: "implemented", how: "It does.", role: "implements", commit: "0123abc", file: "wallet/w.go", lines: [3,9], fingerprint: "f00d"}
  - {rule: "WAL-3", symbol: "x/wallet.Z", rule_version: 2, rule_text_hash: "sha256:41ab", state: current, status: "implemented", how: "It does.", role: "implements", commit: "0123abc", file: "wallet/w.go", lines: [3,9], fingerprint: "f00d"}
  - {rule: "WAL-4", symbol: "", rule_version: 1, rule_text_hash: "sha256:9f2c", state: current, status: "not_implemented", how: "Nothing yet."}
  - {rule: "WAL-20", symbol: "x/wallet.B", rule_version: 1, rule_text_hash: "sha256:41ab", state: current, status: "implemented", how: "It does.", role: "implements", commit: "0123abc", file: "wallet/w.go", lines: [3,9], fingerprint: "f00d"}
`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if n := strings.Count(string(Encode("a\nb", []Link{full()})), "\n"); n != 6 {
		t.Fatalf("a line break in a value must not make another line: %d lines", n)
	}
}

func TestRoundTrip(t *testing.T) {
	// A new field of a link that isn't in the file would be lost on the next
	// branch. full must therefore set every one.
	v := reflect.ValueOf(full())
	for _, f := range reflect.VisibleFields(v.Type()) {
		if v.FieldByIndex(f.Index).IsZero() {
			t.Fatalf("full doesn't set %s", f.Name)
		}
	}
	want := []Link{full(), mk("WAL-20", "x/wallet.B", 1)}
	got, err := Parse("w.yaml", Encode("Wallet", want))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v\ngot  %+v\nwant %+v", err, got, want)
	}
	if again, err := Parse("w.yaml", []byte(strings.ReplaceAll(string(Encode("Wallet", want)), "\n", "\r\n"))); err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("a Windows checkout: %v", err)
	}
	items := Items(got)
	if back := Flatten(items); len(items) != 2 || len(back) != 2 || back[0].Commit != "0123abc" || back[0].State != store.LinkNeedsRecheck {
		t.Fatalf("%+v", items)
	}
}

func TestParseRefusals(t *testing.T) {
	good := string(Encode("Wallet", []Link{mk("WAL-3", "x/wallet.A", 2), mk("WAL-4", "x/wallet.A", 2)}))
	conflict := strings.Replace(good, "  - {rule: \"WAL-4\"", "<<<<<<< HEAD\n=======\n  - {rule: \"WAL-4\"", 1)
	for name, c := range map[string]struct{ in, want string }{
		"conflict":      {conflict, "Dir/w.yaml can't be read (line 7). If a merge left a conflict in it, fix that, or check the file out again"},
		"newer":         {strings.Replace(good, "version: 1", "version: 2\nnew_thing: 5", 1), "written by a newer specpin"},
		"unknown":       {strings.Replace(good, "status:", "statu:", 1), "can't be read"},
		"no version":    {"links: []\n", "can't be read"},
		"empty":         {"", "can't be read"},
		"no rule":       {strings.Replace(good, `"WAL-3"`, `""`, 1), "can't be read"},
		"state":         {strings.Replace(good, "state: current", "state: fine", 1), "can't be read"},
		"git option":    {strings.Replace(good, "0123abc", "--output=x", 1), "can't be read"},
		"two documents": {good + "---\nversion: 1\n", "can't be read"},
	} {
		if _, err := Parse("Dir/w.yaml", []byte(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(Encode("Wallet", []Link{full()}))
	f.Add([]byte("version: 1\nlinks:\n  - {rule: &a [*a]}\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		links, err := Parse("f", data)
		if err != nil || len(links) == 0 {
			return
		}
		again, err := Parse("f", Encode(links[0].Module, links))
		if err != nil || len(again) != len(links) {
			t.Fatalf("%d links came back as %d: %v", len(links), len(again), err)
		}
	})
}

func TestKey(t *testing.T) {
	for in, want := range map[string]string{
		"": "project", "Wallet": "wallet", "Wallet API": "wallet-api", " Wallet -- (API) 2 ": "wallet-api-2",
		"Project": "module-project", " project! ": "module-project", "Projects": "projects",
	} {
		if got := Key(in); got != want {
			t.Errorf("Key(%q) = %q, want %q", in, got, want)
		}
	}
	a, b := Key("支付"), Key("退款")
	if a == b || a == "" || Key("Café") == Key("Caf") {
		t.Errorf("names that lose letters keep apart: %q %q", a, b)
	}
	if k := Key("Module Project"); k == "module-project" || !strings.HasPrefix(k, "module-project-") {
		t.Errorf("a module of that name has its own file: %q", k)
	}
	if k := Key("AUX"); k == "aux" || !strings.HasPrefix(k, "aux-") {
		t.Errorf("Windows can't have aux.yaml: %q", k)
	}
	if k := Key(strings.Repeat("long ", 60)); len(k) > 90 {
		t.Errorf("%d characters", len(k))
	}
}

func modulesOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func names(t *testing.T, root string) string {
	t.Helper()
	ns, err := onDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(strings.Join(ns, " "), Dir+"/", "")
}

func TestSaveOneFilePerModule(t *testing.T) {
	repo := testrepo.New(t)
	links := []Link{mk("WAL-3", "x.A", 1), mk("WAL-7", "x.B", 1), mk("N-1", "x.C", 1), mk("ALL-1", "x.D", 1)}
	mods := map[string]string{"WAL-3": "Wallet", "WAL-7": "Wallet", "N-1": "Notifications", "ALL-1": ""}
	res, err := Save(repo.Dir, links, modulesOf(mods))
	if err != nil || !res.Changed || len(res.Notes) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if got := names(t, repo.Dir); got != "notifications.yaml project.yaml wallet.yaml" {
		t.Fatalf("got %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(repo.Dir, ".gitattributes")); string(b) != ".specpin/links/** linguist-generated=true\n" {
		t.Fatalf("got %q", b)
	}
	if s := repo.Status(); !strings.Contains(s, ".specpin/") {
		t.Fatalf("git must see the links: %q", s)
	}

	// The same again touches nothing.
	links, err = Load(repo.Dir)
	if err != nil || len(links) != 4 {
		t.Fatalf("%v %+v", err, links)
	}
	if res, err = Save(repo.Dir, links, modulesOf(mods)); err != nil || res.Changed || len(res.Notes) != 0 {
		t.Fatalf("%v %+v", err, res)
	}

	// N-1 moves to Wallet. WAL-7 is retired and stays where it was. The line
	// in .gitattributes was taken out by someone.
	if err := os.Remove(filepath.Join(repo.Dir, ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	mods["N-1"] = "Wallet"
	delete(mods, "WAL-7")
	res, err = Save(repo.Dir, links, modulesOf(mods))
	if err != nil || !res.Changed || !strings.Contains(strings.Join(res.Notes, "\n"), ".gitattributes") {
		t.Fatalf("%v %+v", err, res)
	}
	if got := names(t, repo.Dir); got != "project.yaml wallet.yaml" {
		t.Fatalf("got %s", got)
	}
	links, _ = Load(repo.Dir)
	for _, l := range links {
		if (l.Module == "") != (l.RuleKey == "ALL-1") {
			t.Errorf("%s is in %q", l.RuleKey, l.Module)
		}
	}

	// No links left: no files, and nothing to say about .gitattributes.
	if res, err = Save(repo.Dir, nil, modulesOf(mods)); err != nil || !res.Changed || names(t, repo.Dir) != "" {
		t.Fatalf("%v %+v %s", err, res, names(t, repo.Dir))
	}
}

func TestSaveSaysWhenGitignoreHidesTheLinks(t *testing.T) {
	repo := testrepo.New(t)
	repo.Write(".gitignore", ".specpin\n")
	res, err := Save(repo.Dir, []Link{mk("WAL-3", "x.A", 1)}, modulesOf(nil))
	if err != nil || !strings.Contains(strings.Join(res.Notes, "\n"), "Your .gitignore hides .specpin/links") {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestLoadAtReadsTheCommitOnly(t *testing.T) {
	repo := testrepo.New(t)
	if _, err := Save(repo.Dir, []Link{mk("WAL-3", "x.A", 1)}, modulesOf(nil)); err != nil {
		t.Fatal(err)
	}
	first := repo.Commit("links")
	if _, err := Save(repo.Dir, []Link{mk("WAL-3", "x.A", 2), mk("WAL-4", "x.B", 1)}, modulesOf(nil)); err != nil {
		t.Fatal(err)
	}
	got, err := LoadAt(repo.Dir, first)
	if err != nil || len(got) != 1 || got[0].RuleVersion != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	if now, _ := Load(repo.Dir); len(now) != 2 {
		t.Fatalf("%+v", now)
	}
	repo.Write("a.txt", "a")
	if _, err := Save(repo.Dir, nil, modulesOf(nil)); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadAt(repo.Dir, repo.Commit("no links")); err != nil || len(got) != 0 {
		t.Fatalf("a commit without the folder: %v %+v", err, got)
	}
}

func TestLoadRefusesTwoLinesForOneLink(t *testing.T) {
	repo := testrepo.New(t)
	repo.Write(".specpin/links/a.yaml", string(Encode("A", []Link{mk("WAL-3", "x.A", 1)})))
	repo.Write(".specpin/links/b.yaml", string(Encode("B", []Link{mk("WAL-3", "x.A", 2)})))
	if _, err := Load(repo.Dir); err == nil || !strings.Contains(err.Error(), "two lines for WAL-3 and x.A") {
		t.Fatalf("got %v", err)
	}
}

func TestDiff(t *testing.T) {
	recheck, hash := mk("WAL-5", "x.E", 1), mk("WAL-6", "x.F", 1)
	recheck.State, hash.RuleTextHash = store.LinkNeedsRecheck, "sha256:other"
	ours := []Link{mk("WAL-20", "x.A", 1), mk("WAL-3", "x.B", 2), mk("WAL-4", "x.C", 1), recheck, hash}
	theirs := []Link{mk("WAL-3", "x.B", 1), mk("WAL-3", "x.Old", 1), mk("WAL-4", "x.C", 1), mk("WAL-5", "x.E", 1), mk("WAL-6", "x.F", 1)}
	theirs[2].Lines = [2]int{40, 50} // where the code is doesn't make a link differ
	var got []string
	for _, c := range Diff(ours, theirs) {
		got = append(got, c.Side+" "+c.Link.RuleKey+" "+c.Link.ID)
	}
	want := []string{"changed WAL-3 x.B", "only_on_target WAL-3 x.Old", "changed WAL-5 x.E", "changed WAL-6 x.F", "added WAL-20 x.A"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
}

func TestItemsTakesTheWorstStatus(t *testing.T) {
	a, b := mk("WAL-3", "x.A", 1), mk("WAL-3", "x.B", 1)
	b.Status, b.How = store.Partial, "Half of it."
	items := Items([]Link{b, a})
	if len(items) != 1 || items[0].Status != store.Partial || items[0].How != "Half of it." || len(items[0].Symbols) != 2 {
		t.Fatalf("%+v", items)
	}
}

// A module called Project once had its links in the file of the project-wide
// rules, under one name for both.
func TestSaveModuleCalledProject(t *testing.T) {
	repo := testrepo.New(t)
	mods := map[string]string{"P-1": "Project", "ALL-1": ""}
	if _, err := Save(repo.Dir, []Link{mk("P-1", "x.A", 1), mk("ALL-1", "x.B", 1)}, modulesOf(mods)); err != nil {
		t.Fatal(err)
	}
	if got := names(t, repo.Dir); got != "module-project.yaml project.yaml" {
		t.Fatalf("got %s", got)
	}
	links, err := Load(repo.Dir)
	if err != nil || len(links) != 2 || links[0].Module != "" || links[1].Module != "Project" {
		t.Fatalf("%v %+v", err, links)
	}
}
