package remote

import (
	"time"

	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/wire"
)

// ReleasePattern is the repo's release branch pattern: "release/*" unless the
// owner changed it.
func (c *Copy) ReleasePattern() string {
	if c.Repo.ReleasePattern == "" {
		return "release/*"
	}
	return c.Repo.ReleasePattern
}

// ReleaseBranch returns branch when it is a release branch, "" otherwise.
func (c *Copy) ReleaseBranch(branch string) string {
	if gitx.MatchRelease(c.ReleasePattern(), branch) {
		return branch
	}
	return ""
}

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
	return out
}

// Required says how verify treats a rule on a release branch. A skipped rule
// isn't required there. Every other one is, also while the owner hasn't
// answered (waiting). Off a release branch (release "") every rule is
// required.
func (c *Copy) Required(release, key string) (required, waiting bool) {
	if release == "" {
		return true, false
	}
	d := c.Decision(release, key)
	return d != wire.DecisionSkip, d == wire.DecisionPending
}
