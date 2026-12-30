package store

import (
	"errors"
	"os"
	"path/filepath"

	"specpin.dev/specpin/internal/projectfile"
)

// PulledDoc is the one doc a connected repo has: the rules approved on the
// dashboard, kept up to date by `specpin pull`. Being a doc like any other
// is what lets linking, verify, ack, export and the local UI work on pulled
// rules without knowing where they came from.
const PulledDoc = "project-rules"

// ErrNoRules means the repo has a specpin.yaml, but its rules were never
// pulled into this copy.
var ErrNoRules = errors.New("this repo is connected but has no rules yet. Run specpin pull")

// ErrApprovedOnDashboard is the answer to anything that would write or
// approve rules locally in a connected repo.
var ErrApprovedOnDashboard = errors.New("Rules for this repo are approved on the dashboard.")

// Link states. A changed rule's links need a person's recheck, and a retired
// rule's links are orphaned. Neither is drift, and neither is passing.
const (
	LinkCurrent      = "current"
	LinkNeedsRecheck = "needs_recheck"
	LinkOrphaned     = "orphaned"
)

// RuleMark ties a link to the pulled rule it was made against. It is empty in
// a repo that isn't connected.
type RuleMark struct {
	// RuleVersion and RuleTextHash are the rule as it was when the link was
	// made or last rechecked. 0 and "" mean unknown: the link is older than
	// the connection.
	RuleVersion  int    `json:"rule_version,omitempty"`
	RuleTextHash string `json:"rule_text_hash,omitempty"`
	State        string `json:"state,omitempty"` // "" reads as LinkCurrent
}

// At returns the store kept in root, whether or not it exists yet.
func At(root string) *Store {
	return &Store{Root: root, Dir: filepath.Join(root, DirName)}
}

// Connected reports whether the repo gets its rules from a SpecPin project.
// The committed specpin.yaml decides, so a branch without one works from its
// local docs, as before.
func (s *Store) Connected() bool { return isConnected(s.Root) }

func isConnected(root string) bool {
	fi, err := os.Stat(filepath.Join(root, projectfile.Name))
	return err == nil && fi.Mode().IsRegular()
}

// LocalDocs lists the docs that were imported here, sorted by slug. They
// aren't used while the repo is connected, and nothing deletes them.
func (s *Store) LocalDocs() ([]*Doc, error) {
	return s.docs(func(slug string) bool { return slug != PulledDoc })
}

// AddApprovedLinks saves items as a new approved link set, based on the
// approved one before it: an old link set is never edited. A proposal still
// waiting for approval stays the latest one, so it can still be approved; it
// moves up a number, which is allowed because proposals are replaced freely.
func (s *Store) AddApprovedLinks(d *Doc, items []LinkItem, meta LinkSetMeta) error {
	meta.Status = LinkApproved
	last := d.LatestLinkSet()
	if last == nil || last.Status == LinkApproved {
		meta.K = len(d.LinkSets) + 1
		if err := s.SaveLinkItems(d.Slug, meta.K, meta.DocVersion, items); err != nil {
			return err
		}
		d.LinkSets = append(d.LinkSets, meta)
		return s.SaveDoc(d)
	}
	waiting := *last
	waitingItems, err := s.LinkItems(d.Slug, waiting.K)
	if err != nil {
		return err
	}
	meta.K, waiting.K = waiting.K, waiting.K+1
	if err := s.SaveLinkItems(d.Slug, waiting.K, waiting.DocVersion, waitingItems); err != nil {
		return err
	}
	if err := s.SaveLinkItems(d.Slug, meta.K, meta.DocVersion, items); err != nil {
		return err
	}
	d.LinkSets = append(d.LinkSets[:len(d.LinkSets)-1], meta, waiting)
	return s.SaveDoc(d)
}
