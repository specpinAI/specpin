package link

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"specpin.dev/specpin/internal/codeindex"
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
}

// ErrRejected means the agent's link set failed validation every time.
var ErrRejected = errors.New("the agent's links did not pass the checks")

// ErrNoApprovedDoc means the doc has no approved version to link against.
var ErrNoApprovedDoc = errors.New("has no approved version yet")

// ErrNoApprovedLinkSet means --only changed was given but there is no
// approved link set yet to carry anything over from.
var ErrNoApprovedLinkSet = errors.New("has no approved link set yet to compare against")

// Link proposes a link set for slug's baseline requirements and saves
// it, under status "proposed" at commit, if it passes every check. The
// agent gets one retry, with the problems spelled out.
func Link(st *store.Store, slug string, respond Respond, agentName, commit string, opts Options, now time.Time) (*Result, error) {
	return run(st, slug, respond, agentName, commit, opts, now, 2)
}

// Accept saves a link set a person or another tool produced (for
// example the reply to a prompt printed with --print-prompt), with the
// same checks.
func Accept(st *store.Store, slug, reply, by, commit string, opts Options, now time.Time) (*Result, error) {
	// One attempt: there is no agent to ask for a correction.
	return run(st, slug, func(string) (string, error) { return reply, nil }, by, commit, opts, now, 1)
}

// prepared holds everything built before the agent is ever asked
// anything, shared by run and PromptFor.
type prepared struct {
	doc        *store.Doc
	baseline   *store.Version
	ix         *codeindex.Index
	reqsToSend []store.Requirement
	carried    []store.LinkItem
	prevItems  []store.LinkItem
	prompt     string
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

	approvedLS := d.ApprovedLinkSet()
	var prevItems []store.LinkItem
	if approvedLS != nil {
		if prevItems, err = st.LinkItems(slug, approvedLS.K); err != nil {
			return nil, err
		}
	}

	reqsToSend := allReqs
	var carried []store.LinkItem
	if opts.OnlyChanged {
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

	var reqTexts []string
	for _, r := range reqsToSend {
		reqTexts = append(reqTexts, r.Text)
	}
	outline := codeindex.Outline(ix, codeindex.OutlineOptions{Requirements: reqTexts})
	prompt := Prompt(d.Title, reqsToSend, outline, prevItems)

	return &prepared{doc: d, baseline: baseline, ix: ix, reqsToSend: reqsToSend, carried: carried, prevItems: prevItems, prompt: prompt}, nil
}

// PromptFor builds the prompt a Link call would send, without calling an
// agent or saving anything -- for `specpin link --print-prompt`.
func PromptFor(st *store.Store, slug string, opts Options) (string, error) {
	p, err := prepare(st, slug, opts)
	if err != nil {
		return "", err
	}
	return p.prompt, nil
}

func run(st *store.Store, slug string, respond Respond, agentName, commit string, opts Options, now time.Time, attempts int) (*Result, error) {
	p, err := prepare(st, slug, opts)
	if err != nil {
		return nil, err
	}

	res := &Result{DocVersion: p.baseline.N}
	if len(p.reqsToSend) == 0 {
		// Everything needed was carried over; nothing to ask the agent.
		res.Items = p.carried
	} else {
		prompt := p.prompt
		for res.Attempts < attempts {
			res.Attempts++
			reply, err := respond(prompt)
			if err != nil {
				return nil, err
			}
			items, perr := Parse(reply)
			if perr != nil {
				res.Problems = []Problem{{Msg: perr.Error()}}
			} else {
				res.Problems = Validate(items, p.reqsToSend, p.ix)
			}
			if len(res.Problems) == 0 {
				filled, notes := Fill(items, p.ix)
				res.Items = append(append([]store.LinkItem{}, p.carried...), filled...)
				res.Notes = notes
				break
			}
			var fix strings.Builder
			fix.WriteString(p.prompt)
			fix.WriteString("\n\nYour previous reply was rejected for these reasons. Reply again with the complete corrected JSON:\n")
			for _, pr := range res.Problems {
				fix.WriteString("- " + pr.String() + "\n")
			}
			prompt = fix.String()
		}
		if len(res.Problems) > 0 {
			return res, ErrRejected
		}
	}

	k, err := save(st, p.doc, slug, p.baseline.N, res.Items, agentName, commit, now)
	if err != nil {
		return nil, err
	}
	res.K = k
	return res, nil
}

// save writes items as a new or replaced proposed link set, following
// the same at-most-one-unapproved-link-set rule as doc versions: if the
// latest link set is not yet approved, this replaces it in place rather
// than adding another.
func save(st *store.Store, d *store.Doc, slug string, docVersion int, items []store.LinkItem, agentName, commit string, now time.Time) (int, error) {
	k := len(d.LinkSets) + 1
	replacing := false
	if latest := d.LatestLinkSet(); latest != nil && latest.Status != store.LinkApproved {
		k = latest.K
		replacing = true
	}
	if err := st.SaveLinkItems(slug, k, docVersion, items); err != nil {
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
