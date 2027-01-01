package wire

import "time"

// ---- the PR check (step three) ----

// Finding kinds. The priority comes from the kind.
const (
	KindDrift        = "drift"          // P1: code that breaks an approved rule
	KindNotCovered   = "not_covered"    // P2: a changed function with no linked rule (a gap)
	KindBrokenLink   = "broken_link"    // P3: a linked function is gone, or was renamed with its code changed
	KindNeedsRecheck = "needs_recheck"  // P3: the rule changed since the link was made
	KindOrphaned     = "orphaned"       // P3: the rule was retired
	KindOnlyOnTarget = "only_on_target" // P3: a link the target has and this branch doesn't
	KindNotPulled    = "not_pulled"     // P3: a link to a rule that isn't in the pulled copy
	KindNotBuilt     = "not_built"      // P3: a rule with no code
)

// FindingKinds is every kind, in the order they are shown.
var FindingKinds = []string{KindDrift, KindNotCovered, KindBrokenLink, KindNeedsRecheck, KindOrphaned, KindOnlyOnTarget, KindNotPulled, KindNotBuilt}

// Priority is 1, 2 or 3. A kind it doesn't know is 3.
func Priority(kind string) int {
	switch kind {
	case KindDrift:
		return 1
	case KindNotCovered:
		return 2
	}
	return 3
}

// Which side of the comparison a finding's link is on.
const (
	SideAdded        = "added"
	SideChanged      = "changed"
	SideOnlyOnTarget = "only_on_target"
)

// What a run can hold. The server refuses more, so the CLI keeps to it.
const (
	MaxFindings  = 500
	MaxCode      = 40 << 10 // bytes of one function, on each side, and of all callees together
	MaxCallees   = 10
	MaxRuleText  = 8 << 10
	MaxShortlist = 2000 // functions in one ShortlistRequest
	MaxConfirm   = 200  // functions in one ConfirmRequest

	MaxSuggestedLinks = 2000 // in one run
)

// Finding is one thing a person should look at. It holds names and numbers
// only, never code.
type Finding struct {
	RuleKey      string `json:"rule_key,omitempty"` // empty for not_covered
	RuleVersion  int    `json:"rule_version,omitempty"`
	Module       string `json:"module,omitempty"` // empty: project-wide, or not known
	Symbol       string `json:"symbol"`           // empty for not_built
	File         string `json:"file"`
	Kind         string `json:"kind"`
	Side         string `json:"side"`
	BodyHash     string `json:"body_hash,omitempty"`     // empty when the function is gone
	Text         string `json:"text"`                    // one line
	ProposedRule string `json:"proposed_rule,omitempty"` // drift only: drafted wording for the rule
	MovedTo      string `json:"moved_to,omitempty"`      // broken_link: the file where a function of that name was found
	// Suggested: CI suggests a link that would settle this finding, so it isn't
	// shown on its own.
	Suggested bool `json:"suggested,omitempty"`
	// LostCode, on not_built: the target still has a link for the rule.
	LostCode bool `json:"lost_code,omitempty"`
}

// Note is something to know that isn't a finding: "renamed to X, same code".
type Note struct {
	RuleKey   string `json:"rule_key"`
	Symbol    string `json:"symbol"`
	NewSymbol string `json:"new_symbol,omitempty"`
	NewFile   string `json:"new_file,omitempty"`
	Text      string `json:"text"`
}

// SuggestedLink is a link that CI proposes. Only a developer writes it into
// the repo, with `specpin link --from-pr`.
type SuggestedLink struct {
	RuleKey     string `json:"rule_key"`
	RuleVersion int    `json:"rule_version"`
	Module      string `json:"module,omitempty"`
	Symbol      string `json:"symbol"`
	File        string `json:"file"`
	Why         string `json:"why,omitempty"` // how the function carries the rule, in a sentence
}

// Outcomes of a run.
const (
	OutcomeChecked      = "checked"
	OutcomeCouldntCheck = "couldnt_check"
)

// CheckRun is the body of POST /api/v1/repos/{id}/checks.
type CheckRun struct {
	PRNumber       int             `json:"pr_number"` // 0 for a full scan
	HeadSHA        string          `json:"head_sha"`  // the PR's head commit, not GitHub's merge commit
	TargetBranch   string          `json:"target_branch"`
	TargetSHA      string          `json:"target_sha"`
	RunID          string          `json:"run_id"` // the same run sent twice replaces itself
	Outcome        string          `json:"outcome"`
	Reason         string          `json:"reason,omitempty"` // with couldnt_check
	Findings       []Finding       `json:"findings"`
	Notes          []Note          `json:"notes"`
	SuggestedLinks []SuggestedLink `json:"suggested_links"`
	FullScan       bool            `json:"full_scan,omitempty"`
}

// CheckAnswer is what the server says about a run.
type CheckAnswer struct {
	RunID      string `json:"run_id"`
	Findings   int    `json:"findings"`
	Notes      int    `json:"notes"`
	Conclusion string `json:"conclusion"`        // success, neutral or failure
	Ignored    string `json:"ignored,omitempty"` // IgnoredStaleHead: nothing was changed
}

