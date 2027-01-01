package drift

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

//go:embed explain.md
var explainTemplate string

// explainPromptVersion is folded into the cache key: bump it whenever
// explain.md's instructions change meaningfully, so a stale cached
// answer isn't reused under a prompt that would have asked something
// different.
const explainPromptVersion = wire.ExplainPromptVersion

// Verdict is the agent's judgment on whether a change still satisfies
// a requirement.
type Verdict string

const (
	StillMatches Verdict = "still_matches"
	Drifted      Verdict = "drifted"
	Unsure       Verdict = "unsure"
)

// Explanation is one requirement's drift explanation. It never changes
// a requirement's State -- still_matches is advice a person can act
// on, not something that clears a change by itself (only ack does).
type Explanation struct {
	Verdict Verdict `json:"verdict"`
	Agreed  string  `json:"agreed"`
	Built   string  `json:"built"`
	Why     string  `json:"why"`
	By      string  `json:"by,omitempty"`
	Cached  bool    `json:"cached,omitempty"`
	// ProposedRule is drafted wording for the rule, for an owner who approves
	// the change. Only the judge in CI drafts it.
	ProposedRule string `json:"proposed_rule,omitempty"`
}

// Respond sends a prompt to an agent and returns its reply.
type Respond func(prompt string) (string, error)

// ExplainInput is everything Explain needs for one requirement, with
// nothing left for it to go fetch itself -- the caller (which has the
// Report, the code indexes, and the store) gathers it.
type ExplainInput struct {
	ReqText        string
	Quote          string
	How            string
	OldCode        string
	NewCode        string
	CommitSubjects []string
	// Identifiers names every symbol involved (old and new), bare
	// (no package), so a reply that leaks one into "agreed" is caught.
	Identifiers []string
	// RuleKey and Symbol are set by the release check, which asks about one
	// function at a time.
	RuleKey, Symbol string
}

func explainPrompt(in ExplainInput) string {
	commits := strings.Join(in.CommitSubjects, "; ")
	if commits == "" {
		commits = "(none)"
	}
	// The markers fence the code; make sure the code cannot close them
	// early (a comment containing the literal closing marker, say).
	escape := func(s string) string { return strings.ReplaceAll(s, "CODE>>>", "CODE> > >") }
	return strings.NewReplacer(
		"{{REQ_TEXT}}", in.ReqText,
		"{{QUOTE}}", in.Quote,
		"{{HOW}}", in.How,
		"{{COMMITS}}", commits,
		"{{OLD_CODE}}", escape(in.OldCode),
		"{{NEW_CODE}}", escape(in.NewCode),
	).Replace(explainTemplate)
}

type explainReply struct {
	Verdict string `json:"verdict"`
	Agreed  string `json:"agreed"`
	Built   string `json:"built"`
	Why     string `json:"why"`
}

