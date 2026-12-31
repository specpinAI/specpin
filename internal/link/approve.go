package link

import (
	"errors"
	"fmt"
	"time"

	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/tag"
)

// ErrDirty means the work tree has uncommitted changes, so the commit
// being recorded does not actually reflect what's on disk -- the same
// rule tag.Approve applies to a doc version (H5).
var ErrDirty = errors.New("you have uncommitted changes, so the code is not at any commit yet. Commit or stash them, or pass --dirty to approve anyway")

// ApproveLinks approves the latest proposed link set, refusing on a
// dirty work tree unless allowDirty is set. Records approve_links in
// the decision log.
func ApproveLinks(st *store.Store, slug string, allowDirty bool, now time.Time) (*store.LinkSetMeta, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	ls := d.LatestLinkSet()
	switch {
	case ls == nil:
		return nil, fmt.Errorf("%s has no proposed link set yet; run `specpin link %s` first", slug, slug)
	case ls.Status == store.LinkApproved:
		return nil, fmt.Errorf("%s's link set l%d is already approved", slug, ls.K)
	}
	dirty, err := gitx.Dirty(st.Root)
	if err != nil {
		return nil, err
	}
	if dirty && !allowDirty {
		return nil, ErrDirty
	}
	t := now.UTC()
	user := gitx.User(st.Root)
	if d.Repo != "" {
		saved, err := approvePulled(st, d, ls)
		if err != nil {
			return nil, err
		}
		done := *ls
		done.Notes, ls = saved.Notes, &done
	}
	ls.Status, ls.ApprovedAt, ls.ApprovedBy = store.LinkApproved, &t, user
	if d.Repo == "" {
		if err := st.SaveDoc(d); err != nil {
			return nil, err
		}
	}
	if err := st.AppendDecision(store.Decision{At: t, By: user, Kind: "approve_links", Doc: slug}); err != nil {
		return nil, err
	}
	return ls, nil
}

// RelinkNeed is one requirement that needs `specpin link <doc> --only
// changed` before its link set can be trusted again: Kind is
// "changed" or "added", the same two kinds tag.Diff reports.
type RelinkNeed struct {
	ID   string
	Kind string
}

// StaleRequirements returns the baseline requirements that changed or
// were newly added since the doc's approved link set was made.
// Returns nil if there is no approved link set, or if nothing has
// changed against it.
func StaleRequirements(st *store.Store, slug string) ([]RelinkNeed, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	baseline := d.Baseline()
	approvedLS := d.ApprovedLinkSet()
	if baseline == nil || approvedLS == nil || baseline.N == approvedLS.DocVersion {
		return nil, nil
	}
	oldReqs, err := st.Requirements(slug, approvedLS.DocVersion)
	if err != nil {
		return nil, err
	}
	curReqs, err := st.Requirements(slug, baseline.N)
	if err != nil {
		return nil, err
	}
	var stale []RelinkNeed
	for _, c := range tag.Diff(oldReqs, curReqs) {
		if c.Kind == "changed" || c.Kind == "added" {
			stale = append(stale, RelinkNeed{ID: c.New.ID, Kind: c.Kind})
		}
	}
	return stale, nil
}
