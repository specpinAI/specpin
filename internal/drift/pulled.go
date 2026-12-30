package drift

import (
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

// checkPulled adds what only a connected repo has: links whose rule changed
// or was retired since they were made, and on a release branch the owner's
// answers. The marks are worked out again here, so a link approved after the
// last pull is judged too; nothing is written.
func checkPulled(st *store.Store, d *store.Doc, dr *DocReport, c *remote.Copy, release string) error {
	var links []remote.Link
	if ls := d.ApprovedLinkSet(); ls != nil {
		items, err := st.LinkItems(d.Slug, ls.K)
		if err != nil {
			return err
		}
		links = remote.List(items)
		remote.Mark(links, c)
	}
	recheck, skipped := map[string]bool{}, map[string]bool{}
	for _, l := range links {
		if l.State == store.LinkNeedsRecheck {
			recheck[l.RuleKey] = true
		}
	}
	for i := range dr.Requirements {
		r := &dr.Requirements[i]
		required, waiting := c.Required(release, r.ID)
		r.WaitingOnOwner = waiting
		switch {
		case !required:
			r.State = ReqSkipped
			skipped[r.ID] = true
		case recheck[r.ID] && (r.State == ReqOK || r.State == ReqNotApplicable):
			r.State = ReqNeedsRecheck
		}
	}
	for _, l := range links {
		if l.State == store.LinkCurrent || skipped[l.RuleKey] {
			continue
		}
		t := LinkToCheck{Req: l.RuleKey, Symbol: l.Symbol, State: l.State, From: l.RuleVersion}
		if r, ok := c.Rule(l.RuleKey); ok {
			t.To, t.Now = r.Version, r.Text
			t.Was, _ = c.PreviousText(l.RuleKey, l.RuleVersion)
		}
		dr.LinksToCheck = append(dr.LinksToCheck, t)
	}
	remote.SortByKey(dr.LinksToCheck, func(t LinkToCheck) string { return t.Req })
	return nil
}
