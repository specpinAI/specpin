package link

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
)

// Respond sends a prompt to an agent and returns its reply.
type Respond func(prompt string) (string, error)

// Options controls a linking run.
type Options struct {
	// Paths restricts the code index and outline to these repo-relative
	// directories (--path, repeatable). Empty means the whole repo.
	Paths []string
	// OnlyChanged relinks only requirements that changed or were added
	// since the approved link set's doc version; every other
	// requirement's link is carried over unchanged, without asking the
	// agent about it at all.
	OnlyChanged bool
	// OnlyReqs, if non-empty, relinks just these requirement IDs,
	// carrying every other requirement's existing link forward
	// unchanged -- used by `specpin relink`. Mutually exclusive with
	// OnlyChanged: relink asks about specific IDs regardless of
	// whether the doc has moved on since they were linked.
	OnlyReqs []string
	// Progress, when set, is called once before each batch is asked
	// about -- a repository large enough to need more than one batch
	// (M7) can mean `specpin link` takes noticeably longer than a
	// single call used to, so the caller has a hook for telling a
	// person something is actually happening. Never called for the
	// zero-batches case (everything carried over).
	Progress func(batchIndex, totalBatches int, reqIDs []string)
}

// Result is what Link or Accept did.
type Result struct {
	K          int
	DocVersion int
	Items      []store.LinkItem
	Problems   []Problem
	Attempts   int
	// Notes are plain-English reports of a non-blocking degradation --
	// today, only a sub-range Fill could not use, falling back to
	// whole-symbol tracking for that one ref rather than failing the
	// whole reply.
	Notes []string
	// FailedReqs lists, in ID order, every requirement whose batch
	// failed validation on every attempt (M7) -- not linked this run,
	// but every other batch's results are still saved. Retry with
	// `specpin link <doc> --only <these IDs>`. Empty when every batch
	// that was asked about succeeded.
	FailedReqs []string
}

// ErrRejected means every batch's agent reply failed validation every
// time, so nothing at all was saved -- a partial run (at least one
// batch succeeded) returns normally instead, with FailedReqs set.
var ErrRejected = errors.New("the agent's links did not pass the checks")

// ErrNoApprovedDoc means the doc has no approved version to link against.
var ErrNoApprovedDoc = errors.New("has no approved version yet")

// ErrNoApprovedLinkSet means --only changed was given but there is no
// approved link set yet to carry anything over from.
var ErrNoApprovedLinkSet = errors.New("has no approved link set yet to compare against")

// Link proposes a link set for slug's baseline requirements and saves
// it, under status "proposed" at commit, if it passes every check.
// Requirements are split into batches (M7), each scoped to just the
// packages relevant to it (docs/decisions/0004-scalable-linking.md);
// each batch is asked independently, with one retry of its own,
// problems spelled out. A batch failing every attempt does not block
// any other batch's results from saving.
func Link(st *store.Store, slug string, respond Respond, agentName, commit string, opts Options, now time.Time) (*Result, error) {
	p, err := prepare(st, slug, opts)
	if err != nil {
		return nil, err
	}
	return runBatches(st, p, slug, respond, agentName, commit, opts, now, 2)
}

// preparedBatch is one batch (link/batch.go) with its own prompt
// already built from a codeindex.Outline scoped to its own packages.
type preparedBatch struct {
	reqs     []store.Requirement
	packages []string
	prompt   string
}

// prepared holds everything built before any agent is ever asked
// anything, shared by Link, Accept and PromptFor.
type prepared struct {
	doc       *store.Doc
	baseline  *store.Version
	ix        *codeindex.Index
	carried   []store.LinkItem
	prevItems []store.LinkItem
	batches   []preparedBatch
}

