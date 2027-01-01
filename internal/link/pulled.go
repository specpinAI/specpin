package link

import (
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

// changedRules is --only changed for pulled rules: it splits them into those
// to ask about (never linked, or reworded since) and the links to keep. A
// rule a person has rechecked isn't asked about again.
func changedRules(st *store.Store, reqs []store.Requirement, prev []store.LinkItem) (send []store.Requirement, carried []store.LinkItem, err error) {
	c, err := remote.Load(st.Root)
	if err != nil {
		return nil, nil, err
	}
	links := linkfile.Flatten(prev)
	remote.Mark(links, c, nil)
	ask := map[string]bool{}
	for _, l := range links {
		if l.State != store.LinkCurrent {
			ask[l.RuleKey] = true
		}
	}
	byReq := map[string]store.LinkItem{}
	for _, it := range prev {
		byReq[it.Req] = it
	}
	for _, r := range reqs {
		if it, ok := byReq[r.ID]; ok && !ask[r.ID] {
			carried = append(carried, it)
		} else {
			send = append(send, r)
		}
	}
	return send, carried, nil
}

// orphaned returns the links to rules that aren't in reqs any more. Only a
// person removes those (`specpin recheck <ID> --unlink`), so linking again
// keeps them.
func orphaned(reqs []store.Requirement, prev []store.LinkItem) []store.LinkItem {
	have := map[string]bool{}
	for _, r := range reqs {
		have[r.ID] = true
	}
	var out []store.LinkItem
	for _, it := range prev {
		if !have[it.Req] {
			out = append(out, it)
		}
	}
	return out
}

// stamp records on every new link which version of the pulled rule it was
// made against, and the commit the code was at. Local requirements have no
// version, so nothing changes there.
func stamp(items []store.LinkItem, reqs []store.Requirement, commit string) {
	marks := map[string]store.RuleMark{}
	for _, r := range reqs {
		if r.RuleVersion > 0 {
			marks[r.ID] = store.RuleMark{RuleVersion: r.RuleVersion, RuleTextHash: r.TextHash, State: store.LinkCurrent, Commit: commit}
		}
	}
	for i := range items {
		for j := range items[i].Symbols {
			items[i].Symbols[j].RuleMark = marks[items[i].Req]
		}
		if len(items[i].Symbols) == 0 {
			items[i].RuleMark = marks[items[i].Req]
		}
	}
}

// approvePulled puts proposal ls into the committed files. Only the rules it
// is about change: links to other rules may have come in with a merge since.
func approvePulled(st *store.Store, d *store.Doc, ls *store.LinkSetMeta) (linkfile.Saved, error) {
	var res linkfile.Saved
	items, err := st.LinkItems(d.Slug, ls.K)
	if err != nil {
		return res, err
	}
	asked, err := st.Asked(d.Slug, ls.K)
	if err != nil {
		return res, err
	}
	_, have, err := linkfile.Approved(st, d)
	if err != nil {
		return res, err
	}
	var out []store.LinkItem
	for _, it := range items {
		if asked[it.Req] {
			out = append(out, it)
		}
	}
	for _, it := range have {
		if !asked[it.Req] {
			out = append(out, it)
		}
	}
	if res, err = linkfile.Replace(st, d, out); err != nil {
		return res, err
	}
	return res, st.DropLinkSet(d, ls.K)
}
