package remote

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/atomicfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

func rule(key string, v int, text string) wire.Rule {
	return wire.Rule{ID: key, Key: key, Version: v, Kind: wire.KindFunctional, Text: text, TextHash: "sha256:" + text, Module: "Wallet", Roles: []string{"backend"}}
}

func link(key, symbol string, m store.RuleMark) Link {
	return Link{RuleKey: key, SymbolRef: store.SymbolRef{ID: symbol, RuleMark: m}}
}

func cp(version int64, rules ...wire.Rule) *Copy {
	return &Copy{WireVersion: 1, Version: version, Rules: rules, CheckedAt: time.Now()}
}

func TestSaveLoadAndNoCopy(t *testing.T) {
	root := t.TempDir()
	if _, err := Load(root); !errors.Is(err, store.ErrNoRules) {
		t.Fatalf("want store.ErrNoRules, got %v", err)
	}
	c := cp(15, rule("FR-3", 1, "locks after 10"))
	if err := Save(root, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root)
	if err != nil || got.Version != 15 || got.Rules[0].Key != "FR-3" {
		t.Fatalf("Load: %+v %v", got, err)
	}
}

func TestPullReplacesAtomically(t *testing.T) {
	root := t.TempDir()
	_ = Save(root, cp(15, rule("FR-3", 1, "old")))
	old := atomicfile.Rename
	atomicfile.Rename = func(string, string) error { return errors.New("power cut") }
	defer func() { atomicfile.Rename = old }()
	if err := Save(root, cp(17, rule("FR-3", 2, "new"))); err == nil {
		t.Fatal("want the fake crash")
	}
	got, err := Load(root)
	if err != nil || got.Version != 15 {
		t.Fatalf("old copy must survive: %+v %v", got, err)
	}
	if left, _ := os.ReadDir(filepath.Dir(Path(root))); len(left) != 1 {
		t.Fatalf("temp files left behind: %v", left)
	}
}

func TestDamagedCopySaysPull(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Dir(Path(root)), 0o755)
	_ = os.WriteFile(Path(root), []byte("{not json"), 0o644)
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "specpin pull") {
		t.Fatalf("got %v", err)
	}
}

func TestPullDiff(t *testing.T) {
	old := cp(15, rule("FR-3", 1, "Login locks after 10 failed attempts"), rule("FR-7", 1, "x"), rule("FR-8", 1, "same"))
	moved := rule("FR-8", 1, "same")
	moved.Module = "Notifications"
	nu := cp(17, rule("FR-3", 2, "Login locks after 5 failed attempts"), rule("FR-20", 1, "Refund needs a reason code"), moved)
	ch := Diff(old, nu)
	if len(ch.New) != 1 || ch.New[0].Key != "FR-20" {
		t.Fatalf("new: %+v", ch.New)
	}
	if len(ch.Changed) != 1 || ch.Changed[0].From != 1 || ch.Changed[0].To != 2 || ch.Changed[0].OldText == "" {
		t.Fatalf("changed: %+v", ch.Changed)
	}
	if len(ch.Retired) != 1 || ch.Retired[0].Key != "FR-7" {
		t.Fatalf("retired: %+v", ch.Retired)
	}
	if ch.Moved != 1 {
		t.Fatalf("moved: %d", ch.Moved)
	}
	first := Diff(nil, nu)
	if len(first.New) != 3 || first.New[0].Key != "FR-3" || first.New[1].Key != "FR-8" || first.New[2].Key != "FR-20" {
		t.Fatalf("first pull, key order FR-3 < FR-8 < FR-20: %+v", first.New)
	}
}

func TestPullMarksNeedsRecheck(t *testing.T) {
	links := []Link{link("FR-3", "ApproveRefund", store.RuleMark{RuleVersion: 2, RuleTextHash: "sha256:a", State: store.LinkCurrent, Commit: "abc1234"})}
	if n := Mark(links, cp(17, rule("FR-3", 3, "b"))); n != 1 || links[0].State != store.LinkNeedsRecheck {
		t.Fatalf("version up must need recheck: %+v", links[0])
	}
	// A later pull with no change keeps it until a person rechecks.
	if n := Mark(links, cp(18, rule("FR-3", 3, "b"))); n != 0 || links[0].State != store.LinkNeedsRecheck {
		t.Fatalf("pull must not clear it: %+v", links[0])
	}
	Recheck(&links[0], rule("FR-3", 3, "b"))
	if links[0].State != store.LinkCurrent || links[0].RuleVersion != 3 || links[0].RuleTextHash != "sha256:b" || links[0].Commit != "abc1234" {
		t.Fatalf("recheck: %+v", links[0])
	}
}

