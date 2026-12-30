// Package wire holds the JSON payloads the specpin CLI and SpecpinBackend
// exchange. Plain structs, no logic, no dependencies: the server imports this
// module so the wire format has one definition (decided Dec 25).
//
// Changing a JSON name here is a breaking change for one side or the other.
// Add fields; never rename or retype one. Bump Version only when an old
// binary would misread a new answer.
package wire

import "time"

// Version is sent on every call as the X-Specpin-Wire header. The server
// answers 426 upgrade_required when it is below the minimum it supports.
const Version = 1

// HeaderWire is the header that carries Version.
const HeaderWire = "X-Specpin-Wire"

// ---- connect ----

// ResolveRequest is the body of POST /api/v1/repos/resolve.
type ResolveRequest struct {
	Remotes    []Remote `json:"remotes"`               // 1 to 10, credentials already stripped
	RootCommit string   `json:"root_commit,omitempty"` // 40 hex; absent in shallow clones
}

// Remote is one git remote, normalised by the CLI.
type Remote struct {
	Name string `json:"name"` // "origin"
	URL  string `json:"url"`  // normalised: "github.com/acme/wallet-api"
}

// ResolveResponse lists what each remote matched, for this caller only.
type ResolveResponse struct {
	Matches   []Match     `json:"matches"`
	Unmatched []Unmatched `json:"unmatched"`
}

// Match is a remote that belongs to a project the caller is a member of.
type Match struct {
	Remote  string     `json:"remote"`
	Repo    RepoRef    `json:"repo"`
	Project ProjectRef `json:"project"`
	Role    string     `json:"role"` // the caller's project role
	// Warning is set when a repo outside GitHub sends a root commit that
	// differs from the one stored on its first connect.
	Warning string `json:"warning,omitempty"`
}

// WarningDifferentRoot is Match.Warning for a changed root commit.
const WarningDifferentRoot = "different_root_commit"

// Unmatched reasons.
const (
	ReasonNotConnected   = "not_connected"   // no project has this repo
	ReasonNotMember      = "not_member"      // a project has it; the caller isn't in it
	ReasonUnsupportedURL = "unsupported_url" // couldn't read the URL
)

// Unmatched is a remote that didn't resolve. Reason never names the project.
type Unmatched struct {
	Remote string `json:"remote"`
	Reason string `json:"reason"`
}

// RepoRef identifies a repo.
type RepoRef struct {
	ID            string `json:"id"` // specpin's repos.id (UUID)
	DisplayName   string `json:"display_name"`
	Host          string `json:"host"`
	GitHubRepoID  int64  `json:"github_repo_id,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
	// ReleasePattern is the repo's release branch pattern, "release/*"
	// unless the owner changed it (repos.release_pattern).
	ReleasePattern string `json:"release_pattern,omitempty"`
}

// ProjectRef identifies a project.
type ProjectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RepoStatus is what GET /api/v1/repos/{id} returns: a cheap check, no rules.
type RepoStatus struct {
	Repo         RepoRef    `json:"repo"`
	Project      ProjectRef `json:"project"`
	Role         string     `json:"role"`
	RulesVersion int64      `json:"rules_version"`
}

// ---- pull ----

// Filter modes.
const (
	FilterStrict = "strict" // the repo's modules and role, plus contract and project-wide rules
	FilterAll    = "all"    // fallback: the project has no modules
)

// RulesResponse is what GET /api/v1/repos/{id}/rules?since=N returns.
type RulesResponse struct {
	WireVersion int              `json:"wire_version"`
	Project     ProjectRef       `json:"project"`
	Repo        RepoRef          `json:"repo"`
	Version     int64            `json:"version"`
	Changed     bool             `json:"changed"` // false: Rules and Releases are empty; keep the local copy
	Filter      Filter           `json:"filter"`
	Rules       []Rule           `json:"rules"`
	Releases    []ReleaseAnswers `json:"releases"`
	Notices     []Notice         `json:"notices"` // empty in step two; outcomes for agents later
}

// Filter says which rules the server picked for this repo.
type Filter struct {
	Mode          string   `json:"mode"`
	Modules       []string `json:"modules"`        // module names
	Role          string   `json:"role,omitempty"` // when every module uses one role
	AllModules    bool     `json:"all_modules"`    // the repo is set to All modules
	Untagged      bool     `json:"untagged"`       // treated as All modules until an owner tags it
	ContractRules int      `json:"contract_rules"`
}

// Rule kinds. The key's letters say the same: O, FR, NFR, LIM and NG.
const (
	KindOutcome       = "outcome"
	KindFunctional    = "functional"
	KindNonFunctional = "nonfunctional"
	KindLimit         = "limit"
	KindNonGoal       = "nongoal"
)

// Rule is one approved rule.
type Rule struct {
	ID         string    `json:"id"`
	Key        string    `json:"key"`     // "FR-12", unique in the project, never reused
	Version    int       `json:"version"` // goes up when Text changes
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`
	Module     string    `json:"module,omitempty"` // empty: project-wide
	Roles      []string  `json:"roles"`
	Contract   bool      `json:"contract"`
	TextHash   string    `json:"text_hash"` // "sha256:<hex>" of Text
	Source     Source    `json:"source"`
	ApprovedAt time.Time `json:"approved_at"` // time of the current version's approval
}

