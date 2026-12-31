package drift

import (
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

// checkPulled adds what only a connected repo has: links whose rule changed
// or was retired since they were made, and on a release branch the owner's
// answers. The marks are worked out again here, so a link approved after the
// last pull is judged too; nothing is written.
func checkPulled(st *store.Store, d *store.Doc, dr *DocReport, c *remote.Copy, release string) error {
	links, err := linkfile.Load(st.Root)
	if err != nil {
		return err
	}
	markNow(links, c)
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
func markNow(links []linkfile.Link, c *remote.Copy) {
	ahead := map[int]bool{}
	for i, l := range links {
		r, ok := c.Rule(l.RuleKey)
		if l.State != store.LinkOrphaned && (!ok || (l.RuleVersion > r.Version && l.RuleTextHash != r.TextHash)) {
			ahead[i] = true
		}
	}
	remote.Mark(links, c)
	for i := range ahead {
		links[i].State = store.LinkNotPulled
	}
}