func TestPullMarksOrphaned(t *testing.T) {
	links := []Link{link("FR-7", "", store.RuleMark{RuleVersion: 1, State: store.LinkCurrent})}
	Mark(links, cp(17, rule("FR-3", 1, "a")))
	if links[0].State != store.LinkOrphaned {
		t.Fatalf("retired rule: %+v", links[0])
	}
	// Its module comes back (unarchived): nobody checked it meanwhile.
	Mark(links, cp(18, rule("FR-7", 1, "x")))
	if links[0].State != store.LinkNeedsRecheck {
		t.Fatalf("returning rule: %+v", links[0])
	}
}

func TestFirstPullComparesTextHash(t *testing.T) {
	links := []Link{
		link("FR-3", "", store.RuleMark{RuleTextHash: "sha256:same"}),
		link("FR-4", "", store.RuleMark{RuleTextHash: "sha256:old"}),
		link("FR-5", "", store.RuleMark{}),
	}
	Mark(links, cp(1, rule("FR-3", 2, "same"), rule("FR-4", 1, "new"), rule("FR-5", 1, "x")))
	if links[0].State != store.LinkCurrent || links[0].RuleVersion != 2 {
		t.Errorf("same text stays current and takes the version: %+v", links[0])
	}
	if links[1].State != store.LinkNeedsRecheck || links[2].State != store.LinkNeedsRecheck {
		t.Errorf("different or unknown text needs recheck: %+v %+v", links[1], links[2])
	}
}

func TestStale(t *testing.T) {
	c := cp(1)
	now := time.Now()
	c.CheckedAt = now.Add(-6 * 24 * time.Hour)
	if c.Stale(now) {
		t.Fatal("6 days is not stale")
	}
	c.CheckedAt = now.Add(-9 * 24 * time.Hour)
	if !c.Stale(now) {
		t.Fatal("9 days is stale")
	}
}

func TestReleaseNewerAndRequired(t *testing.T) {
	cut := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	a, b := rule("FR-9", 1, "a"), rule("FR-20", 1, "b")
	a.ApprovedAt, b.ApprovedAt = cut.Add(-time.Hour), cut.Add(24*time.Hour)
	c := cp(17, a, b)
	c.Releases = []wire.ReleaseAnswers{{Release: "release/1.2", Answers: []wire.RuleDecision{{RuleKey: "FR-20", Decision: wire.DecisionSkip}}}}
	if n := c.NewerSince(cut); len(n) != 1 || n[0].Key != "FR-20" {
		t.Fatalf("newer: %+v", n)
	}
	if req, waiting := c.Required("release/1.2", "FR-20"); req || waiting {
		t.Fatalf("skip: %v %v", req, waiting)
	}
	if req, _ := c.Required("", "FR-20"); !req {
		t.Fatal("off a release branch every rule is required")
	}
	if req, _ := c.Required("release/1.3", "FR-20"); !req {
		t.Fatal("answers are per release")
	}
	c.Releases[0].Answers[0].Decision = wire.DecisionPending
	if req, waiting := c.Required("release/1.2", "FR-20"); !req || !waiting {
		t.Fatalf("pending: %v %v", req, waiting)
	}
}

func TestCarryPrevious(t *testing.T) {
	old := cp(15, rule("FR-3", 2, "locks after 10"), rule("FR-4", 1, "x"))
	nu := cp(17, rule("FR-3", 3, "locks after 5"), rule("FR-4", 2, "y"))
	needed := func(key string, v int) bool { return key == "FR-3" && v == 2 }
	CarryPrevious(old, nu, needed)
	if txt, ok := nu.PreviousText("FR-3", 2); !ok || txt != "locks after 10" {
		t.Fatalf("FR-3 v2 kept: %+v", nu.Previous)
	}
	if _, ok := nu.PreviousText("FR-4", 1); ok {
		t.Fatal("FR-4 v1 has no link waiting; don't keep it")
	}
	// Next pull, link rechecked: the entry goes.
	next := cp(18, rule("FR-3", 3, "locks after 5"))
	CarryPrevious(nu, next, func(string, int) bool { return false })
	if len(next.Previous) != 0 {
		t.Fatalf("dropped once not needed: %+v", next.Previous)
	}
}
