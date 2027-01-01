// Package prcheck is the release check: it compares two commits the way a
// pull request does, and checks the pulled rules only where they differ.
package prcheck

import (
	"fmt"
	"strings"
	"sync"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// Comparison is what differs between two commits.
type Comparison struct {
	Head, Target string // commits
	TargetName   string // the branch or commit as the person gave it
	Diff         []linkfile.Change
	// CodeChanged is the links that are the same on both sides while the code
	// they watch isn't. A change that breaks a rule mostly looks like this.
	CodeChanged []linkfile.Link

	// Workers is how many changes the judge is asked about at once. 0 is one.
	Workers int

	st           *store.Store
	ours, theirs []linkfile.Link
	checker      *drift.Checker
	theirIx      *codeindex.Index

	// The merge base: what this branch started from. The target can have moved
	// on since, and that isn't this branch's change.
	baseLinks    []linkfile.Link
	baseIx       *codeindex.Index
	changedFiles []string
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
	if c.theirs, err = linkfile.LoadAt(st.Root, target); err != nil {
		return nil, fmt.Errorf("on %s, %w", targetName, err)
	}
	c.Diff = linkfile.Diff(c.ours, c.theirs)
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
	if c.theirIx, err = codeindex.BuildAt(st.Root, target); err != nil {
		return nil, err
	}
	there := drift.Watched(c.theirIx, refs)
	for i, l := range same {
		if there[i] != c.checker.Fingerprint(l.SymbolRef) {
			c.CodeChanged = append(c.CodeChanged, l)
		}
	}

	base := gitx.MergeBase(st.Root, head, target)
	if base == "" {
		base = target
	}
	if c.baseLinks, err = linkfile.LoadAt(st.Root, base); err != nil {
		c.baseLinks = c.theirs // broken there, and mended since
	}
	if c.baseIx, err = codeindex.BuildAt(st.Root, base); err != nil {
		return nil, err
	}
	if c.changedFiles, err = gitx.FilesBetween(st.Root, base, head); err != nil {
		return nil, err
	}
	return c, nil
}

// Watch adds the links whose code an owner approved, when the two commits
// differ in something that the approval covers. Such a link may say nothing
// about it: the function can use something now that it didn't when it was
// linked.
func (c *Comparison) Watch(rules *remote.Copy) {
	known := map[string]bool{}
	for _, d := range c.changes() {
		known[id(d.Link)] = true
	}
	standing := drift.Standings(c.Index(), rules, c.ours)
	for _, l := range c.ours {
		if known[id(l)] || standing(l) == drift.NotApproved {
			continue
		}
		now := c.checker.Check(l.SymbolRef).ID
		if there := drift.ApprovalHash(c.theirIx, now); there != "" && there != drift.ApprovalHash(c.Index(), now) {
			c.CodeChanged = append(c.CodeChanged, l)
		}
	}
}

func id(l linkfile.Link) string { return l.RuleKey + "\x00" + l.ID }

// Result is what a check found. A Note is worth knowing and no problem.
type Result struct {
	Findings []wire.Finding
	Notes    []wire.Note
}

// Index is the code at Head.
func (c *Comparison) Index() *codeindex.Index { return c.checker.Index() }

// Check checks what differs against the pulled rules. judge decides whether
// changed code still does what its rule says; without one, every change to
// linked code is a finding. A judge that fails doesn't stop the check: failed
// hears about it, and the change is a finding.
func (c *Comparison) Check(rules *remote.Copy, judge drift.Judge, failed func(error)) (*Result, error) {
	res := &Result{Findings: []wire.Finding{}, Notes: []wire.Note{}}
	standing := drift.Standings(c.checker.Index(), rules, c.ours)
	approved := func(l linkfile.Link) bool { return standing(l) == drift.Approved }
	changes := c.changes()
	reports := make([]drift.SymbolReport, len(changes)) // the linked code as it is now
	since := map[int]drift.SinceApproval{}              // approved functions that use something that changed
	for i, d := range changes {
		if d.Link.ID == "" {
			continue
		}
		reports[i] = c.checker.Check(d.Link.SymbolRef)
		if d.Side != linkfile.OnlyOnTarget && standing(d.Link) == drift.UsesChanged {
			since[i] = c.checker.SinceApproval(rules, d.Link, reports[i])
		}
	}
	judged := c.judgeAll(changes, reports, rules, approved, since, judge)
	for i, d := range changes {
		l, sr := d.Link, reports[i]
		f := wire.Finding{RuleKey: l.RuleKey, RuleVersion: l.RuleVersion, Module: l.Module, Symbol: l.ID, File: l.File, Side: d.Side}
		add := func(kind, format string, a ...any) {
			f := f
			f.Kind, f.Text = kind, fmt.Sprintf(format, a...)
			if kind == wire.KindDrift {
				f.BodyHash = drift.ApprovalHash(c.Index(), sr.ID) // an owner can approve it
			}
			res.Findings = append(res.Findings, f)
		}
		if l.ID != "" {
			if sym, ok := c.Index().Lookup(sr.ID); ok {
				f.BodyHash, f.File = c.Index().BodyHash(sym), sr.File
			}
		}
		if d.Side == linkfile.OnlyOnTarget {
			if c.linked(l.RuleKey) {
				add(wire.KindOnlyOnTarget, "only on %s: the link to %s", c.TargetName, Short(l.ID))
			} else {
				add(wire.KindOnlyOnTarget, "only on %s: not linked on this branch", c.TargetName)
			}
			continue
		}
		r, ok := rules.Rule(l.RuleKey)
		switch {
		case !ok && l.State == store.LinkOrphaned:
			add(wire.KindOrphaned, "the rule was retired. Run specpin recheck %s --unlink", l.RuleKey)
			continue
		case !ok:
			add(wire.KindNotPulled, "the rule isn't in the pulled copy. Run specpin pull")
			continue
		case ahead(l, r):
			add(wire.KindNotPulled, "linked to v%d, the pulled copy has v%d. Run specpin pull", l.RuleVersion, r.Version)
			continue
		}
		f.RuleVersion, f.Module = r.Version, r.Module
		drifted := false
		if l.ID != "" {
			if sr.State == drift.SymMoved {
				res.Notes = append(res.Notes, wire.Note{RuleKey: l.RuleKey, Symbol: l.ID, NewSymbol: sr.ID, NewFile: sr.File,
					Text: fmt.Sprintf("renamed to %s in %s, same code. Update the link with specpin link", tail(sr.ID), sr.File)})
			}
			if s, ok := since[i]; ok {
				text := usesText(l.ID, s)
				if v, asked := judged[i]; asked {
					switch {
					case v.err != nil:
						failed(v.err)
						text += ". specpin couldn't judge it"
					case v.Verdict == drift.StillMatches:
						res.Notes = append(res.Notes, wire.Note{RuleKey: l.RuleKey, Symbol: l.ID, Text: "approved on the dashboard. " + text + ", and that doesn't touch the rule"})
						continue
					default:
						text, f.ProposedRule = v.Why, v.ProposedRule
					}
				}
				add(wire.KindDrift, "%s", text)
				continue
			}
			switch sr.State {
			case drift.SymMissing:
				f.MovedTo = sameName(c.checker.Index(), l.ID)
				switch {
				case sr.ParseError != "":
					f.MovedTo = ""
					add(wire.KindBrokenLink, "%s can't be read: %s", tail(l.ID), sr.ParseError)
				case f.MovedTo != "":
					add(wire.KindBrokenLink, "%s isn't in %s any more. There is one in %s, with other code", tail(l.ID), l.File, f.MovedTo)
				default:
					add(wire.KindBrokenLink, "%s isn't in the code any more (%s)", tail(l.ID), l.File)
				}
				continue
			case drift.SymChanged:
				if approved(l) {
					res.Notes = append(res.Notes, wire.Note{RuleKey: l.RuleKey, Symbol: l.ID, Text: "approved on the dashboard"})
					continue
				}
				text := changeText(l.ID, sr)
				if v, asked := judged[i]; asked {
					switch {
					case v.err != nil:
						failed(v.err)
						text += ". specpin couldn't judge it"
					case v.Verdict == drift.StillMatches:
						text = ""
					default:
						text, f.ProposedRule = v.Why, v.ProposedRule
					}
				}
				if drifted = text != ""; drifted {
					add(wire.KindDrift, "%s", text)
				}
			}
		}
		links := []linkfile.Link{l}
		remote.Mark(links, rules, approved)
		if links[0].State == store.LinkNeedsRecheck && !drifted {
			if l.RuleVersion > 0 && l.RuleVersion < r.Version {
				add(wire.KindNeedsRecheck, "linked to v%d, the rule is now v%d. Run specpin recheck %s", l.RuleVersion, r.Version, l.RuleKey)
			} else {
				add(wire.KindNeedsRecheck, "the rule changed since it was linked. Run specpin recheck %s", l.RuleKey)
			}
		}
	}
	gaps, err := c.gaps(rules)
	if err != nil {
		return nil, err
	}
	res.Findings = append(append(res.Findings, gaps...), c.notBuilt(rules)...)
	return res, nil
}

// verdict is what the judge said about one change, or why it couldn't.
type verdict struct {
	*drift.Explanation
	err error
}

// judgeAll asks the judge about every link whose code changed, by its place in
// changes.
func (c *Comparison) judgeAll(changes []linkfile.Change, reports []drift.SymbolReport, rules *remote.Copy, approved func(linkfile.Link) bool, since map[int]drift.SinceApproval, judge drift.Judge) map[int]verdict {
	out := map[int]verdict{}
	if judge == nil {
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, max(1, c.Workers))
	for i, d := range changes {
		l := d.Link
		r, ok := rules.Rule(l.RuleKey)
		s, usesChanged := since[i]
		if d.Side == linkfile.OnlyOnTarget || !ok || reports[i].State != drift.SymChanged && !usesChanged || ahead(l, r) || approved(l) {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-slots }()
			var e *drift.Explanation
			var err error
			if usesChanged {
				e, err = c.checker.ExplainSince(s, r, l, reports[i], judge)
			} else {
				e, err = c.checker.Explain(l.RuleKey, r.Text, l.How, l.SymbolRef, reports[i], judge)
			}
			mu.Lock()
			out[i] = verdict{e, err}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	return out
}

// ahead reports whether a link was made against a newer rule than the copy
// here has.
func ahead(l linkfile.Link, r wire.Rule) bool {
	return l.RuleVersion > r.Version && l.RuleTextHash != r.TextHash
}

// Warning reports whether a finding is only a warning: a gap, or a rule
// nobody has built yet. Neither ever fails a check.
func Warning(f wire.Finding) bool {
	return f.Kind == wire.KindNotCovered || f.Kind == wire.KindNotBuilt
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

// usesText says what changed about a function that an owner approved and that
// is itself the same.
func usesText(symbol string, s drift.SinceApproval) string {
	if len(s.Used) == 0 {
		return Short(symbol) + " uses code that changed since it was approved"
	}
	var used []string
	for _, u := range s.Used {
		used = append(used, Short(u))
	}
	return fmt.Sprintf("%s uses %s, which changed since it was approved", Short(symbol), strings.Join(used, ", "))
}

// Short is a symbol's ID without the folders of its package:
// example.com/app/wallet.TopUp is wallet.TopUp.
func Short(id string) string {
	if id == "" {
		return "no code"
	}
	return id[strings.LastIndexByte(id, '/')+1:]
}
