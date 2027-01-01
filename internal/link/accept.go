package link

import (
	"sort"
	"time"

	"specpin.dev/specpin/internal/store"
)

// Accept saves a link set a person or another tool produced (for
// example the reply to a prompt printed with --print-prompt), with the
// same checks Link applies.
//
// Unlike Link, there is no agent to re-ask, and -- since M7 -- there
// may be more than one batch's worth of requirements to cover. reply
// is parsed exactly once: it is expected to be one combined JSON
// object whose "items" cover every batch's requirements together,
// exactly as --print-prompt showed them and exactly the same shape as
// before batching existed for the common, single-batch case. Each
// batch's own requirements are then validated and filled from the
// subset of parsed items whose "req" matches that batch -- Validate's
// existing "this requirement was not linked" check already catches a
// batch missing from the combined reply, no new logic needed for that.
//
// A batch that fails validation does not block any other batch's
// results from being proposed; see Result.FailedReqs.
func Accept(st *store.Store, slug, reply, by, commit string, opts Options, now time.Time) (*Result, error) {
	p, err := prepare(st, slug, opts)
	if err != nil {
		return nil, err
	}

	res := &Result{DocVersion: p.baseline.N, Attempts: 1}
	if len(p.batches) == 0 {
		res.Items = p.carried
		k, err := save(st, p.doc, slug, p.baseline.N, res.Items, nil, by, commit, now)
		if err != nil {
			return nil, err
		}
		res.K = k
		return res, nil
	}

	parsed, perr := Parse(reply)
	if perr != nil {
		res.Problems = []Problem{{Msg: perr.Error()}}
		res.FailedReqs = allBatchReqIDs(p.batches)
		return res, ErrRejected
	}
	byReq := map[string]store.LinkItem{}
	for _, it := range parsed {
		byReq[it.Req] = it
	}

	var allItems []store.LinkItem
	var allNotes []string
	var failed []string
	for _, b := range p.batches {
		var batchItems []store.LinkItem
		for _, r := range b.reqs {
			if it, ok := byReq[r.ID]; ok {
				batchItems = append(batchItems, it)
			}
		}
		if ps := Validate(batchItems, b.reqs, p.ix); len(ps) > 0 {
			res.Problems = append(res.Problems, ps...)
			failed = append(failed, reqIDs(b.reqs)...)
			continue
		}
		filled, notes := Fill(batchItems, b.reqs, p.ix)
		stamp(filled, b.reqs, commit)
		allItems = append(allItems, filled...)
		allNotes = append(allNotes, notes...)
	}

	res.Notes = allNotes
	sort.Strings(failed)
	res.FailedReqs = failed
	res.Items = append(append([]store.LinkItem{}, p.carried...), allItems...)

	if len(allItems) == 0 {
		return res, ErrRejected
	}
	k, err := save(st, p.doc, slug, p.baseline.N, res.Items, allItems, by, commit, now)
	if err != nil {
		return nil, err
	}
	res.K = k
	return res, nil
}

func allBatchReqIDs(batches []preparedBatch) []string {
	var ids []string
	for _, b := range batches {
		ids = append(ids, reqIDs(b.reqs)...)
	}
	sort.Strings(ids)
	return ids
}
