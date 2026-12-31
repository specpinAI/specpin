package drift

import (
	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

// checkPulled adds what only a connected repo has: links whose rule changed
// or was retired since they were made, and changes an owner approved on the
// dashboard. The marks are worked out again here, so a link approved after the
// last pull is judged too; nothing is written.
func checkPulled(st *store.Store, dr *DocReport, c *remote.Copy, ix *codeindex.Index) error {
	links, err := linkfile.Load(st.Root)
	if err != nil {
		return err
	}
	approved := ApprovedLinks(ix, c, links)
	markNow(links, c, approved)
	markApproved(dr, links, approved)
	recheck := map[string]bool{}
	for _, l := range links {
		if l.State == store.LinkNeedsRecheck {
			recheck[l.RuleKey] = true
		}
	}
	for i := range dr.Requirements {
		r := &dr.Requirements[i]
		if recheck[r.ID] && (r.State == ReqOK || r.State == ReqNotApplicable) {
			r.State = ReqNeedsRecheck
		}
	}
	for _, l := range links {
		if l.State == store.LinkCurrent {
			continue
		}
		t := LinkToCheck{Req: l.RuleKey, Symbol: l.ID, State: l.State, From: l.RuleVersion}
		if r, ok := c.Rule(l.RuleKey); ok {
			t.To, t.Now = r.Version, r.Text
			t.Was, _ = c.PreviousText(l.RuleKey, l.RuleVersion)
		}
		dr.LinksToCheck = append(dr.LinksToCheck, t)
	}
	remote.SortByKey(dr.LinksToCheck, func(t LinkToCheck) string { return t.Req })
	return nil
}

// markNow is remote.Mark for links that may be newer than the rules pulled
// here, because they came in with someone else's commit. Those say so, and
// nothing about the link itself is known until the next pull.
func markNow(links []linkfile.Link, c *remote.Copy, approved func(linkfile.Link) bool) {
	ahead := map[int]bool{}
	for i, l := range links {
		r, ok := c.Rule(l.RuleKey)
		if l.State != store.LinkOrphaned && (!ok || (l.RuleVersion > r.Version && l.RuleTextHash != r.TextHash)) {
			ahead[i] = true
		}
	}
	remote.Mark(links, c, approved)
	for i := range ahead {
		links[i].State = store.LinkNotPulled
	}
}

// ApprovedLinks tells which of links an owner approved on the dashboard with
// the code as it is in ix. Once the code changes again, the approval doesn't
// count any more.
func ApprovedLinks(ix *codeindex.Index, c *remote.Copy, links []linkfile.Link) func(linkfile.Link) bool {
	if len(c.Approvals) == 0 {
		return func(linkfile.Link) bool { return false }
	}
	direct, whole := linkedSymbols(linkfile.Items(links))
	return func(l linkfile.Link) bool {
		return l.ID != "" && c.Approved(l.RuleKey, l.ID, bodyHash(ix, checkSymbol(l.SymbolRef, ix, direct, whole)))
	}
}

// markApproved takes the approved changes out of the drift.
func markApproved(dr *DocReport, links []linkfile.Link, approved func(linkfile.Link) bool) {
	is := map[[2]string]bool{}
	for _, l := range links {
		if approved(l) {
			is[[2]string{l.RuleKey, l.ID}] = true
		}
	}
	for i := range dr.Requirements {
		r := &dr.Requirements[i]
		if r.State != ReqChanged {
			continue
		}
		state := ReqApproved
		for j := range r.Symbols {
			s := &r.Symbols[j]
			if s.Approved = s.State == SymChanged && is[[2]string{r.ID, s.linked}]; !s.Approved {
				state = worstReq(state, symToReqState(s.State))
			}
		}
		r.State = state
	}
}
