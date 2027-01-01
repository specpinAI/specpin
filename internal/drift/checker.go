package drift

import (
	"errors"
	"sort"
	"strings"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
)

// Judge says whether changed code still does what a rule says. AgentJudge is
// the developer's own agent.
type Judge func(in ExplainInput) (*Explanation, error)

// Checker checks links one by one against the code of one commit, with the
// same comparison verify uses. The release check needs a result per function,
// where verify gives one per requirement.
type Checker struct {
	st            *store.Store
	root, commit  string
	ix            *codeindex.Index
	direct, whole map[string]bool // see checkDoc
	olds          *oldCode
}

// NewChecker reads the code at commit. items is every link there.
func NewChecker(st *store.Store, root, commit string, items []store.LinkItem) (*Checker, error) {
	ix, err := codeindex.BuildAt(root, commit)
	if err != nil {
		return nil, err
	}
	c := &Checker{st: st, root: root, commit: commit, ix: ix}
	c.direct, c.whole = linkedSymbols(items)
	c.olds = &oldCode{root: root, bases: baseCommits(root, commit, &store.LinkSetMeta{}, items)}
	return c, nil
}

// linkedSymbols lists the symbols that implement a requirement, and those of
// them linked whole. changedReferences explains what they are for.
func linkedSymbols(items []store.LinkItem) (direct, whole map[string]bool) {
	direct, whole = map[string]bool{}, map[string]bool{}
	for _, it := range items {
		for _, s := range it.Symbols {
			if s.Role == store.Implements {
				direct[s.ID] = true
				if s.SubStmts == nil && s.SubField == "" {
					whole[s.ID] = true
				}
			}
		}
	}
	return direct, whole
}

// Index is the code at the checker's commit.
func (c *Checker) Index() *codeindex.Index { return c.ix }

// Check compares one link with the code.
func (c *Checker) Check(ref store.SymbolRef) SymbolReport {
	return checkLink(ref, c.ix, c.direct, c.whole)
}

// checkLink is checkSymbol, and goes on when the code is there under another
// name: what it uses can have changed all the same.
func checkLink(ref store.SymbolRef, ix *codeindex.Index, direct, whole map[string]bool) SymbolReport {
	sr := checkSymbol(ref, ix, direct, whole)
	if sr.State == SymMoved {
		ref.ID = sr.ID
		if there := checkSymbol(ref, ix, direct, whole); there.State == SymChanged {
			return there
		}
	}
	return sr
}

// Fingerprint is one string for all the code a link watches: the function
// itself and what it uses. Two commits with the same string have the same
// code as far as the link goes.
func (c *Checker) Fingerprint(ref store.SymbolRef) string { return watched(c.ix, ref) }

// Watched is Fingerprint for every ref in the code of another commit.
func Watched(ix *codeindex.Index, refs []store.SymbolRef) []string {
	out := make([]string, len(refs))
	for i, ref := range refs {
		out[i] = watched(ix, ref)
	}
	return out
}

func watched(ix *codeindex.Index, ref store.SymbolRef) string {
	ids := make([]string, 0, len(ref.RefFingerprints))
	for id := range ref.RefFingerprints {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var b strings.Builder
	for _, id := range append([]string{ref.ID}, ids...) {
		b.WriteString(id + "=")
		if sym, ok := ix.Lookup(id); ok {
			b.WriteString(ix.ReferenceFingerprint(sym))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Explain has judge decide whether a changed link still does what the rule
// says now. A verdict is kept, so the same change isn't asked about twice.
//
// Several can be asked at once.
func (c *Checker) Explain(ruleKey, ruleText, how string, ref store.SymbolRef, sr SymbolReport, judge Judge) (*Explanation, error) {
	old, err := c.olds.at(ruleKey, ref.ID)
	if errors.Is(err, errNoOldCode) {
		return &Explanation{Verdict: Unsure, Why: "The code it was linked to isn't in this repo's history."}, nil
	}
	if err != nil {
		return nil, err
	}
	if sr.File != "" {
		lines := sr.Lines
		if sr.SubLines != nil {
			lines = *sr.SubLines
		}
		sr.Commits = gitx.LineCommits(c.root, c.olds.bases.of(ruleKey, ref.ID), c.commit, sr.File, lines[0], lines[1])
	}
	req := ReqReport{ID: ruleKey, Text: ruleText, Quote: ruleText, Symbols: []SymbolReport{sr}}
	item := store.LinkItem{Req: ruleKey, How: how, Symbols: []store.SymbolRef{ref}}
	in, oldFP, newFP := buildExplainInput(req, item, func(string) *codeindex.Index { return old }, c.ix, c.direct)
	in.RuleKey, in.Symbol = ruleKey, sr.ID
	key := ExplainCacheKey(ruleText, ref.ID, oldFP, newFP)
	return cachedExplanation(c.st, key, func() (*Explanation, error) { return judge(in) })
}