// parseExplain pulls the reply object out of an agent's reply, the
// same forgiving way link.Parse and tag.Parse do: a fenced block or a
// bare object, wrapped in whatever prose the agent felt like adding.
func parseExplain(reply string) (*explainReply, error) {
	body := strings.TrimSpace(reply)
	if i := strings.Index(body, "```"); i >= 0 {
		rest := body[i+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if j := strings.Index(rest, "```"); j >= 0 {
			body = strings.TrimSpace(rest[:j])
		}
	}
	s, e := strings.IndexByte(body, '{'), strings.LastIndexByte(body, '}')
	if s < 0 || e <= s {
		return nil, errors.New("the reply has no JSON object")
	}
	var r explainReply
	if err := json.Unmarshal([]byte(body[s:e+1]), &r); err != nil {
		return nil, fmt.Errorf("the reply's JSON could not be parsed: %v", err)
	}
	return &r, nil
}

// validateExplain checks a parsed reply: a real verdict, three
// non-empty sentences each at most 200 characters, and no code
// identifier anywhere in "agreed" -- it must read like the doc, not
// like the diff. docText is the requirement's own text and quote
// (the actual words of the doc this explanation is about, not code)
// -- an identifier that already appears there is never a leak, just
// the agent echoing a name the document itself used (a function
// literally named after a term the requirement spells out, e.g.
// "ClientIP" in a requirement about the client's IP address). Without
// this, that case was indistinguishable from a real leak, costing a
// wasted retry for a correct answer -- the same false-positive this
// project already excludes short common-word identifiers like "New"
// or "Get" for (isLeakableIdentifier), just for a different reason.
func validateExplain(r *explainReply, identifiers []string, docText string) error {
	switch Verdict(r.Verdict) {
	case StillMatches, Drifted, Unsure:
	default:
		return fmt.Errorf("verdict must be still_matches, drifted or unsure, got %q", r.Verdict)
	}
	for _, f := range []struct{ name, val string }{{"agreed", r.Agreed}, {"built", r.Built}, {"why", r.Why}} {
		if strings.TrimSpace(f.val) == "" {
			return fmt.Errorf("%s is empty", f.name)
		}
		if len(f.val) > 200 {
			return fmt.Errorf("%s is longer than 200 characters", f.name)
		}
	}
	lower := strings.ToLower(r.Agreed)
	lowerDoc := strings.ToLower(docText)
	for _, id := range identifiers {
		id = strings.TrimSpace(id)
		if id == "" || !isLeakableIdentifier(id) {
			continue
		}
		low := strings.ToLower(id)
		if strings.Contains(lowerDoc, low) {
			continue
		}
		if strings.Contains(lower, low) {
			return fmt.Errorf("agreed must read like the document, not mention %q", id)
		}
	}
	return nil
}

// isLeakableIdentifier reports whether id is specific enough that it
// is unlikely to appear in ordinary English prose by coincidence: an
// internal capital letter (a camelCase/PascalCase boundary, as in
// "ShouldBindJSON" or "ClientIP") or a digit. A single, short,
// one-capital word like "New" or "Get" is excluded even though it is
// technically an identifier too -- it is also a common English word,
// and flagging it produced a real false positive (gin's own New
// function rejected the ordinary sentence "a new engine", costing a
// wasted retry for a correct answer). The same false-positive-over-
// false-negative tradeoff this project already makes for sub_stmts
// and ReferencedSymbols: an actual leak of a single-word identifier
// is now missed, never a correct answer wrongly rejected.
func isLeakableIdentifier(id string) bool {
	for i, r := range id {
		if unicode.IsDigit(r) {
			return true
		}
		if i > 0 && unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

// Explain asks the agent whether in's change still satisfies the
// requirement. An invalid reply gets one retry with the problem
// spelled out; if the second attempt also fails, Explain returns
// verdict "unsure" rather than an error -- an explanation that
// couldn't be checked is still useful to show, not a command failure.
func Explain(in ExplainInput, respond Respond, agentName string, now time.Time) (*Explanation, error) {
	prompt := explainPrompt(in)
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := respond(prompt)
		if err != nil {
			return nil, err
		}
		parsed, perr := parseExplain(raw)
		if perr == nil {
			perr = validateExplain(parsed, in.Identifiers, in.ReqText+" "+in.Quote)
		}
		if perr == nil {
			return &Explanation{Verdict: Verdict(parsed.Verdict), Agreed: parsed.Agreed, Built: parsed.Built, Why: parsed.Why, By: agentName}, nil
		}
		prompt = explainPrompt(in) + "\n\nYour previous reply was rejected: " + perr.Error() + ". Reply again with the complete corrected JSON, nothing else.\n"
	}
	return &Explanation{Verdict: Unsure, Why: "The agent's answer could not be checked.", By: agentName}, nil
}

// ExplainCacheKey is the cache key for a requirement's explanation:
// everything that, if it changed, should produce a fresh answer
// instead of reusing a stale one.
func ExplainCacheKey(reqText, quote, oldFingerprint, newFingerprint string) string {
	h := sha256.Sum256([]byte(reqText + "\x00" + quote + "\x00" + oldFingerprint + "\x00" + newFingerprint + "\x00" + strconv.Itoa(explainPromptVersion)))
	return hex.EncodeToString(h[:])
}

// ExplainCached is Explain with a cache in front of it, under
// .specpin/cache/explain/<cacheKey>.json (see ExplainCacheKey). A hit
// is returned with Cached: true and never calls respond at all; a miss
// is computed, cached, and returned with Cached: false.
func ExplainCached(st *store.Store, cacheKey string, in ExplainInput, respond Respond, agentName string, now time.Time) (*Explanation, error) {
	return cachedExplanation(st, cacheKey, func() (*Explanation, error) { return Explain(in, respond, agentName, now) })
}

// AgentJudge asks an agent, with the prompt and the checks Explain has.
func AgentJudge(respond Respond, agentName string, now time.Time) Judge {
	return func(in ExplainInput) (*Explanation, error) { return Explain(in, respond, agentName, now) }
}

func cachedExplanation(st *store.Store, cacheKey string, explain func() (*Explanation, error)) (*Explanation, error) {
	relPath := filepath.Join("explain", cacheKey+".json")
	var cached Explanation
	if hit, err := st.ReadCache(relPath, &cached); err != nil {
		return nil, err
	} else if hit {
		cached.Cached = true
		return &cached, nil
	}
	exp, err := explain()
	if err != nil {
		return nil, err
	}
	if err := st.WriteCache(relPath, exp); err != nil {
		return nil, err
	}
	return exp, nil
}