// Source is where a rule came from.
type Source struct {
	Doc  string `json:"doc"`
	Kind string `json:"kind"` // "notion" or "typed" today; more later
}

// Notice is a message for the developer or their agent (later steps).
type Notice struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ---- release branches ----

// Release decisions.
const (
	DecisionPending  = "pending"
	DecisionBackport = "backport"
	DecisionSkip     = "skip"
)

// ReleaseAnswers is one release's answers for this repo.
type ReleaseAnswers struct {
	Release string         `json:"release"` // branch name, e.g. "release/1.2"
	Answers []RuleDecision `json:"answers"`
}

// RuleDecision is the decision for one rule on one release.
type RuleDecision struct {
	RuleKey  string `json:"rule_key"`
	Decision string `json:"decision"`
}

// ReleaseMissingRequest is the body of
// POST /api/v1/repos/{id}/releases/{release}/missing.
type ReleaseMissingRequest struct {
	CutCommit string    `json:"cut_commit"` // merge-base with the default branch
	CutAt     time.Time `json:"cut_at"`     // that commit's time
	RuleKeys  []string  `json:"rule_keys"`  // newer rules missing on this branch
}

// ReleaseMissingResponse gives the current decision for each key sent.
type ReleaseMissingResponse struct {
	Answers []RuleDecision `json:"answers"`
}

// ---- login (moved here from the CLI's internal/api, step one) ----

// DeviceRequest is the body of POST /auth/cli/device.
type DeviceRequest struct {
	ClientName string `json:"client_name"`
	OS         string `json:"os"`
	Version    string `json:"version"`
}

// DeviceResponse is what POST /auth/cli/device returns.
type DeviceResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	Interval                int    `json:"interval"`
	ExpiresIn               int    `json:"expires_in"`
}

// TokenRequest is the body of POST /auth/cli/token.
type TokenRequest struct {
	DeviceCode string `json:"device_code"`
}

// TokenResponse is what POST /auth/cli/token returns once approved.
type TokenResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	TokenID     string    `json:"token_id"`
	ExpiresAt   time.Time `json:"expires_at"`
	User        User      `json:"user"`
}

// User is the person a token belongs to.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Me is what GET /api/v1/me returns.
type Me struct {
	ID        string  `json:"id"`
	Email     string  `json:"email"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url"`
	Provider  string  `json:"provider"`
}

// ---- error codes ----

// Codes the server puts in the envelope's "code".
const (
	CodeAuthorizationPending = "authorization_pending"
	CodeSlowDown             = "slow_down"
	CodeAccessDenied         = "access_denied"
	CodeExpiredToken         = "expired_token"
	CodeNotAllowedForCLI     = "not_allowed_for_cli"
	CodeRepoNotConnected     = "repo_not_connected"
	CodeNotAMember           = "not_a_member"
	CodeProjectNotFound      = "project_not_found"
	CodeUpgradeRequired      = "upgrade_required"
	CodeInvalidRemote        = "invalid_remote"
	CodeRateLimited          = "rate_limited"
)
