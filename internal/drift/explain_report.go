package drift

import (
	"strings"
	"sync"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
)

// MaxExplainParallel is the most concurrent agent calls ExplainReport
// will ever make, regardless of what parallel is passed (D10).
const MaxExplainParallel = 4

// ExplainReport fills in Explanation for every changed or moved
// requirement in rep, comparing each symbol's code at its doc's
// approved link set commit against the current code at root. progress,
// if non-nil, is called just before each requirement is asked about,
// for printing progress to stderr; it never affects the result. A
// requirement's State is never touched here -- an explanation is
// advice a person can act on, not something that clears a change by
// itself (only ack, D5, does that).
//
// parallel caps how many requirements are asked about at once, clamped
// to [1, MaxExplainParallel]; 0 or 1 processes them one at a time, in
// order, exactly as if there were no concurrency at all -- the default,
// since asking several things of an agent at once costs more and isn't
// free of surprises.
func ExplainReport(st *store.Store, root string, rep *Report, respond Respond, agentName string, now time.Time, parallel int, progress func(doc, reqID string)) error {
	switch {
	case parallel < 1:
		parallel = 1
	case parallel > MaxExplainParallel:
		parallel = MaxExplainParallel
	}
	var ix *codeindex.Index // current code; built at most once, lazily
	for di := range rep.Docs {
		dr := &rep.Docs[di]
		if !docHasExplainable(dr) {
			continue
		}
		d, err := st.Doc(dr.Doc)
		if err != nil {
			return err
		}
		ls := d.ApprovedLinkSet()
		items, err := linkItemsByReq(st, dr.Doc, ls)
		if err != nil {
			return err
		}
		var oldIx *codeindex.Index
		var oldCodeUnavailable string
		if ls != nil && ls.Commit != "" {
			if !gitx.CommitReachable(root, ls.Commit) {
				// A shallow checkout (or a rewritten baseline) that
				// never fetched back this far -- BuildAt would
				// otherwise surface git's own raw error ("not a tree
				// object"), the exact kind of internal message this
				// project never shows a person. oldIx stays nil, same
				// degrade path as "no commit recorded at all" below,
				// just with a more specific reason.
				oldCodeUnavailable = "the approved commit is not in this repository's history (a shallow checkout?); fetch more history to see an explanation"
			} else if oldIx, err = codeindex.BuildAt(root, ls.Commit); err != nil {
				return err
			}
		}
		if ix == nil {
			if ix, err = codeindex.Build(root, codeindex.Options{}); err != nil {
				return err
			}
		}

		sem := make(chan struct{}, parallel)
		var wg sync.WaitGroup
		var mu sync.Mutex
		var firstErr error
		for ri := range dr.Requirements {
			req := &dr.Requirements[ri]
			if req.State != ReqChanged && req.State != ReqMoved {
				continue
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(req *ReqReport) {
				defer wg.Done()
				defer func() { <-sem }()
				if progress != nil {
					progress(dr.Doc, req.ID)
				}
				if oldIx == nil {
					why := "There is no commit to compare the old code against."
					if oldCodeUnavailable != "" {
						why = oldCodeUnavailable
					}
					req.Explanation = &Explanation{Verdict: Unsure, Why: why, By: agentName}
					return
				}
				in, oldFP, newFP := buildExplainInput(*req, items[req.ID], oldIx, ix)
				key := ExplainCacheKey(req.Text, req.Quote, oldFP, newFP)
				exp, err := ExplainCached(st, key, in, respond, agentName, now)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				req.Explanation = exp
			}(req)
		}
		wg.Wait()
		if firstErr != nil {
			return firstErr
		}
	}
	return nil
}

func docHasExplainable(dr *DocReport) bool {
	for _, r := range dr.Requirements {
		if r.State == ReqChanged || r.State == ReqMoved {
			return true
		}
	}
	return false
}

func linkItemsByReq(st *store.Store, slug string, ls *store.LinkSetMeta) (map[string]store.LinkItem, error) {
	items := map[string]store.LinkItem{}
	if ls == nil {
		return items, nil
	}
	all, err := st.LinkItems(slug, ls.K)
	if err != nil {
		return nil, err
	}
	for _, it := range all {
		items[it.Req] = it
	}
	return items, nil
}

// buildExplainInput gathers everything Explain needs for req from the
// link item's originally-linked symbols (old code, via oldIx) and
// req's current symbols (new code, via ix), plus a fingerprint summary
// of each side for the cache key.
func buildExplainInput(req ReqReport, item store.LinkItem, oldIx, ix *codeindex.Index) (in ExplainInput, oldFingerprints, newFingerprints string) {
	var oldParts, newParts, idents, oldFPs, newFPs, subjects []string
	refsByID := map[string]store.SymbolRef{}
	for _, ref := range item.Symbols {
		refsByID[ref.ID] = ref
	}
	// seenCommits dedupes subjects by SHA, not by text: two linked
	// symbols changed in the very same commit otherwise contributed
	// the identical subject line twice (a real field-testing find --
	// one commit touching two linked functions showed its own message
	// to the agent twice). Keyed by SHA, not subject text, so two
	// genuinely different commits that happen to share a message are
	// never wrongly merged into one.
	seenCommits := map[string]bool{}
	for _, ref := range item.Symbols {
		if ref.SubLines != nil {
			// Only the linked lines, not the whole symbol -- less
			// irrelevant context for the agent, same reason
			// BuildCodeComparison (the Drift proof screen) narrows too.
			// Already resolved and stored by Fill, same as Lines is.
			if src, err := oldIx.SourceLines(ref.File, ref.SubLines[0], ref.SubLines[1]); err == nil {
				oldParts = append(oldParts, src)
			}
		} else if src, err := oldIx.Source(ref.ID); err == nil {
			oldParts = append(oldParts, src)
		}
		oldFPs = append(oldFPs, ref.Fingerprint)
		idents = append(idents, symbolBareName(ref.ID))
	}
	for _, sr := range req.Symbols {
		idents = append(idents, symbolBareName(sr.ID))
		for _, c := range sr.Commits {
			if c.Subject != "" && !seenCommits[c.SHA] {
				seenCommits[c.SHA] = true
				subjects = append(subjects, c.Subject)
			}
		}
		if sr.State == SymOK {
			continue
		}
		if sym, ok := ix.Lookup(sr.ID); ok {
			newFPs = append(newFPs, sym.Fingerprint)
			if sr.SubLines != nil {
				if src, err := ix.SourceLines(sr.File, sr.SubLines[0], sr.SubLines[1]); err == nil {
					newParts = append(newParts, src)
				}
			} else if src, err := ix.Source(sr.ID); err == nil {
				newParts = append(newParts, src)
			}
		}
		// When this symbol's own text is unchanged and what actually
		// drifted is a package-level reference, include that
		// referenced symbol's own old/new code and fingerprints too --
		// otherwise the agent would see identical old/new code for sr
		// itself, and two different reference-only changes would share
		// an explain cache key (oldFPs/newFPs below unchanged between
		// them), returning a stale cached explanation for the second.
		if origRef, ok := refsByID[sr.ID]; ok {
			for _, refID := range sr.ChangedRefs {
				oldFPs = append(oldFPs, origRef.RefFingerprints[refID])
				if src, err := oldIx.Source(refID); err == nil {
					oldParts = append(oldParts, src)
				}
				if cur, ok := ix.Lookup(refID); ok {
					newFPs = append(newFPs, cur.Fingerprint)
					if src, err := ix.Source(refID); err == nil {
						newParts = append(newParts, src)
					}
				}
				idents = append(idents, symbolBareName(refID))
			}
		}
	}
	in = ExplainInput{
		ReqText:        req.Text,
		Quote:          req.Quote,
		How:            item.How,
		OldCode:        strings.Join(oldParts, "\n\n"),
		NewCode:        strings.Join(newParts, "\n\n"),
		CommitSubjects: subjects,
		Identifiers:    idents,
	}
	return in, strings.Join(oldFPs, ","), strings.Join(newFPs, ",")
}

// symbolBareName returns id's declared name without its package or
// receiver type, e.g. "example.com/app/otp.codeTTL" -> "codeTTL",
// "example.com/app/auth.Auth.Register" -> "Register".
func symbolBareName(id string) string {
	if dot := strings.LastIndexByte(id, '.'); dot >= 0 {
		return id[dot+1:]
	}
	return id
}
