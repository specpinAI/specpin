package drift

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
)

// ErrAckDirty means the work tree has uncommitted changes, so acking
// now would record symbol locations that may not match any commit yet.
var ErrAckDirty = errors.New("you have uncommitted changes, so the code is not at any commit yet. Commit or stash them, or pass --dirty to ack anyway")

// ErrAckNoteRequired means the last explanation computed for this
// requirement said the change drifted, so acking it silently would
// hide that judgment; --note must say why it's fine anyway.
var ErrAckNoteRequired = errors.New("the last explanation for this said it drifted; pass --note to say why it's fine anyway")

// ErrAckMissing means a symbol linked to this requirement no longer
// exists anywhere in the current code, so there is nothing to point
// an updated link at.
var ErrAckMissing = errors.New("has a missing symbol; run `specpin relink` instead of ack")

// ErrAckNothingChanged means every one of this requirement's linked
// symbols still matches what is on record; there is nothing to ack.
var ErrAckNothingChanged = errors.New("has not changed; there is nothing to ack")

// referencedSymbolsFor returns codeindex.Index.ReferencedSymbols
// scoped to whichever of subField or subStmts governs (the same
// priority Fill's own version of this uses), or the whole symbol
// when neither is set. exclude is passed straight through to the
// *Filtered variants -- see
// codeindex.Index.ReferencedSymbolsFiltered's own doc comment for
// why: depth-2 expansion should never follow through a bridge some
// other requirement in the same doc already links directly.
func referencedSymbolsFor(ix *codeindex.Index, curID, subField string, subStmts *[2]int, exclude map[string]bool) ([]codeindex.Symbol, error) {
	switch {
	case subField != "":
		return ix.ReferencedSymbolsInFieldFiltered(curID, subField, exclude)
	case subStmts != nil:
		return ix.ReferencedSymbolsInRangeFiltered(curID, subStmts[0], subStmts[1], exclude)
	default:
		return ix.ReferencedSymbolsFiltered(curID, exclude)
	}
}

