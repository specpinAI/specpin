// Package tag turns an imported doc into numbered requirements.
//
// The agent proposes; this package decides. Every reply is checked by plain
// code (quotes must exist in the doc, IDs must follow the rules, unchanged
// requirements must keep their IDs), so a careless or confused agent can
// waste a retry but can never write a bad baseline.
package tag

import (
	_ "embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
)

//go:embed prompt.md
var promptTemplate string

// Prompt builds the instructions sent to the agent.
func Prompt(title, kind, source string, prev []store.Requirement, ever map[string]bool) string {
	var st strings.Builder
	if len(prev) > 0 {
		st.WriteString("\nKeeping IDs stable matters more than anything else here. This document has an approved earlier version with the requirements below.\n")
		st.WriteString("- If a requirement below is still in the document, even reworded or with a new number, keep its ID.\n")
		st.WriteString("- If it is gone, leave it out. Never give its ID to something else.\n")
		st.WriteString("- New requirements take the next free number for their prefix: ")
		next := NextFree(ever)
		var parts []string
		for _, p := range []string{"O", "FR", "NFR", "LIM", "NG"} {
			parts = append(parts, fmt.Sprintf("%s-%d", p, next[p]))
		}
		st.WriteString(strings.Join(parts, ", ") + ".\n\nApproved requirements:\n")
		for _, r := range prev {
			fmt.Fprintf(&st, "- %s (%s): %s | quote: %q\n", r.ID, r.Kind, r.Text, r.Quote)
		}
	} else {
		st.WriteString("6. Number each prefix from 1, in the order the requirements appear.\n")
	}
	// The markers fence the document; make sure the document cannot close them.
	safe := strings.ReplaceAll(source, "SOURCE>>>", "SOURCE> > >")
	return strings.NewReplacer(
		"{{STABILITY}}", st.String(),
		"{{TITLE}}", title,
		"{{KIND}}", kind,
		"{{SOURCE}}", safe,
	).Replace(promptTemplate)
}

// Respond sends a prompt to an agent and returns its reply.
type Respond func(prompt string) (string, error)

// Result is what Tag did.
type Result struct {
	Version  int
	Reqs     []store.Requirement
	Changes  []Change // against the baseline; nil when there is none
	Problems []Problem
	Suspects []store.Suspect // removed/added pairs that look like a renumber
	Attempts int
}

// ErrRejected means the agent's requirements failed validation every time.
var ErrRejected = errors.New("the agent's requirements did not pass the checks")

// Tag proposes requirements for the latest version of a doc and saves them
// as "tagged" if they pass every check. The agent gets one retry, with the
// problems spelled out.
func Tag(st *store.Store, slug string, respond Respond, agentName string, now time.Time) (*Result, error) {
	return tag(st, slug, respond, agentName, now, 2)
}

func tag(st *store.Store, slug string, respond Respond, agentName string, now time.Time, attempts int) (*Result, error) {
	if st.Connected() {
		return nil, store.ErrApprovedOnDashboard
	}
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	v := d.Latest()
	if v == nil {
		return nil, fmt.Errorf("%s has no versions; import a file first", slug)
	}
	if v.Status == store.Approved {
		return nil, fmt.Errorf("%s v%d is already approved; import a new version to tag again", slug, v.N)
	}
	src, err := st.Source(v.Source)
	if err != nil {
		return nil, err
	}
	var prev []store.Requirement
	if b := d.Baseline(); b != nil {
		if prev, err = st.Requirements(slug, b.N); err != nil {
			return nil, err
		}
	}
	ever := st.IDsEverUsed(d, v.N)
	base := Prompt(d.Title, d.Kind, string(src), prev, ever)

	res := &Result{Version: v.N}
	prompt := base
	for res.Attempts < attempts {
		res.Attempts++
		reply, err := respond(prompt)
		if err != nil {
			return nil, err
		}
		reqs, perr := Parse(reply)
		if perr != nil {
			res.Problems = []Problem{{Msg: perr.Error()}}
		} else {
			res.Problems = Validate(reqs, string(src), prev, ever)
		}
		if len(res.Problems) > 0 {
			var fix strings.Builder
			fix.WriteString(base)
			fix.WriteString("\n\nYour previous reply was rejected for these reasons. Reply again with the complete corrected JSON:\n")
			for _, p := range res.Problems {
				fix.WriteString("- " + p.String() + "\n")
			}
			prompt = fix.String()
			continue
		}

		sorted := sortReqs(reqs)
		var suspects []store.Suspect
		if prev != nil {
			suspects = SuspectRenumbers(prev, sorted)
		}
		if len(suspects) > 0 && res.Attempts < attempts {
			// Not a hard error: give the agent one chance to confirm or
			// fix it before accepting the tagging with suspects noted.
			prompt = suspectPrompt(base, suspects)
			continue
		}
		res.Reqs, res.Suspects = sorted, suspects
		break
	}
	if len(res.Problems) > 0 {
		return res, ErrRejected
	}
	if err := st.SaveRequirements(slug, v.N, res.Reqs, res.Suspects); err != nil {
		return nil, err
	}
	t := now.UTC()
	v.Status, v.TaggedAt, v.TaggedBy = store.Tagged, &t, agentName
	if err := st.SaveDoc(d); err != nil {
		return nil, err
	}
	if prev != nil {
		res.Changes = Diff(prev, res.Reqs)
	}
	return res, nil
}

