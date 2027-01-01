package drift

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/wire"
)

// ApprovalHash is what an approval on the dashboard covers: a function's body
// hash, and after a "+" one for everything it uses, such as the functions it
// calls. The first part alone says whether the function itself is still the
// one that was approved. It depends on the code only, not on the links, and
// names and files aren't part of it. "" means the function is gone.
func ApprovalHash(ix *codeindex.Index, symbol string) string {
	sym, ok := ix.Lookup(symbol)
	if !ok {
		return ""
	}
	own := ix.BodyHash(sym)
	var used []string
	for _, r := range uses(ix, symbol) {
		used = append(used, ix.ReferenceFingerprint(r))
	}
	if len(used) == 0 {
		return own
	}
	sort.Strings(used)
	sum := sha256.Sum256([]byte(strings.Join(used, "\n")))
	return own + "+" + hex.EncodeToString(sum[:12])
}

// uses lists what a function uses, as link records it: one level, and one more
// behind that. A const or a var uses nothing.
func uses(ix *codeindex.Index, symbol string) []codeindex.Symbol {
	refs, err := referencedSymbolsFor(ix, symbol, "", nil, nil)
	if err != nil {
		return nil
	}
	out := refs[:0:0]
	for _, r := range refs {
		if !r.IsTest {
			out = append(out, r)
		}
	}
	return out
}

// Standing is what the approvals of an owner say about a link.
type Standing int

const (
	NotApproved Standing = iota
	// Approved: the code is what an owner approved for the rule's current
	// version. Once the function itself changes, that doesn't count any more.
	Approved
	// UsesChanged: the function is what was approved, and something it uses
	// isn't. Whether the approval stays is for the judge to say.
	UsesChanged
)

// Standings tells how each of links stands with the code in ix.
func Standings(ix *codeindex.Index, c *remote.Copy, links []linkfile.Link) func(linkfile.Link) Standing {
	if len(c.Approvals) == 0 {
		return func(linkfile.Link) Standing { return NotApproved }
	}
	direct, whole := linkedSymbols(linkfile.Items(links))
	return func(l linkfile.Link) Standing {
		approved := approvalsOf(c, l)
		if len(approved) == 0 {
			return NotApproved
		}
		now := ApprovalHash(ix, checkLink(l.SymbolRef, ix, direct, whole).ID)
		own, _, _ := strings.Cut(now, "+")
		res := NotApproved
		for hash := range approved {
			was, _, _ := strings.Cut(hash, "+")
			switch {
			case now == "":
			case hash == now:
				return Approved
			case was == own:
				res = UsesChanged
			}
		}
		return res
	}
}

// KeepApproved tells which links need no recheck although their rule is newer:
// approved ones, and those where only something the function uses changed
// since. The latter are reported as changed code, so nothing gets lost.
func KeepApproved(ix *codeindex.Index, c *remote.Copy, links []linkfile.Link) func(linkfile.Link) bool {
	standing := Standings(ix, c, links)
	direct, whole := linkedSymbols(linkfile.Items(links))
	return func(l linkfile.Link) bool {
		switch standing(l) {
		case Approved:
			return true
		case UsesChanged:
			return checkLink(l.SymbolRef, ix, direct, whole).State == SymChanged
		}
		return false
	}
}

// approvalsOf is the body hashes approved for a link and its rule's current
// version.
func approvalsOf(c *remote.Copy, l linkfile.Link) map[string]bool {
	out := map[string]bool{}
	r, ok := c.Rule(l.RuleKey)
	if !ok || l.ID == "" {
		return out
	}
	for _, a := range c.Approvals {
		if a.RuleKey == l.RuleKey && a.RuleVersion == r.Version && a.Symbol == l.ID && a.BodyHash != "" {
			out[a.BodyHash] = true
		}
	}
	return out
}

// maxApprovedSearch is how many commits SinceApproval looks through for the
// code that was approved. It builds the whole code of each.
const maxApprovedSearch = 20

