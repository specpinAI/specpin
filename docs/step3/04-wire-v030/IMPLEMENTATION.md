# 04-wire-v030: implementation

Step C04 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C04. Wire v0.3.0 (`04-wire-v030`)

**Files:** `wire/wire.go` (types), `wire/version.go`, `wire/wire_test.go`.

New types, shared by the CLI and SpecpinBackend (the backend imports the wire module, connect-pull B8 (08-cli-routes (built))):

```go
// Finding kinds. Priority comes from the kind (decided Dec 31).
const (
    KindDrift        = "drift"          // P1: an approved rule broken
    KindNotCovered   = "not_covered"    // P2: changed function with no linked rule (a gap)
    KindBrokenLink   = "broken_link"    // P3: linked function deleted, or renamed with its code changed
    KindNeedsRecheck = "needs_recheck"  // P3
    KindOrphaned     = "orphaned"       // P3
    KindOnlyOnTarget = "only_on_target" // P3
    KindNotPulled    = "not_pulled"     // P3
)
func Priority(kind string) int // 1, 2 or 3; unknown kinds are 3

type Finding struct {
    RuleKey      string `json:"rule_key,omitempty"`    // empty for not_covered
    RuleVersion  int    `json:"rule_version,omitempty"`
    Module       string `json:"module,omitempty"`
    Symbol       string `json:"symbol"`
    File         string `json:"file"`
    Kind         string `json:"kind"`
    Side         string `json:"side"`                  // added, changed, only_on_target
    BodyHash     string `json:"body_hash,omitempty"`   // C05; empty when the function is gone
    Text         string `json:"text"`                  // one line of verify's text, no quoted code
    ProposedRule string `json:"proposed_rule,omitempty"` // drift only: the judge's drafted wording (C09)
    MovedTo      string `json:"moved_to,omitempty"`    // broken_link: where a same-named function was found
}

type Note struct { // not a finding: "renamed to X, same code"
    RuleKey, Symbol, NewSymbol, NewFile, Text string
}

type CheckRun struct {
    PRNumber     int       `json:"pr_number"`
    HeadSHA      string    `json:"head_sha"`      // the PR's head commit, not GitHub's merge commit
    TargetBranch string    `json:"target_branch"`
    TargetSHA    string    `json:"target_sha"`
    RunID        string    `json:"run_id"`        // GITHUB_RUN_ID + attempt: the same run sent twice replaces it
    Outcome      string    `json:"outcome"`       // checked, couldnt_check
    Reason       string    `json:"reason,omitempty"`
    Findings     []Finding `json:"findings"`      // at most 500 (MaxFindings)
    Notes        []Note    `json:"notes"`
}
const MaxFindings = 500

type Approval struct { // what an approval covers; comes down with pull
    RuleKey     string `json:"rule_key"`
    RuleVersion int    `json:"rule_version"`   // the version the approval created
    Symbol      string `json:"symbol"`
    BodyHash    string `json:"body_hash"`
}

type CodeRef struct{ Symbol, File, Code string; NotFound bool }
type JudgeRequest struct {
    RuleKey, RuleText, Symbol, OldCode, NewCode string
    Callees   []CodeRef // the functions it calls, one level, at most 10 and 40 KB (past the cap: signatures only)
    Asked     *CodeRef  // round 2 only: the function the judge asked for, or NotFound
    Round     int       // 1, or 2 after the one ask-back
    PromptVersion int
    WantDraft bool // ask for proposed rule wording when the verdict is drift
}
type JudgeAnswer struct {
    Verdict      string // still_matches, drifted, unsure; empty when Need is set
    Need         string // round 1 only: the one more function the judge wants
    Why          string
    ProposedRule string // only with WantDraft and Verdict == drifted
}

type OIDCTradeRequest struct{ Token string `json:"token"` }
type OIDCTradeAnswer  struct{ Token string `json:"token"`; RepoID string `json:"repo_id"`; ExpiresAt time.Time `json:"expires_at"` }
```

The rules answer (`RulesAnswer`) gains `Approvals []Approval` and `Ignore []string` (the repo's gap ignore list, D05). Old CLIs ignore the new fields.

Bump the wire version to `0.3.0`. Tag `wire/v0.3.0` **from main** once this is merged to main (as with v0.1.0 and v0.2.0), before the backend's B02 can require it.

**Done when:** `go test ./wire/...` passes and `wire/v0.3.0` is tagged from main.

## What was found, and what differs

- **⚠ There is no `wire/version.go`, and "bump the wire version to 0.3.0" is the tag.** `wire.Version` is a whole number that every call sends as a header, so that a server can refuse an old binary. All of this only adds fields and types, so it stays 1, as C03 says too. The types are in `wire/check.go`.
- **⚠ The rules answer is called `RulesResponse`,** not `RulesAnswer`.
- **C10, C11 and C13's types are here already,** so one tag is enough: the shortlist and confirm types, `SuggestedLink`, `FullScan`, `not_built`, `Suggested` and `LostCode`.
- **More than the guide lists:** `JudgeRequest` also has how the code carried the rule, the commit subjects and the names to keep out of the answer, because the prompt of `verify --explain` uses them. A suggested link has a short reason, which becomes the link's explanation. `CheckAnswer`, `SuggestedLinks`, the error codes and the limits (40 KB of code, 10 callees, 2,000 and 200 functions) are shared too, so both sides agree on them.
- **The tag is Aashu's**, on `main`, after `wire/v0.2.0`. Until then the backend points at this commit.

- **There is one tag, `wire/v0.2.0`, on `main`.** The guide has v0.2.0 for the first part and v0.3.0 for the types of the PR check. Both parts were merged before it was set, so it has everything.