// Accept saves requirements a person or another tool produced (for example
// the reply to a prompt printed with --print-prompt), with the same checks.
func Accept(st *store.Store, slug, reply, by string, now time.Time) (*Result, error) {
	// One attempt: there is no agent to ask for a correction.
	return tag(st, slug, func(string) (string, error) { return reply, nil }, by, now, 1)
}

func suspectPrompt(base string, suspects []store.Suspect) string {
	var b strings.Builder
	b.WriteString(base)
	b.WriteString("\n\nCheck these before replying again. If a requirement is really the same as before, just reworded, keep its old ID instead of giving it a new one:\n")
	for _, s := range suspects {
		fmt.Fprintf(&b, "- %s and %s look like the same requirement; if they are, keep %s\n", s.Old, s.New, s.Old)
	}
	return b.String()
}

func sortReqs(reqs []store.Requirement) []store.Requirement {
	order := map[string]int{"O": 0, "FR": 1, "NFR": 2, "LIM": 3, "NG": 4}
	out := append([]store.Requirement(nil), reqs...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, ni := split(out[i].ID)
		pj, nj := split(out[j].ID)
		if order[pi] != order[pj] {
			return order[pi] < order[pj]
		}
		return ni < nj
	})
	return out
}

func split(id string) (string, int) {
	m := idRe.FindStringSubmatch(id)
	if m == nil {
		return "", 0
	}
	n := 0
	fmt.Sscan(m[2], &n)
	return m[1], n
}

// ErrDirty means the work tree has uncommitted changes, so the commit
// being recorded does not actually reflect what's on disk.
var ErrDirty = errors.New("you have uncommitted changes, so the code is not at any commit yet. Commit or stash them, or pass --dirty to approve anyway")

// Approve makes the latest tagged version the baseline and records the
// commit the code is at. It refuses if tagging left suspected renumbers
// unresolved (unless acceptRenumbers is true) or if the work tree has
// uncommitted changes (unless allowDirty is true, in which case the
// version is recorded as dirty).
func Approve(st *store.Store, slug, commit string, acceptRenumbers, allowDirty bool, now time.Time) (*store.Version, error) {
	if st.Connected() {
		return nil, store.ErrApprovedOnDashboard
	}
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	v := d.Latest()
	switch {
	case v == nil:
		return nil, fmt.Errorf("%s has no versions", slug)
	case v.Status == store.Approved:
		return nil, fmt.Errorf("%s v%d is already approved", slug, v.N)
	case v.Status != store.Tagged:
		return nil, fmt.Errorf("%s v%d has no requirements yet; run `specpin tag %s` first", slug, v.N, slug)
	}
	dirty, err := gitx.Dirty(st.Root)
	if err != nil {
		return nil, err
	}
	if dirty && !allowDirty {
		return nil, ErrDirty
	}
	if !acceptRenumbers {
		suspects, err := st.Suspects(slug, v.N)
		if err != nil {
			return nil, err
		}
		if len(suspects) > 0 {
			var names []string
			for _, s := range suspects {
				names = append(names, fmt.Sprintf("%s and %s", s.Old, s.New))
			}
			return nil, fmt.Errorf("these look like the same requirement, renumbered: %s. If that's right, run `specpin approve %s --accept-renumbers`; otherwise re-tag keeping the old IDs", strings.Join(names, "; "), slug)
		}
	}
	t := now.UTC()
	v.Status, v.ApprovedAt, v.ApprovedBy, v.BaselineCommit, v.Dirty = store.Approved, &t, gitx.User(st.Root), commit, dirty
	return v, st.SaveDoc(d)
}