func prepare(st *store.Store, slug string, opts Options) (*prepared, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	baseline := d.Baseline()
	if baseline == nil {
		return nil, fmt.Errorf("%s %w; run `specpin approve %s` first", slug, ErrNoApprovedDoc, slug)
	}
	allReqs, err := st.Requirements(slug, baseline.N)
	if err != nil {
		return nil, err
	}

	ix, err := codeindex.Build(st.Root, codeindex.Options{Paths: opts.Paths})
	if err != nil {
		return nil, err
	}

	approvedLS, prevItems, err := linkfile.Approved(st, d)
	if err != nil {
		return nil, err
	}

	reqsToSend := allReqs
	var carried []store.LinkItem
	if opts.OnlyChanged && d.Repo != "" && approvedLS != nil {
		reqsToSend, carried, err = changedRules(st, allReqs, prevItems)
		if err != nil {
			return nil, err
		}
	} else if opts.OnlyChanged {
		if approvedLS == nil {
			return nil, fmt.Errorf("%s %w; run `specpin link %s` without --only changed first", slug, ErrNoApprovedLinkSet, slug)
		}
		oldReqs, err := st.Requirements(slug, approvedLS.DocVersion)
		if err != nil {
			return nil, err
		}
		sameIDs := map[string]bool{}
		reqsToSend = nil
		for _, c := range tag.Diff(oldReqs, allReqs) {
			switch c.Kind {
			case "same":
				sameIDs[c.New.ID] = true
			case "changed", "added":
				reqsToSend = append(reqsToSend, *c.New)
			}
			// "removed": dropped -- neither carried nor sent.
		}
		byReq := map[string]store.LinkItem{}
		for _, it := range prevItems {
			byReq[it.Req] = it
		}
		for id := range sameIDs {
			if it, ok := byReq[id]; ok {
				carried = append(carried, it)
			}
		}
	} else if len(opts.OnlyReqs) > 0 {
		if approvedLS == nil {
			return nil, fmt.Errorf("%s %w; run `specpin link %s` first", slug, ErrNoApprovedLinkSet, slug)
		}
		wanted := map[string]bool{}
		for _, id := range opts.OnlyReqs {
			wanted[id] = true
		}
		byReq := map[string]store.LinkItem{}
		for _, it := range prevItems {
			byReq[it.Req] = it
		}
		reqsToSend = nil
		found := map[string]bool{}
		for _, r := range allReqs {
			if wanted[r.ID] {
				found[r.ID] = true
				reqsToSend = append(reqsToSend, r)
			} else if it, ok := byReq[r.ID]; ok {
				carried = append(carried, it)
			}
		}
		for _, id := range opts.OnlyReqs {
			if !found[id] {
				return nil, fmt.Errorf("%s has no requirement %q", slug, id)
			}
		}
	}

	if d.Repo != "" {
		carried = append(carried, orphaned(allReqs, prevItems)...)
	}

	var prepBatches []preparedBatch
	for _, b := range batchRequirements(reqsToSend, ix) {
		var reqTexts []string
		for _, r := range b.reqs {
			reqTexts = append(reqTexts, r.Text)
		}
		outline := codeindex.Outline(ix, codeindex.OutlineOptions{Requirements: reqTexts, Packages: b.packages, Budget: batchBudget(len(b.reqs))})
		prompt := Prompt(d.Title, b.reqs, outline, prevItems)
		prepBatches = append(prepBatches, preparedBatch{reqs: b.reqs, packages: b.packages, prompt: prompt})
	}

	return &prepared{doc: d, baseline: baseline, ix: ix, carried: carried, prevItems: prevItems, batches: prepBatches}, nil
}

// PromptFor builds the prompt(s) a Link call would send, without
// calling an agent or saving anything -- for `specpin link
// --print-prompt`. Exactly one batch (every repository this project
// tested before gin) returns that one prompt, unchanged in shape from
// before M7. More than one batch prints all of them in sequence, each
// labeled with its position, requirement IDs and scoped packages, so
// a person without an agent CLI signed in can answer every batch in
// one sitting and submit one combined reply (--from) covering all of
// them, exactly as if there had been only one call.
func PromptFor(st *store.Store, slug string, opts Options) (string, error) {
	p, err := prepare(st, slug, opts)
	if err != nil {
		return "", err
	}
	if len(p.batches) == 0 {
		return "", errors.New("nothing to link -- every requirement was carried over unchanged")
	}
	if len(p.batches) == 1 {
		return p.batches[0].prompt, nil
	}
	var out strings.Builder
	for i, b := range p.batches {
		pkgs := "unscoped -- shown the full repository outline"
		if len(b.packages) > 0 {
			pkgs = strings.Join(b.packages, ", ")
		}
		fmt.Fprintf(&out, "=== Batch %d of %d -- %s -- packages: %s ===\n\n", i+1, len(p.batches), strings.Join(reqIDs(b.reqs), ", "), pkgs)
		out.WriteString(b.prompt)
		out.WriteString("\n\n")
	}
	return out.String(), nil
}

