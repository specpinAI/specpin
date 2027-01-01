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
	// LinkNotPulled is never stored: the link came with someone else's
	// commit, and is about a rule newer than the copy here.
	LinkNotPulled = "not_pulled"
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
	// Commit is where the code was when the link was approved. A local doc's
	// links are approved together, so there the link set has it.
	Commit string `json:"commit,omitempty"`
	// MadeBy is MadeByCI for a link that CI suggested and a developer added,
	// and "" for one their own agent proposed.
	MadeBy string `json:"made_by,omitempty"`
}

// MadeByCI is RuleMark.MadeBy for a link CI suggested.
const MadeByCI = "ci"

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

// DropLinkSet removes link set k of a doc whose approved links are in the
// committed files: a proposal that was approved, or links from before the
// files existed.
func (s *Store) DropLinkSet(d *Doc, k int) error {
	for i, ls := range d.LinkSets {
		if ls.K == k {
			d.LinkSets = append(d.LinkSets[:i:i], d.LinkSets[i+1:]...)
			break
		}
	}
	if err := s.SaveDoc(d); err != nil {
		return err
	}
	if err := os.Remove(s.linkSetPath(d.Slug, k)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// LessKey orders FR-3 before FR-20: prefix first, then the number.
func LessKey(a, b string) bool {
	pa, na := splitKey(a)
	pb, nb := splitKey(b)
	if pa != pb {
		return pa < pb
	}
	if na != nb {
		return na < nb
	}
	return a < b
}

func splitKey(k string) (string, int) {
	i := len(k)
	for i > 0 && k[i-1] >= '0' && k[i-1] <= '9' {
		i--
	}
	n := 0
	for _, c := range k[i:] {
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			break
		}
	}
	return k[:i], n
}
