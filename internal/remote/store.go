// Package remote keeps the local copy of a connected repo's approved rules
// (.specpin/remote/rules.json) and works out what a pull changed. The copy is
// read-only: rules change only on the server, through approval, so pull
// replaces the whole file and there is nothing to merge.
package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"specpin.dev/specpin/internal/atomicfile"
	"specpin.dev/specpin/internal/projectfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// The copy's place in the repo.
const (
	dir  = store.DirName + "/remote"
	file = "rules.json"
)

// StaleAfter is when verify starts to say the copy is old. It never blocks.
const StaleAfter = 7 * 24 * time.Hour

// Copy is rules.json.
type Copy struct {
	WireVersion int                   `json:"wire_version"`
	Project     wire.ProjectRef       `json:"project"`
	Repo        wire.RepoRef          `json:"repo"`
	Version     int64                 `json:"version"`
	Filter      wire.Filter           `json:"filter"`
	PulledAt    time.Time             `json:"pulled_at"`
	CheckedAt   time.Time             `json:"checked_at"` // last time the server was asked
	PulledBy    string                `json:"pulled_by"`
	Rules       []wire.Rule           `json:"rules"`
	Releases    []wire.ReleaseAnswers `json:"releases"`
	// Previous keeps the wording a link was made against when the rule has
	// changed since, so verify and recheck can show both. An entry goes once
	// no link needs it.
	Previous []wire.Rule `json:"previous,omitempty"`
}

// FromResponse builds a new copy from a server answer with changed: true.
func FromResponse(r *wire.RulesResponse, by string, now time.Time) *Copy {
	rules := append([]wire.Rule{}, r.Rules...)
	sort.Slice(rules, func(i, j int) bool { return LessKey(rules[i].Key, rules[j].Key) })
	return &Copy{
		WireVersion: r.WireVersion, Project: r.Project, Repo: r.Repo, Version: r.Version,
		Filter: r.Filter, PulledAt: now.UTC(), CheckedAt: now.UTC(), PulledBy: by,
		Rules: rules, Releases: append([]wire.ReleaseAnswers{}, r.Releases...),
	}
}

// Path is rules.json's full path under root.
func Path(root string) string { return filepath.Join(root, filepath.FromSlash(dir), file) }

// Load reads the copy: store.ErrNoRules when there is none yet.
func Load(root string) (*Copy, error) {
	b, err := os.ReadFile(Path(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, store.ErrNoRules
	}
	if err != nil {
		return nil, err
	}
	var c Copy
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s is damaged. Run specpin pull to replace it", path.Join(dir, file))
	}
	return &c, nil
}

// Save replaces the copy in one step. A crash halfway leaves the old one.
func Save(root string, c *Copy) error {
	p := Path(root)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(p, append(b, '\n'), 0o600)
}

// Current returns the copy a connected repo works from, and makes sure the
// store's doc says the same. It fails when nothing was pulled yet, or when
// specpin.yaml now names another repo than the copy was pulled for.
func Current(st *store.Store) (*Copy, error) {
	pf, _, err := projectfile.Read(st.Root)
	if err != nil {
		return nil, err
	}
	c, err := Load(st.Root)
	if err != nil {
		return nil, err
	}
	if c.Repo.ID != pf.Repo {
		return nil, fmt.Errorf("the rules here were pulled for %s, and specpin.yaml now names another repo. Run specpin pull", c.Repo.DisplayName)
	}
	return c, Sync(st, c)
}

// Stale reports whether the server was last asked more than StaleAfter ago.
func (c *Copy) Stale(now time.Time) bool { return now.Sub(c.CheckedAt) > StaleAfter }

// Rule finds a rule by key.
func (c *Copy) Rule(key string) (wire.Rule, bool) {
	for _, r := range c.Rules {
		if r.Key == key {
			return r, true
		}
	}
	return wire.Rule{}, false
}

// Decision is this repo's answer for a rule on a release branch, or "" when
// nobody has asked.
func (c *Copy) Decision(release, key string) string {
	for _, rel := range c.Releases {
		if rel.Release != release {
			continue
		}
		for _, a := range rel.Answers {
			if a.RuleKey == key {
				return a.Decision
			}
		}
	}
	return ""
}

// CarryPrevious fills nu.Previous with every older wording that needed still
// asks for: from the rules this pull changed, and from what old had kept.
func CarryPrevious(old, nu *Copy, needed func(key string, v int) bool) {
	nu.Previous = nil
	if old == nil {
		return
	}
	for _, p := range append(append([]wire.Rule{}, old.Previous...), old.Rules...) {
		if n, ok := nu.Rule(p.Key); ok && n.Version != p.Version && needed(p.Key, p.Version) {
			nu.Previous = append(nu.Previous, p)
		}
	}
	sort.SliceStable(nu.Previous, func(i, j int) bool {
		a, b := nu.Previous[i], nu.Previous[j]
		if a.Key != b.Key {
			return LessKey(a.Key, b.Key)
		}
		return a.Version < b.Version
	})
}

// PreviousText is the wording of key at version v, if it was kept.
func (c *Copy) PreviousText(key string, v int) (string, bool) {
	for _, p := range c.Previous {
		if p.Key == key && p.Version == v {
			return p.Text, true
		}
	}
	return "", false
}