// runBatches asks each of p's batches independently, up to attempts
// tries each, merging every batch's results into one saved link set.
// A batch that fails every attempt contributes nothing for its own
// requirements -- reported in Result.FailedReqs -- without blocking
// any other batch's results from being proposed.
func runBatches(st *store.Store, p *prepared, slug string, respond Respond, agentName, commit string, opts Options, now time.Time, attempts int) (*Result, error) {
	res := &Result{DocVersion: p.baseline.N}
	if len(p.batches) == 0 {
		// Everything needed was carried over; nothing to ask the agent.
		res.Items = p.carried
		k, err := save(st, p.doc, slug, p.baseline.N, res.Items, nil, agentName, commit, now)
		if err != nil {
			return nil, err
		}
		res.K = k
		return res, nil
	}

	var allItems []store.LinkItem
	var allNotes []string
	var failed []string
	for i, b := range p.batches {
		if opts.Progress != nil {
			opts.Progress(i+1, len(p.batches), reqIDs(b.reqs))
		}
		prompt := b.prompt
		var batchProblems []Problem
		ok := false
		for tries := 0; tries < attempts; tries++ {
			res.Attempts++
			reply, err := respond(prompt)
			if err != nil {
				return nil, err
			}
			items, perr := Parse(reply)
			if perr != nil {
				batchProblems = []Problem{{Msg: perr.Error()}}
			} else {
				batchProblems = Validate(items, b.reqs, p.ix)
			}
			if len(batchProblems) == 0 {
				filled, notes := Fill(items, b.reqs, p.ix)
				stamp(filled, b.reqs, commit)
				allItems = append(allItems, filled...)
				allNotes = append(allNotes, notes...)
				ok = true
				break
			}
			var fix strings.Builder
			fix.WriteString(b.prompt)
			fix.WriteString("\n\nYour previous reply was rejected for these reasons. Reply again with the complete corrected JSON:\n")
			for _, pr := range batchProblems {
				fix.WriteString("- " + pr.String() + "\n")
			}
			prompt = fix.String()
		}
		if !ok {
			res.Problems = append(res.Problems, batchProblems...)
			failed = append(failed, reqIDs(b.reqs)...)
		}
	}

	res.Notes = allNotes
	sort.Strings(failed)
	res.FailedReqs = failed
	res.Items = append(append([]store.LinkItem{}, p.carried...), allItems...)

	if len(allItems) == 0 {
		// Every batch failed every attempt -- nothing new to save,
		// exactly like before M7's batching existed.
		return res, ErrRejected
	}

	k, err := save(st, p.doc, slug, p.baseline.N, res.Items, allItems, agentName, commit, now)
	if err != nil {
		return nil, err
	}
	res.K = k
	return res, nil
}

// reqIDs returns reqs' own IDs, in their given order.
func reqIDs(reqs []store.Requirement) []string {
	ids := make([]string, len(reqs))
	for i, r := range reqs {
		ids[i] = r.ID
	}
	return ids
}

// save writes items as a new or replaced proposed link set, following
// the same at-most-one-unapproved-link-set rule as doc versions: if the
// latest link set is not yet approved, this replaces it in place rather
// than adding another. asked is the items that aren't just carried over.
func save(st *store.Store, d *store.Doc, slug string, docVersion int, items, asked []store.LinkItem, agentName, commit string, now time.Time) (int, error) {
	k := len(d.LinkSets) + 1
	replacing := false
	if latest := d.LatestLinkSet(); latest != nil && latest.Status != store.LinkApproved {
		k = latest.K
		replacing = true
	}
	if d.Repo != "" {
		ids := make([]string, len(asked))
		for i, it := range asked {
			ids[i] = it.Req
		}
		if err := st.SaveProposal(slug, k, docVersion, items, ids); err != nil {
			return 0, err
		}
	} else if err := st.SaveLinkItems(slug, k, docVersion, items); err != nil {
		return 0, err
	}
	meta := store.LinkSetMeta{K: k, DocVersion: docVersion, Status: store.LinkProposed, Commit: commit, CreatedAt: now.UTC(), By: agentName}
	if replacing {
		d.LinkSets[len(d.LinkSets)-1] = meta
	} else {
		d.LinkSets = append(d.LinkSets, meta)
	}
	return k, st.SaveDoc(d)
}
