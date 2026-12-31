package link

import (
	"errors"
	"fmt"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// Suggestions is what CI's suggested links come down to in this repo now.
type Suggestions struct {
	New []wire.SuggestedLink
	// Skipped says why another one can't be added, a sentence each.
	Skipped []string

	st *store.Store
	d  *store.Doc
	ix *codeindex.Index
}

// NewSuggestions compares suggested links with the code and the links here.
func NewSuggestions(st *store.Store, links []wire.SuggestedLink) (*Suggestions, error) {
	d, err := st.Doc(store.PulledDoc)
	if err != nil {
		return nil, err
	}
	ix, err := codeindex.Build(st.Root, codeindex.Options{})
	if err != nil {
		return nil, err
	}
	reqs, err := st.Requirements(d.Slug, d.Baseline().N)
	if err != nil {
		return nil, err
	}
	rules := map[string]bool{}
	for _, r := range reqs {
		rules[r.ID] = true
	}
	have, err := linkfile.Load(st.Root)
	if err != nil {
		return nil, err
	}
	linked := map[[2]string]bool{}
	for _, l := range have {
		linked[[2]string{l.RuleKey, l.ID}] = true
	}
	s := &Suggestions{st: st, d: d, ix: ix}
	for _, l := range links {
		sym, inCode := ix.Lookup(l.Symbol)
		switch {
		case linked[[2]string{l.RuleKey, l.Symbol}]: // added before
		case !rules[l.RuleKey]:
			s.Skipped = append(s.Skipped, fmt.Sprintf("%s isn't in the pulled rules. Run specpin pull.", l.RuleKey))
		case !inCode:
			s.Skipped = append(s.Skipped, fmt.Sprintf("%s for %s isn't in the code here. Check out the PR's branch.", l.Symbol, l.RuleKey))
		default:
			linked[[2]string{l.RuleKey, l.Symbol}] = true
			l.File = sym.File
			s.New = append(s.New, l)
		}
	}
	return s, nil
}

// Add writes the new links to the committed files, next to those a rule has.
// They are made against the code at HEAD, so that must be what is here.
func (s *Suggestions) Add() (linkfile.Saved, error) {
	dirty, err := gitx.Dirty(s.st.Root)
	if err != nil {
		return linkfile.Saved{}, err
	}
	if dirty {
		return linkfile.Saved{}, errors.New("you have uncommitted changes, so the code is not at any commit yet. Commit or stash them first")
	}
	reqs, err := s.st.Requirements(s.d.Slug, s.d.Baseline().N)
	if err != nil {
		return linkfile.Saved{}, err
	}
	byID := map[string]store.Requirement{}
	for _, r := range reqs {
		byID[r.ID] = r
	}
	_, items, err := linkfile.Approved(s.st, s.d)
	if err != nil {
		return linkfile.Saved{}, err
	}
	at := map[string]int{}
	for i, it := range items {
		at[it.Req] = i
	}
	commit := gitx.Head(s.st.Root)
	for _, l := range s.New {
		how := l.Why
		if how == "" {
			how = "Suggested by CI."
		}
		req := []store.Requirement{byID[l.RuleKey]}
		role := store.Implements
		if sym, _ := s.ix.Lookup(l.Symbol); sym.IsTest {
			role = store.Verifies
		}
		made, _ := Fill([]store.LinkItem{{Req: l.RuleKey, Status: store.Implemented, How: how, Symbols: []store.SymbolRef{{ID: l.Symbol, Role: role}}}}, req, s.ix)
		stamp(made, req, commit)
		made[0].Symbols[0].MadeBy = store.MadeByCI
		i, ok := at[l.RuleKey]
		if !ok || len(items[i].Symbols) == 0 { // none yet, or "nothing does this yet"
			if ok {
				items[i] = made[0]
				continue
			}
			at[l.RuleKey] = len(items)
			items = append(items, made[0])
			continue
		}
		items[i].Symbols = append(items[i].Symbols, made[0].Symbols...)
	}
	return linkfile.Replace(s.st, s.d, items)
}