// IgnoredStaleHead is CheckAnswer.Ignored for a run on a commit that isn't
// the PR's head any more.
const IgnoredStaleHead = "stale_head"

// SuggestedLinks is what GET /api/v1/repos/{id}/prs/{number}/suggested-links
// and GET /api/v1/repos/{id}/scan-suggestions return.
type SuggestedLinks struct {
	HeadSHA string          `json:"head_sha"`
	Links   []SuggestedLink `json:"links"`
}

// Approval is what an owner's approval covers. It comes down with the rules.
type Approval struct {
	RuleKey     string `json:"rule_key"`
	RuleVersion int    `json:"rule_version"` // the version the approval created
	Symbol      string `json:"symbol"`
	BodyHash    string `json:"body_hash"`
}

// ---- model work for CI ----

// ExplainPromptVersion is the version of the judge's instructions. The CLI and
// the server each have the text; this number says that they are the same.
const ExplainPromptVersion = 1

// CodeRef is one function's code. NotFound says that there is none by that
// name.
type CodeRef struct {
	Symbol   string `json:"symbol"`
	File     string `json:"file"`
	Code     string `json:"code"`
	NotFound bool   `json:"not_found,omitempty"`
}

// Verdicts of the judge.
const (
	VerdictStillMatches = "still_matches"
	VerdictDrifted      = "drifted"
	VerdictUnsure       = "unsure"
)

// JudgeRequest is the body of POST /api/v1/judge: does this changed function
// still do what the rule says? The code is read for the answer and not kept.
type JudgeRequest struct {
	RuleKey       string    `json:"rule_key"`
	RuleText      string    `json:"rule_text"`
	Symbol        string    `json:"symbol"`
	OldCode       string    `json:"old_code"`
	NewCode       string    `json:"new_code"`
	How           string    `json:"how,omitempty"`         // how the code carried the rule when it was linked
	Commits       []string  `json:"commits,omitempty"`     // the subjects of the commits that changed it
	Identifiers   []string  `json:"identifiers,omitempty"` // names that don't belong in a sentence about the rule
	Callees       []CodeRef `json:"callees"`               // what it calls, one level; signatures only past the cap
	Asked         *CodeRef  `json:"asked,omitempty"`       // round 2: the function the judge asked for
	Round         int       `json:"round"`                 // 1, or 2 after the one question back
	PromptVersion int       `json:"prompt_version"`
	WantDraft     bool      `json:"want_draft"` // propose new wording for the rule when the code drifted
}

// JudgeAnswer has a verdict, or in round 1 the name of one more function the
// judge needs.
type JudgeAnswer struct {
	Verdict      string `json:"verdict,omitempty"`
	Need         string `json:"need,omitempty"`
	Why          string `json:"why,omitempty"`
	ProposedRule string `json:"proposed_rule,omitempty"`
}

// Function describes a function without its body.
type Function struct {
	Symbol    string `json:"symbol"`
	File      string `json:"file"`
	Signature string `json:"signature"`
	Doc       string `json:"doc,omitempty"`
}

// ModuleFunctions is the functions that may carry one module's rules.
type ModuleFunctions struct {
	Module    string     `json:"module"` // empty: project-wide
	Functions []Function `json:"functions"`
}

// ShortlistRequest is the body of POST /api/v1/link/shortlist.
type ShortlistRequest struct {
	Modules []ModuleFunctions `json:"modules"`
}

// Pair is a rule and a function that may carry it.
type Pair struct {
	RuleKey string `json:"rule_key"`
	Symbol  string `json:"symbol"`
	Why     string `json:"why,omitempty"`
}

// ShortlistAnswer is the pairs worth a look at the code.
type ShortlistAnswer struct {
	Pairs []Pair `json:"pairs"`
}

// ConfirmRequest is the body of POST /api/v1/link/confirm: the pairs, and the
// code of the functions in them.
type ConfirmRequest struct {
	Pairs     []Pair    `json:"pairs"`
	Functions []CodeRef `json:"functions"`
}

// ConfirmAnswer is the pairs that hold.
type ConfirmAnswer struct {
	Links []SuggestedLink `json:"links"`
}

// ---- signing in from CI ----

// OIDCAudience is the audience the CLI asks GitHub's token for.
const OIDCAudience = "specpin.dev"

// OIDCTradeRequest is the body of POST /api/v1/auth/oidc.
type OIDCTradeRequest struct {
	Token string `json:"token"`
}

// OIDCTradeAnswer is a token for one repo, for a few minutes.
type OIDCTradeAnswer struct {
	Token     string    `json:"token"`
	RepoID    string    `json:"repo_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Error codes of the PR check.
const (
	CodeNotAPullRequest    = "not_a_pull_request"
	CodeNotAllowedForCI    = "not_allowed_for_ci"
	CodeTooManyFindings    = "too_many_findings"
	CodeModelNotConfigured = "model_not_configured"
	CodeModelUnavailable   = "model_unavailable"
	CodeNoDecisionForKind  = "no_decision_for_kind"
	CodeFindingClosed      = "finding_closed"
)