// SinceApproval is what changed about an approved function that is itself the
// same.
type SinceApproval struct {
	Used []string // what it uses and changed; empty when the approved code wasn't found

	old    *codeindex.Index
	commit string
}

// SinceApproval finds the code an owner approved in the history, and what l's
// function uses that differs from it.
func (c *Checker) SinceApproval(rules *remote.Copy, l linkfile.Link, sr SymbolReport) SinceApproval {
	approved := approvalsOf(rules, l)
	files := map[string]bool{l.File: true, sr.File: true}
	for _, r := range uses(c.ix, sr.ID) {
		files[r.File] = true
	}
	for _, f := range l.RefFiles {
		files[f] = true
	}
	delete(files, "")
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	// A state of these files lasts from one commit that touches them to the
	// next, so the commits that do are all there is to look at.
	for _, commit := range gitx.FilesCommits(c.root, c.commit, names, maxApprovedSearch) {
		old, err := c.olds.build(commit)
		if err != nil {
			continue
		}
		for _, id := range []string{l.ID, sr.ID} {
			if approved[ApprovalHash(old, id)] {
				return SinceApproval{Used: changedUses(old, id, c.ix, sr.ID), old: old, commit: commit}
			}
		}
	}
	return SinceApproval{}
}

func changedUses(old *codeindex.Index, oldID string, now *codeindex.Index, id string) []string {
	fp := func(ix *codeindex.Index, id string) string {
		if sym, ok := ix.Lookup(id); ok {
			return ix.ReferenceFingerprint(sym)
		}
		return ""
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range append(uses(old, oldID), uses(now, id)...) {
		if !seen[r.ID] && fp(old, r.ID) != fp(now, r.ID) {
			out = append(out, r.ID)
		}
		seen[r.ID] = true
	}
	sort.Strings(out)
	return out
}

// ExplainSince has judge decide whether an approved function still does what
// was approved, now that something it uses changed. The old code is the one
// the owner approved, so the judge sees only what came after.
func (c *Checker) ExplainSince(s SinceApproval, r wire.Rule, l linkfile.Link, sr SymbolReport, judge Judge) (*Explanation, error) {
	if s.old == nil {
		return &Explanation{Verdict: Unsure, Why: "The code that was approved isn't in this repo's history."}, nil
	}
	oldID := l.ID
	if _, ok := s.old.Lookup(oldID); !ok {
		oldID = sr.ID
	}
	side := func(ix *codeindex.Index, id string) string {
		var parts []string
		if src, err := ix.Source(id); err == nil {
			parts = append(parts, src)
		}
		for _, u := range s.Used {
			if src, err := ix.Source(u); err == nil {
				parts = append(parts, labelChangedRef(u, src))
			}
			if src, err := ix.InitOverrideSource(u); err == nil && src != "" {
				parts = append(parts, labelOverride(u, src))
			}
		}
		return strings.Join(parts, "\n\n")
	}
	in := ExplainInput{
		RuleKey: l.RuleKey, Symbol: sr.ID, ReqText: r.Text, Quote: r.Text,
		How:     "An owner approved the old code for this rule. The function is the same since; what it uses changed.",
		OldCode: side(s.old, oldID), NewCode: side(c.ix, sr.ID),
		Identifiers: []string{symbolBareName(sr.ID)},
	}
	seen := map[string]bool{}
	for _, u := range s.Used {
		in.Identifiers = append(in.Identifiers, symbolBareName(u))
		sym, ok := c.ix.Lookup(u)
		if !ok {
			continue
		}
		for _, commit := range gitx.LineCommits(c.root, s.commit, c.commit, sym.File, sym.StartLine, sym.EndLine) {
			if commit.Subject != "" && !seen[commit.SHA] {
				seen[commit.SHA] = true
				in.CommitSubjects = append(in.CommitSubjects, commit.Subject)
			}
		}
	}
	key := ExplainCacheKey(r.Text, fmt.Sprintf("approved %s", l.ID), ApprovalHash(s.old, oldID), ApprovalHash(c.ix, sr.ID))
	return cachedExplanation(c.st, key, func() (*Explanation, error) { return judge(in) })
}
