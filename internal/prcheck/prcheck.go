// Package prcheck is the release check: it compares two commits the way a
// pull request does, and checks the pulled rules only where they differ.
package prcheck

import (
	"fmt"
	"strings"

	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

// The kinds of a Finding.
const (
	KindDrift        = "drift"
	KindBrokenLink   = "broken_link"
	KindNeedsRecheck = "needs_recheck"
	KindOrphaned     = "orphaned"
	KindOnlyOnTarget = "only_on_target"
	KindNotPulled    = "not_pulled"
)

// Finding is one thing a person should look at.
type Finding struct {
	RuleKey string `json:"rule_key"`
	Symbol  string `json:"symbol"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
}

// Comparison is what differs between two commits.
type Comparison struct {
	Head, Target string // commits
	TargetName   string // the branch or commit as the person gave it
	Diff         []linkfile.Change
	// CodeChanged is the links that are the same on both sides while the code
	// they watch isn't. A change that breaks a rule mostly looks like this.
	CodeChanged []linkfile.Link

	st      *store.Store
	ours    []linkfile.Link
	checker *drift.Checker
}

// Count is how many links are on side s of the difference.
func (c *Comparison) Count(s string) int {
	n := 0
	for _, d := range c.Diff {
		if d.Side == s {
			n++
		}
	}
	return n
}

// Rules is how many rules Check looks at.
func (c *Comparison) Rules() int {
	keys := map[string]bool{}
	for _, d := range c.Diff {
		keys[d.Link.RuleKey] = true
	}
	for _, l := range c.CodeChanged {
		keys[l.RuleKey] = true
	}
	return len(keys)
}

// Compare reads the links and the code committed on both sides. The work tree
// isn't looked at.
func Compare(st *store.Store, head, target, targetName string) (*Comparison, error) {
	c := &Comparison{Head: head, Target: target, TargetName: targetName, st: st}
	var err error
	if c.ours, err = linkfile.LoadAt(st.Root, head); err != nil {
		return nil, err
	}
	theirs, err := linkfile.LoadAt(st.Root, target)
	if err != nil {
		return nil, fmt.Errorf("on %s, %w", targetName, err)
	}
	c.Diff = linkfile.Diff(c.ours, theirs)
	if c.checker, err = drift.NewChecker(st, st.Root, head, linkfile.Items(c.ours)); err != nil {
		return nil, err
	}
	differs := map[string]bool{}
	for _, d := range c.Diff {
		differs[id(d.Link)] = true
	}
	var same []linkfile.Link
	var refs []store.SymbolRef
	for _, l := range c.ours {
		if l.ID != "" && !differs[id(l)] {
			same, refs = append(same, l), append(refs, l.SymbolRef)
		}
	}
	there, err := drift.WatchedAt(st.Root, target, refs)
	if err != nil {
		return nil, err
	}
	for i, l := range same {
		if there[i] != c.checker.Fingerprint(l.SymbolRef) {
			c.CodeChanged = append(c.CodeChanged, l)
		}
	}
	return c, nil
}

func id(l linkfile.Link) string { return l.RuleKey + "\x00" + l.ID }

// Check checks what differs against the pulled rules. judge decides whether
// changed code still does what its rule says; without one, every change to
// linked code is a finding. A judge that fails doesn't stop the check: failed
// hears about it, and the change is a finding.
func (c *Comparison) Check(rules *remote.Copy, judge drift.Judge, failed func(error)) ([]Finding, error) {
	findings := []Finding{}
	for _, d := range c.changes() {
		l := d.Link
		add := func(kind, format string, a ...any) {
			findings = append(findings, Finding{RuleKey: l.RuleKey, Symbol: l.ID, Kind: kind, Text: fmt.Sprintf(format, a...)})
		}
		if d.Side == linkfile.OnlyOnTarget {
			if c.linked(l.RuleKey) {
				add(KindOnlyOnTarget, "only on %s: the link to %s", c.TargetName, Short(l.ID))
			} else {
				add(KindOnlyOnTarget, "only on %s: not linked on this branch", c.TargetName)
			}
			continue
		}
		r, ok := rules.Rule(l.RuleKey)
		switch {
		case !ok && l.State == store.LinkOrphaned:
			add(KindOrphaned, "the rule was retired. Run specpin recheck %s --unlink", l.RuleKey)
			continue
		case !ok:
			add(KindNotPulled, "the rule isn't in the pulled copy. Run specpin pull")
			continue
		case l.RuleVersion > r.Version && l.RuleTextHash != r.TextHash:
			add(KindNotPulled, "linked to v%d, the pulled copy has v%d. Run specpin pull", l.RuleVersion, r.Version)
			continue
		}
		drifted := false
		if l.ID != "" {
			sr := c.checker.Check(l.SymbolRef)
			switch sr.State {
			case drift.SymMissing:
				if sr.ParseError != "" {
					add(KindBrokenLink, "%s can't be read: %s", Short(l.ID), sr.ParseError)
				} else {
					add(KindBrokenLink, "%s isn't in the code any more (%s)", Short(l.ID), l.File)
				}
				continue
			case drift.SymChanged:
				text := changeText(l.ID, sr)
				if judge != nil {
					e, err := c.checker.Explain(l.RuleKey, r.Text, l.How, l.SymbolRef, sr, judge)
					switch {
					case err != nil:
						failed(err)
					case e.Verdict == drift.StillMatches:
						text = ""
					default:
						text = e.Why
					}
				}
				if drifted = text != ""; drifted {
					add(KindDrift, "%s", text)
				}
			}
		}
		links := []linkfile.Link{l}
		remote.Mark(links, rules)
		if links[0].State == store.LinkNeedsRecheck && !drifted {
			if l.RuleVersion > 0 && l.RuleVersion < r.Version {
				add(KindNeedsRecheck, "linked to v%d, the rule is now v%d. Run specpin recheck %s", l.RuleVersion, r.Version, l.RuleKey)
			} else {
				add(KindNeedsRecheck, "the rule changed since it was linked. Run specpin recheck %s", l.RuleKey)
			}
		}
	}
	return findings, nil
}

// changes is everything to check, by rule and symbol.
func (c *Comparison) changes() []linkfile.Change {
	all := append([]linkfile.Change{}, c.Diff...)
	for _, l := range c.CodeChanged {
		all = append(all, linkfile.Change{Link: l, Side: linkfile.Changed})
	}
	linkfile.SortChanges(all)
	return all
}

func (c *Comparison) linked(rule string) bool {
	for _, l := range c.ours {
		if l.RuleKey == rule {
			return true
		}
	}
	return false
}

// changeText says what changed about linked code when nobody judged it.
func changeText(symbol string, sr drift.SymbolReport) string {
	name := Short(symbol)
	if len(sr.ChangedRefs) > 0 {
		var used []string
		for _, r := range sr.ChangedRefs {
			used = append(used, Short(r))
		}
		return fmt.Sprintf("%s uses %s, which changed since it was linked", name, strings.Join(used, ", "))
	}
	return name + " changed since it was linked"
}

// Short is a symbol's ID without the folders of its package:
// example.com/app/wallet.TopUp is wallet.TopUp.
func Short(id string) string {
	if id == "" {
		return "no code"
	}
	return id[strings.LastIndexByte(id, '/')+1:]
}
