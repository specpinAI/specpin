package drift

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
)

// MaxExplainParallel is the most concurrent agent calls ExplainReport
// will ever make, regardless of what parallel is passed (D10).
const MaxExplainParallel = 4

// maxContextBlocks is the most unchanged "connective tissue" reference
// blocks buildExplainInput will ever add to one explanation's prompt
// (G56) -- a small number on purpose: context is there to make the
// actual change comprehensible, not to exhaustively document every
// known, unchanged reference a linked symbol happens to have.
const maxContextBlocks = 3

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
		ls, all, err := linkfile.Approved(st, d)
		if err != nil {
			return err
		}
		items := byReq(all)
		// linkedDirectly is every symbol any requirement in this doc's
		// approved link set directly implements -- the same bridge-
		// exclusion set link.Fill/drift.Ack build, so explain's own
		// "newly referenced" diff (G28) stays consistent with what
		// RefFingerprints actually tracks: a bridge excluded there
		// must not look "newly referenced" here just because it was
		// deliberately left out, not genuinely new.
		linkedDirectly := map[string]bool{}
		for _, it := range items {
			for _, s := range it.Symbols {
				if s.Role == store.Implements {
					linkedDirectly[s.ID] = true
				}
			}
		}
		oldIxs := map[string]map[string]*codeindex.Index{} // requirement -> linked symbol -> the code it was approved against
		var oldCodeUnavailable string
		if ls != nil && ls.Commit != "" {
			olds := &oldCode{root: root, bases: baseCommits(root, "HEAD", ls, all)}
			for _, r := range dr.Requirements {
				if r.State != ReqChanged {
					continue
				}
				bySymbol := map[string]*codeindex.Index{}
				for _, s := range items[r.ID].Symbols {
					oldIx, err := olds.at(r.ID, s.ID)
					if errors.Is(err, errNoOldCode) {
						// A shallow checkout, or a rewritten baseline:
						// the same degrade path as "no commit recorded
						// at all" below, with a more specific reason.
						oldCodeUnavailable = "the approved commit is not in this repository's history (a shallow checkout?); fetch more history to see an explanation"
						bySymbol = nil
						break
					}
					if err != nil {
						return err
					}
					bySymbol[s.ID] = oldIx
				}
				oldIxs[r.ID] = bySymbol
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
				if req.State == ReqMoved {
					// checkSymbol only ever reports `moved` when the
					// current body's own fingerprint already matches
					// the ref's own baseline one exactly (G37's rename-
					// behind-a-wrapper, or a pure rename via a
					// disappeared ID) -- old and new are, by
					// construction, byte-for-byte the same code. There
					// is nothing left to ask an agent: the answer is
					// already known, so this never calls respond, never
					// touches the cache, and never fires progress (G51
					// -- a real field-testing find: a renamed symbol
					// with no wrapper still cost one explain call with
					// identical old and new bodies on every verify
					// --explain run).
					req.Explanation = &Explanation{Verdict: StillMatches, Why: "The code moved (renamed, or behind a thin wrapper) with an identical body; nothing changed to judge.", By: agentName}
					return
				}
				if progress != nil {
					progress(dr.Doc, req.ID)
				}
				old := oldIxs[req.ID]
				if old == nil {
					why := "There is no commit to compare the old code against."
					if oldCodeUnavailable != "" {
						why = oldCodeUnavailable
					}
					req.Explanation = &Explanation{Verdict: Unsure, Why: why, By: agentName}
					return
				}
				in, oldFP, newFP := buildExplainInput(*req, items[req.ID], func(symbol string) *codeindex.Index { return old[symbol] }, ix, linkedDirectly)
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

// buildExplainInput gathers everything Explain needs for req from the
// link item's originally-linked symbols (old code, via old, which gives the
// index each symbol was approved against) and
// req's current symbols (new code, via ix), plus a fingerprint summary
// of each side for the cache key.
func buildExplainInput(req ReqReport, item store.LinkItem, old func(symbol string) *codeindex.Index, ix *codeindex.Index, linkedDirectly map[string]bool) (in ExplainInput, oldFingerprints, newFingerprints string) {
	var oldParts, newParts, idents, oldFPs, newFPs, subjects []string
	refsByID := map[string]store.SymbolRef{}
	for _, ref := range item.Symbols {
		refsByID[ref.ID] = ref
	}
	// contextShown/contextOmitted cap maxContextBlocks (G56): an
	// unchanged "connective tissue" reference is only real context, not
	// bounded in count by anything else here, and a symbol with a long
	// reference chain could otherwise grow the prompt without limit --
	// a real field-testing find (gin round 7). Scoped to the whole call,
	// not per-symbol, since the growth is across req.Symbols as a
	// whole.
	contextShown := 0
	contextOmitted := 0
	// seenCommits dedupes subjects by SHA, not by text: two linked
	// symbols changed in the very same commit otherwise contributed
	// the identical subject line twice (a real field-testing find --
	// one commit touching two linked functions showed its own message
	// to the agent twice). Keyed by SHA, not subject text, so two
	// genuinely different commits that happen to share a message are
	// never wrongly merged into one.
	seenCommits := map[string]bool{}
	for _, ref := range item.Symbols {
		oldIx := old(ref.ID)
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
		// Fold in the override text too (a later field reassignment,
		// or a same-package init() override) -- without this, the
		// anchored lines above are byte-identical to the new side's
		// even when the override is what actually drifted, since
		// FingerprintField/Range/InitOverrides hash it in but neither
		// SubLines nor Source ever point at it.
		switch {
		case ref.SubField != "":
			if s, err := oldIx.FieldOverrideSource(ref.ID, ref.SubField); err == nil && s != "" {
				oldParts = append(oldParts, labelOverride(ref.ID, s))
			}
		case ref.SubStmts != nil:
			if s, err := oldIx.RangeOverrideSource(ref.ID, ref.SubStmts[0], ref.SubStmts[1]); err == nil && s != "" {
				oldParts = append(oldParts, labelOverride(ref.ID, s))
			}
		}
		if oldSym, ok := oldIx.Lookup(ref.ID); ok && oldSym.Kind == codeindex.KindVar {
			if s, err := oldIx.InitOverrideSource(ref.ID); err == nil && s != "" {
				oldParts = append(oldParts, labelOverride(ref.ID, s))
			}
		}
		includeValueTypeMethods(oldIx, ref.ID, &oldParts, &idents)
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
		origRef, hasOrigRef := refsByID[sr.ID]
		if sym, ok := ix.Lookup(sr.ID); ok {
			newFPs = append(newFPs, sym.Fingerprint)
			if sr.SubLines != nil {
				if src, err := ix.SourceLines(sr.File, sr.SubLines[0], sr.SubLines[1]); err == nil {
					newParts = append(newParts, src)
				}
			} else if src, err := ix.Source(sr.ID); err == nil {
				newParts = append(newParts, src)
			}
			// The new side of the same override folding done above
			// for the old side.
			if hasOrigRef {
				switch {
				case origRef.SubField != "":
					if s, err := ix.FieldOverrideSource(sr.ID, origRef.SubField); err == nil && s != "" {
						newParts = append(newParts, labelOverride(sr.ID, s))
					}
				case origRef.SubStmts != nil:
					if s, err := ix.RangeOverrideSource(sr.ID, origRef.SubStmts[0], origRef.SubStmts[1]); err == nil && s != "" {
						newParts = append(newParts, labelOverride(sr.ID, s))
					}
				}
			}
			if sym.Kind == codeindex.KindVar {
				if s, err := ix.InitOverrideSource(sr.ID); err == nil && s != "" {
					newParts = append(newParts, labelOverride(sr.ID, s))
				}
			}
			includeValueTypeMethods(ix, sr.ID, &newParts, &idents)
		}
		if !hasOrigRef {
			continue
		}
		// When this symbol's own text is unchanged and what actually
		// drifted is a package-level reference, include that
		// referenced symbol's own old/new code and fingerprints too --
		// otherwise the agent would see identical old/new code for sr
		// itself, and two different reference-only changes would share
		// an explain cache key (oldFPs/newFPs below unchanged between
		// them), returning a stale cached explanation for the second.
		// renderedRefIDs tracks which ones, so the loop below (every
		// OTHER reference sr's own current text makes reachable) knows
		// which are already fully shown here and must not repeat them.
		oldIx := old(origRef.ID)
		renderedRefIDs := map[string]bool{}
		for _, refID := range sr.ChangedRefs {
			renderedRefIDs[refID] = true
			oldFPs = append(oldFPs, origRef.RefFingerprints[refID])
			if src, err := oldIx.Source(refID); err == nil {
				oldParts = append(oldParts, labelChangedRef(refID, src))
			}
			if oldSym, ok := oldIx.Lookup(refID); ok && oldSym.Kind == codeindex.KindVar {
				// G59: what actually changed may be refID's own init()
				// override, not its declaration shown just above (byte-
				// identical on both sides in that case) -- without this,
				// the agent sees no difference at all between OldCode and
				// NewCode for the one thing that actually drifted.
				if s, err := oldIx.InitOverrideSource(refID); err == nil && s != "" {
					oldParts = append(oldParts, labelOverride(refID, s))
				}
			}
			if cur, ok := ix.Lookup(refID); ok {
				// ReferenceFingerprint, not cur.Fingerprint (G59): oldFP
				// above is the STORED value, already folding in a var's
				// own init-override fingerprint when it has one.
				newFPs = append(newFPs, ix.ReferenceFingerprint(cur))
				if src, err := ix.Source(refID); err == nil {
					newParts = append(newParts, labelChangedRef(refID, src))
				}
				if cur.Kind == codeindex.KindVar {
					if s, err := ix.InitOverrideSource(refID); err == nil && s != "" {
						newParts = append(newParts, labelOverride(refID, s))
					}
				}
			}
			idents = append(idents, symbolBareName(refID))
			includeValueTypeMethods(oldIx, refID, &oldParts, &idents)
			includeValueTypeMethods(ix, refID, &newParts, &idents)
		}
		// A reference sr's own edited text added -- a new callee, a
		// const first used here since baseline -- was never in
		// RefFingerprints at link/ack time, so ChangedRefs above never
		// names it (it compares against that same recorded set) even
		// though sr's own fingerprint mismatch already makes this
		// symbol report changed. Without this, the agent sees the new
		// call site's bare name in sr's own new text but never the
		// callee's own body or the const's own value, exactly the gap
		// a field-testing round found ("explain can't see what verify
		// catches").
		if cur, err := referencedSymbolsFor(ix, sr.ID, origRef.SubField, origRef.SubStmts, linkedDirectly); err == nil {
			for _, c := range cur {
				if c.ID == sr.ID || renderedRefIDs[c.ID] || c.IsTest {
					// A _test.go symbol is never real production
					// behavior -- a real field-testing find (gin
					// round 7): a table-driven test helper reachable
					// from a linked symbol showed up as "context" or
					// "a newly referenced symbol," noise an agent has
					// no use judging drift against.
					continue
				}
				if _, known := origRef.RefFingerprints[c.ID]; known {
					// Known at link/ack time but not itself in
					// ChangedRefs: unchanged text. Only real context
					// for the call chain if it actually sits ON that
					// chain -- it itself directly references
					// something that changed (onPathToChange) -- a
					// real field-testing find (gin round 7): showing
					// EVERY known-but-unchanged reference, not just
					// the ones connecting sr to the actual change,
					// grew the prompt without bound on a symbol with
					// many unrelated references. The two-step-chain
					// case this still must catch (H2b/G47, the middle
					// function silently dropped) is exactly what
					// onPathToChange keeps.
					if !onPathToChange(ix, c.ID, renderedRefIDs) {
						continue
					}
					if contextShown >= maxContextBlocks {
						contextOmitted++
						continue
					}
					contextShown++
					if src, err := ix.Source(c.ID); err == nil {
						newParts = append(newParts, labelContext(c.ID, src))
					}
					idents = append(idents, symbolBareName(c.ID))
					continue
				}
				newFPs = append(newFPs, c.Fingerprint)
				if src, err := ix.Source(c.ID); err == nil {
					newParts = append(newParts, labelNewReference(c.ID, src))
				}
				idents = append(idents, symbolBareName(c.ID))
				includeValueTypeMethods(ix, c.ID, &newParts, &idents)
			}
		}
	}
	if contextOmitted > 0 {
		// Noted, not silently dropped (G56) -- a person reading the
		// agent's own explanation should be able to tell the context
		// shown was capped, not exhaustive.
		newParts = append(newParts, fmt.Sprintf("// (%d further unchanged reference(s) omitted for brevity)", contextOmitted))
	}
	// A symbol whose own current value is a composite literal
	// constructing the same type as another already-included symbol
	// (includeValueTypeMethods, called independently once per such
	// symbol) adds that type's own methods again -- a real
	// field-testing miss (X4/G47): the same method's source shown
	// twice to the agent, with nothing connecting the two copies.
	// Deduped by exact text, not by ID, since several different
	// append sites above never tracked which symbol produced which
	// part; two genuinely different symbols that happen to share
	// identical source text is the same false-positive-over-false-
	// negative tradeoff this project already accepts elsewhere
	// (fingerprinting, G26's own duplicate-ID case).
	oldParts = dedupeStrings(oldParts)
	newParts = dedupeStrings(newParts)
	idents = dedupeStrings(idents)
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

// onPathToChange reports whether candidateID sits between a linked
// symbol and something that actually changed: it is itself unchanged
// (the caller already knows this), but one of its own direct
// references is in changed -- the exact "middle function in a
// two-step call chain" shape H2b/G47 found necessary to keep, without
// also keeping every OTHER unchanged reference that leads nowhere
// (G56). A lookup failure reads as "not on the path," never as "show
// it anyway" -- the false-positive-over-false-negative tradeoff this
// project takes everywhere else: dropping real but unprovable context
// is far cheaper than growing the prompt without bound.
func onPathToChange(ix *codeindex.Index, candidateID string, changed map[string]bool) bool {
	direct, err := ix.DirectReferences(candidateID)
	if err != nil {
		return false
	}
	for _, d := range direct {
		if changed[d.ID] {
			return true
		}
	}
	return false
}

// includeValueTypeMethods appends, to parts and idents, the source of
// every method on the named type id's own current value constructs
// (codeindex.Index.ValueTypeMethods) -- a no-op for anything that
// isn't a var, or whose value isn't a composite literal with an
// explicit named type. Showing only an interface-typed var's own
// one-line construction ("JSON = laxJSONBinding{}") names a type
// without showing any of its behavior, the real reason a real
// field-testing round's swapped-implementation case stayed "unsure":
// the agent could see WHAT changed but not what the new implementation
// actually does.
func includeValueTypeMethods(ix *codeindex.Index, id string, parts, idents *[]string) {
	sym, ok := ix.Lookup(id)
	if !ok || sym.Kind != codeindex.KindVar {
		return
	}
	methods, err := ix.ValueTypeMethods(id)
	if err != nil {
		return
	}
	for _, m := range methods {
		if src, err := ix.Source(m.ID); err == nil {
			*parts = append(*parts, src)
			*idents = append(*idents, symbolBareName(m.ID))
		}
	}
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

// labelOverride prefixes src (a bare "x.field = value" statement, not
// a whole function/method body) with id -- a real field-testing find
// (X17/G47): an override statement, unlike a full function body
// (self-describing via its own "func ..." line), is just a single
// floating line with nothing around it naming which symbol it
// belongs to.
func labelOverride(id, src string) string {
	return fmt.Sprintf("// %s (overridden elsewhere in the same function):\n%s", id, src)
}

// labelContext prefixes src (a whole, unchanged function/method body
// shown only as call-chain context, never itself flagged as changed)
// with id and a short note explaining why it is here at all -- the
// report's own "show the call path" ask (G47), for the one case where
// an unchanged symbol is deliberately included anyway.
func labelContext(id, src string) string {
	return fmt.Sprintf("// %s (unchanged, shown for context -- part of the call chain):\n%s", id, src)
}

// labelChangedRef prefixes src (a referenced symbol's own full body,
// shown because it is itself what actually drifted) with id -- a real
// field-testing find (G51): the linked symbol's own narrowed text can
// already mention this same name as a plain call site (gin's own
// redirectTrailingSlash, narrowed to its one redirectRequest(c)
// statement), so the SAME identifier appearing a second time, as the
// changed callee's own full definition, read as confusing duplicate
// clutter rather than two deliberately different, both-needed views
// of the same reference.
func labelChangedRef(id, src string) string {
	return fmt.Sprintf("// %s (this is the reference that actually changed):\n%s", id, src)
}

// labelNewReference prefixes src (a reference sr's own edited text
// made reachable since link/ack time -- a new callee, a const first
// used here) with id, the same reasoning as labelChangedRef: without
// a label, a name already mentioned in sr's own new text as a plain
// call site reads as an unexplained repeat once its own full body is
// shown too.
func labelNewReference(id, src string) string {
	return fmt.Sprintf("// %s (a newly referenced symbol since this was last linked):\n%s", id, src)
}

// dedupeStrings returns ss with every exact repeat of an earlier
// entry removed, order preserved -- several independent append sites
// in buildExplainInput can discover and add the same symbol's source
// (or the same bare identifier) more than once (X4/G47: two linked
// symbols whose values construct the same type each triggered their
// own call to includeValueTypeMethods, showing that type's methods
// twice with nothing connecting the copies).
func dedupeStrings(ss []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range ss {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
