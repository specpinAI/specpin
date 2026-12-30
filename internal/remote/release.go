package remote

import (
	"sort"
	"time"

	"specpin.dev/specpin/wire"
)

// NewerSince lists the rules approved after a release was cut: the time of
// each rule's current version. A release branch is checked against today's
// rules, and the newer ones missing on it go to the owner as backport or skip.
func (c *Copy) NewerSince(cut time.Time) []wire.Rule {
	var out []wire.Rule
	for _, r := range c.Rules {
		if r.ApprovedAt.After(cut) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return LessKey(out[i].Key, out[j].Key) })
	return out
}

// Required tells verify, on a release branch, how to treat a rule:
// skip → not required; backport → required; pending or never asked → still
// checked, shown as "waiting on the owner". Off a release branch every rule
// is required. Nothing blocks either way.
func (c *Copy) Required(release, key string) (required bool, note string) {
	if release == "" {
		return true, ""
	}
	switch c.Decision(release, key) {
	case wire.DecisionSkip:
		return false, "skipped for " + release
	case wire.DecisionBackport:
		return true, ""
	case wire.DecisionPending:
		return true, "waiting on the owner"
	default:
		return true, ""
	}
}