// Ack records that a changed or moved requirement's drift is fine as
// it is. For each of its symbols currently changed or moved, the
// stored fingerprint, file, and lines (and ID, for a move) are updated
// to match the current code, in a new approved link set -- link sets
// are never edited in place, so l<K> stays exactly as it was. Refuses
// on a dirty tree unless allowDirty. note is required when the cached
// explanation (if any) for this requirement's last change said it
// drifted. Logs "ack" in the decision log with each symbol's old and
// new fingerprint.
func Ack(st *store.Store, slug, reqID, note string, allowDirty bool, now time.Time) (*store.LinkSetMeta, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	baseline := d.Baseline()
	if baseline == nil {
		return nil, fmt.Errorf("%s has no approved baseline yet", slug)
	}
	ls, items, err := linkfile.Approved(st, d)
	if err != nil {
		return nil, err
	}
	if ls == nil {
		return nil, fmt.Errorf("%s has no approved link set yet; run `specpin link %s` and approve it first", slug, slug)
	}
	idx := -1
	for i, it := range items {
		if it.Req == reqID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("%s's approved link set has no requirement %q", slug, reqID)
	}

	dirty, err := gitx.Dirty(st.Root)
	if err != nil {
		return nil, err
	}
	if dirty && !allowDirty {
		return nil, ErrAckDirty
	}

	ix, err := codeindex.Build(st.Root, codeindex.Options{})
	if err != nil {
		return nil, err
	}

	// linkedDirectly is every symbol any requirement in this doc's
	// approved link set directly implements -- the same bridge-
	// exclusion set link.Fill builds, here built from the whole doc at
	// once (Ack already has every item, not just one batch's worth).
	linkedDirectly := map[string]bool{}
	linkedWhole := map[string]bool{}
	for _, it := range items {
		for _, s := range it.Symbols {
			if s.Role == store.Implements {
				linkedDirectly[s.ID] = true
				if s.SubStmts == nil && s.SubField == "" {
					linkedWhole[s.ID] = true
				}
			}
		}
	}

	item := items[idx]
	newSymbols := make([]store.SymbolRef, len(item.Symbols))
	var oldFPs, newFPs []string
	var changes []store.FingerprintChange
	anyChanged := false
	for i, ref := range item.Symbols {
		sr := checkSymbol(ref, ix, linkedDirectly, linkedWhole)
		oldFPs = append(oldFPs, ref.Fingerprint)
		switch sr.State {
		case SymMissing:
			return nil, fmt.Errorf("%s %s %w (%s)", slug, reqID, ErrAckMissing, ref.ID)
		case SymChanged, SymMoved:
			anyChanged = true
			sym, _ := ix.Lookup(sr.ID)
			newFPs = append(newFPs, sym.Fingerprint)
			for _, refID := range sr.ChangedRefs {
				// Without this, two different reference-only drifts
				// (the linked symbol's own fingerprint never changes in
				// either) would share the exact same oldFPs/newFPs, and
				// so the exact same explain cache key -- returning a
				// stale cached verdict from the first for the second.
				oldFPs = append(oldFPs, ref.RefFingerprints[refID])
				if cur, ok := ix.Lookup(refID); ok {
					// ReferenceFingerprint, not cur.Fingerprint (G59):
					// oldFPs above is the STORED value, already folding
					// in a var's own init-override fingerprint when it
					// has one -- comparing it against the bare declared
					// fingerprint here would make the cache key drift
					// out of step with what actually changed.
					newFPs = append(newFPs, ix.ReferenceFingerprint(cur))
				}
			}
			newRef := store.SymbolRef{ID: sr.ID, Role: ref.Role, File: sym.File, Lines: [2]int{sym.StartLine, sym.EndLine}, Fingerprint: sym.Fingerprint, RuleMark: ref.RuleMark}
			if ref.SubStmts != nil {
				// Carry the sub-range forward (re-resolved against
				// wherever the symbol is now) and refresh its own
				// fingerprint -- otherwise acking silently drops back
				// to whole-symbol tracking the first time this symbol
				// drifts, undoing the whole point of linking a
				// sub-range in the first place. Caught only by
				// actually re-checking this path after shipping
				// G1-G5, not by any test written then.
				//
				// G60: the stored position is only trustworthy as-is
				// when its own content still matches, OR nothing in
				// the function shifted since link/ack time
				// (resolveSubStmtsAnchor, the same check checkSymbol
				// applies). Blindly re-fingerprinting whatever now
				// sits at the stale index -- this used to -- is
				// exactly how a harmless statement inserted earlier in
				// the function could permanently mis-anchor the link
				// to an unrelated statement, silently hiding any real
				// later edit at the anchor's TRUE (now-shifted)
				// position forever. When the position can't be
				// trusted at all, newRef.SubStmts is left nil
				// (whole-symbol tracking), the same safe fallback an
				// invalid/out-of-range range already used.
				at := ref.SubStmts
				if fp, err := ix.FingerprintRange(sr.ID, at[0], at[1]); err != nil || fp != ref.SubFingerprint {
					at, _ = resolveSubStmtsAnchor(ix, sr.ID, *ref.SubStmts, ref.SubFingerprint, ref.AnchorStmtTotal)
				}
				if at != nil {
					if fp, err := ix.FingerprintRange(sr.ID, at[0], at[1]); err == nil {
						newRef.SubStmts = at
						newRef.SubFingerprint = fp
						if lines, err := ix.SubRangeLines(sr.ID, at[0], at[1]); err == nil {
							newRef.SubLines = &lines
						}
					}
				}
			}
			if ref.SubField != "" {
				// Same reasoning as SubStmts just above, for the
				// narrower field anchor: carry it forward, re-resolved
				// against wherever the symbol is now, overwriting
				// whatever SubStmts just set (the narrower anchor
				// wins, same priority Fill and checkSymbol use).
				if fp, err := ix.FingerprintField(sr.ID, ref.SubField); err == nil {
					newRef.SubField = ref.SubField
					newRef.SubFingerprint = fp
					if lines, err := ix.FieldLines(sr.ID, ref.SubField); err == nil {
						newRef.SubLines = &lines
					}
				}
			}
			if sym.Kind == codeindex.KindVar {
				// Same reasoning as SubStmts/SubField above, for a
				// var's own init() override: carry it forward,
				// recomputed against wherever the symbol is now.
				if fp, err := ix.FingerprintInitOverrides(sr.ID); err == nil {
					newRef.InitFingerprint = fp
				}
			}
			if newRef.SubStmts != nil && newRef.SubField == "" {
				// Same reasoning as SubStmts above (G55, G66), PURE
				// sub_stmts anchors only (G70 -- see validate.go's own
				// Fill-time capture for why SubField ever ALSO being
				// set excludes this): refresh the whole function's
				// own current set of call statements outside the
				// anchor too, so acking does not immediately read as
				// "something changed outside the anchor" against a
				// fingerprint that was never updated.
				if fp, err := ix.CallStatementsOutsideRange(sr.ID, newRef.SubStmts[0], newRef.SubStmts[1]); err == nil {
					newRef.OutsideCallsFingerprint = fp
				}
			}
			if newRef.SubField != "" {
				// G68: refresh the sibling-override fingerprint too,
				// same reasoning as OutsideCallsFingerprint just
				// above.
				if fp, err := ix.SiblingOverridesOutsideField(sr.ID, newRef.SubField); err == nil {
					newRef.SiblingOverridesFingerprint = fp
				}
			}
			if newRef.SubStmts != nil {
				// G60/G63: refresh the total too, so a future check's
				// own shift- and removal-detection compares against
				// where the function actually stands right now, not a
				// stale count from whenever this was last filled or
				// acked.
				if n, err := ix.TopLevelStatementCount(sr.ID); err == nil {
					newRef.AnchorStmtTotal = n
				}
			}
			if refs, err := referencedSymbolsFor(ix, sr.ID, newRef.SubField, newRef.SubStmts, linkedDirectly); err == nil && len(refs) > 0 {
				// Carry RefFingerprints forward too, recomputed against
				// wherever the symbol is now -- the same reasoning as
				// SubStmts just above: acking means "this is fine now",
				// so the new baseline must reflect what the referenced
				// symbols currently look like, not silently drop back to
				// never tracking them again. Scoped to newRef's own
				// governing anchor (just carried forward above), not
				// always the whole symbol -- the same real field-testing
				// bug Fill's own version of this fixes.
				m := make(map[string]string, len(refs))
				files := make(map[string]string, len(refs))
				for _, r := range refs {
					m[r.ID] = ix.ReferenceFingerprint(r)
					files[r.ID] = r.File
				}
				newRef.RefFingerprints = m
				newRef.RefFiles = files
			}
			newSymbols[i] = newRef
			changes = append(changes, store.FingerprintChange{ID: ref.ID, From: ref.Fingerprint, To: sym.Fingerprint})
		default: // ok
			newSymbols[i] = ref
		}
	}
	if !anyChanged {
		return nil, fmt.Errorf("%s %s %w", slug, reqID, ErrAckNothingChanged)
	}

	reqs, err := st.Requirements(slug, baseline.N)
	if err != nil {
		return nil, err
	}
	var reqText, reqQuote string
	for _, r := range reqs {
		if r.ID == reqID {
			reqText, reqQuote = r.Text, r.Quote
		}
	}
	key := ExplainCacheKey(reqText, reqQuote, strings.Join(oldFPs, ","), strings.Join(newFPs, ","))
	var cachedExp Explanation
	if hit, err := st.ReadCache(filepath.Join("explain", key+".json"), &cachedExp); err != nil {
		return nil, err
	} else if hit && cachedExp.Verdict == Drifted && strings.TrimSpace(note) == "" {
		return nil, ErrAckNoteRequired
	}

	newItems := append([]store.LinkItem{}, items...)
	newItems[idx] = store.LinkItem{Req: item.Req, Status: item.Status, How: item.How, Symbols: newSymbols, RuleMark: item.RuleMark}

	k := len(d.LinkSets) + 1
	t := now.UTC()
	user := gitx.User(st.Root)
	meta := store.LinkSetMeta{K: k, DocVersion: ls.DocVersion, Status: store.LinkApproved, Commit: ls.Commit, CreatedAt: t, ApprovedAt: &t, ApprovedBy: user, By: ls.By}
	if slug == store.PulledDoc {
		saved, err := linkfile.Replace(st, d, newItems)
		if err != nil {
			return nil, err
		}
		meta.K, meta.Notes = ls.K, saved.Notes
	} else {
		if err := st.SaveLinkItems(slug, k, ls.DocVersion, newItems); err != nil {
			return nil, err
		}
		d.LinkSets = append(d.LinkSets, meta)
		if err := st.SaveDoc(d); err != nil {
			return nil, err
		}
	}
	if err := st.AppendDecision(store.Decision{At: t, By: user, Kind: "ack", Doc: slug, Req: reqID, Commit: ls.Commit, Symbols: changes, Note: note}); err != nil {
		return nil, err
	}
	return &meta, nil
}
