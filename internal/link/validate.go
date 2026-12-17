package link

import (
	"fmt"
	"strings"
	"unicode"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// Problem is one reason a proposed link set was not accepted.
type Problem struct {
	Req string // the requirement it is about; "" for the whole set
	Msg string
}

func (p Problem) String() string {
	if p.Req == "" {
		return p.Msg
	}
	return p.Req + ": " + p.Msg
}

const maxHowLen = 400

// Validate checks a proposed link set against reqs (the requirements it
// must cover, each exactly once) and ix (the only place a symbol ID may
// come from).
func Validate(items []store.LinkItem, reqs []store.Requirement, ix *codeindex.Index) []Problem {
	var ps []Problem
	reqByID := map[string]store.Requirement{}
	for _, r := range reqs {
		reqByID[r.ID] = r
	}

	seenReq := map[string]int{}
	for _, item := range items {
		seenReq[item.Req]++
	}
	for id := range reqByID {
		if seenReq[id] == 0 {
			ps = append(ps, Problem{Req: id, Msg: "this requirement was not linked"})
		}
	}

	for _, item := range items {
		add := func(msg string, a ...any) {
			ps = append(ps, Problem{Req: item.Req, Msg: fmt.Sprintf(msg, a...)})
		}
		req, known := reqByID[item.Req]
		if !known {
			add("not a requirement of this doc version")
			continue
		}
		if seenReq[item.Req] > 1 {
			add("listed more than once")
		}

		how := strings.TrimSpace(item.How)
		switch {
		case how == "":
			add(`"how" is empty; say in plain English what carries this requirement`)
		case len([]rune(how)) > maxHowLen:
			add(`"how" is longer than %d characters`, maxHowLen)
		}

		implementsCount := 0
		seenSym := map[string]bool{}
		for _, s := range item.Symbols {
			if seenSym[s.ID] {
				add("%s is listed twice for this requirement", s.ID)
			}
			seenSym[s.ID] = true

			sym, ok := ix.Lookup(s.ID)
			if !ok {
				add("%s is not a known symbol", s.ID)
				continue
			}
			switch s.Role {
			case store.Implements:
				if sym.IsTest {
					add(`%s is a test, so it cannot have role "implements"`, s.ID)
				} else {
					implementsCount++
				}
			case store.Verifies:
				isTestFunc := sym.Kind == codeindex.KindFunc || sym.Kind == codeindex.KindMethod
				switch {
				case !sym.IsTest:
					add(`%s is not in a _test.go file, so it cannot have role "verifies"`, s.ID)
				case isTestFunc && !isTestName(symbolBaseName(s.ID)):
					add(`%s is not a test (Test…, Fuzz… or Example… in a _test.go file), so it cannot have role "verifies"`, s.ID)
				}
				// A const, var or type declared in a _test.go file (a
				// test fixture value, not a runnable test itself) needs
				// no name check -- it can still legitimately be part of
				// what proves the behavior (a table-driven test's data,
				// a configured limit used only in tests).
			default:
				add("%s has an unknown role %q", s.ID, s.Role)
			}

			// sub_stmts is deliberately not validated here: a bad range
			// is the one thing in a reply that Fill degrades instead of
			// rejecting (it falls back to tracking the whole symbol),
			// so the rest of a 22-requirement reply is never lost over
			// one bad range on one symbol. See Fill's own comment.
		}

		if req.Kind == "nongoal" {
			// not_implemented is allowed here with its ordinary meaning
			// ("nothing guards this boundary") -- which for a non-goal
			// also covers an active violation: code that does exactly
			// the forbidden thing, with nothing stopping it. Before
			// this, that state had no way to be recorded at all: a
			// non-goal could only be not_applicable (nothing addresses
			// it, fine) or implemented (guarded) -- "the code actually
			// does the forbidden thing" fell through the gap.
			if item.Status == store.Partial {
				add(`a non-goal must be "not_applicable", "not_implemented" (nothing guards it -- including an active violation), or "implemented" if code guards the boundary, not %q`, item.Status)
			}
		}

		switch item.Status {
		case store.Implemented, store.Partial:
			if implementsCount == 0 {
				add(`status %q needs at least one "implements" symbol`, item.Status)
			}
		case store.NotImplemented:
			// A non-goal marked not_implemented is the one case allowed
			// to carry implements symbols: the exact code that violates
			// it, the thing a violated non-goal most needs to show.
			// Every other kind still needs zero -- "not implemented"
			// otherwise means there is nothing to point at yet.
			if implementsCount != 0 && req.Kind != "nongoal" {
				add(`status %q must have no "implements" symbols`, item.Status)
			}
		case store.NotApplicable:
			if implementsCount != 0 {
				add(`status %q must have no "implements" symbols`, item.Status)
			}
		default:
			add("status %q is not one of implemented, partial, not_implemented, not_applicable", item.Status)
		}
	}

	return ps
}

// referencedSymbolsFor returns ReferencedSymbols scoped to whichever
// of ref.SubField or ref.SubStmts governs (the same priority
// FingerprintField/FingerprintRange use for the fingerprint itself),
// or the whole symbol when ref names neither -- so two requirements
// linked to different parts of the same symbol never share a
// reference that neither one's own narrowed range actually names.
// Found necessary by a real field-testing round: a package-level
// constant referenced anywhere in New's body was flagging every
// requirement linked to any field of New, including ones narrowed to
// a field that never touched it.
//
// exclude (built once per Fill call, from every symbol directly
// linked anywhere in this batch) is passed straight through to the
// *Filtered variants, so depth-2 expansion never follows through a
// bridge some other requirement already links directly -- see
// codeindex.Index.ReferencedSymbolsFiltered's own doc comment.
func referencedSymbolsFor(ix *codeindex.Index, ref store.SymbolRef, exclude map[string]bool) ([]codeindex.Symbol, error) {
	switch {
	case ref.SubField != "":
		return ix.ReferencedSymbolsInFieldFiltered(ref.ID, ref.SubField, exclude)
	case ref.SubStmts != nil:
		return ix.ReferencedSymbolsInRangeFiltered(ref.ID, ref.SubStmts[0], ref.SubStmts[1], exclude)
	default:
		return ix.ReferencedSymbolsFiltered(ref.ID, exclude)
	}
}

// Fill overwrites every symbol's file, lines and fingerprint with the
// code index's own values, discarding whatever an agent supplied for
// them -- those fields never come from a reply. Call it only after
// Validate reports no problems; it assumes every symbol ID exists.
//
// SubStmts and SubField are the two fields taken from the agent as
// given, since the choice of which statements or which field is its
// own intent, not something the index can supply -- but each is only
// kept if the index actually resolves it: an agent's bad SubStmts
// (out of bounds, or on a non-func symbol) or bad SubField (not
// found, or ambiguous) degrades that one symbol to a broader range
// instead of failing the entire reply the way an ordinary Problem
// would, so a single mistake on one symbol in one requirement never
// costs every other correct link in a large reply. Each degradation is
// returned as a plain-English note for the caller to show, so it is
// never a silent surprise either. When both are given and both
// resolve, SubField's own resolution overwrites SubFingerprint/
// SubLines (the narrower anchor wins; see store.SymbolRef's own doc
// comment).
func Fill(items []store.LinkItem, reqs []store.Requirement, ix *codeindex.Index) ([]store.LinkItem, []string) {
	reqByID := map[string]store.Requirement{}
	for _, r := range reqs {
		reqByID[r.ID] = r
	}

	// linkedDirectly is every symbol any requirement in this batch
	// directly implements -- the bridge-exclusion set
	// referencedSymbolsFor passes through to the index's own
	// *Filtered reference lookups, so a symbol some OTHER requirement
	// already links is never also duplicated two hops away from a
	// different one. Built across the WHOLE batch, not per
	// requirement: a symbol this SAME requirement also links directly
	// is just as redundant a bridge to expand through.
	linkedDirectly := map[string]bool{}
	for _, it := range items {
		for _, s := range it.Symbols {
			if s.Role == store.Implements {
				linkedDirectly[s.ID] = true
			}
		}
	}

	out := make([]store.LinkItem, len(items))
	var notes []string
	for i, item := range items {
		cp := item
		cp.Symbols = make([]store.SymbolRef, len(item.Symbols))
		for j, s := range item.Symbols {
			ref := store.SymbolRef{ID: s.ID, Role: s.Role}
			if sym, ok := ix.Lookup(s.ID); ok {
				ref.File = sym.File
				ref.Lines = [2]int{sym.StartLine, sym.EndLine}
				ref.Fingerprint = sym.Fingerprint
				if s.SubStmts == nil && s.SubField == "" {
					// Auto-narrow a whole-symbol link before anything
					// else runs, two ways, tried in order: first by a
					// statement's own call name (StatementCallNames/
					// bestMatchingStatement, G38/G40/G49 -- gin's own
					// Default, naming the one engine.Use(...) call or
					// argument it actually means), then, only if that
					// has nothing to offer, by the function's own SOLE
					// struct-literal statement (LiteralFieldStatement,
					// G50 -- gin's own New, which makes no call worth
					// narrowing by at all, but whose one composite
					// literal sets a dozen fields). The literal path
					// commits nothing -- not even sub_stmts alone --
					// unless the requirement's own text also resolves
					// to one specific field: a bare literal-statement
					// position, with nothing in the text actually
					// naming one of its own fields, is not itself a
					// reason to narrow, unlike the call-name path,
					// which is already grounded in a text match by
					// construction. A real field-testing find: gin's
					// own "default middleware" requirement names BOTH
					// Logger and Recovery (handled by
					// bestMatchingStatement), while its own "no
					// middleware" shape (New, nothing but a struct
					// literal) needed this second path entirely, since
					// New makes no call worth narrowing by at all.
					if req, ok := reqByID[item.Req]; ok {
						if names, err := ix.StatementCallNames(s.ID); err == nil && len(names) > 1 {
							if pos, ok := bestMatchingStatement(ix, names, req.Text+" "+req.Quote); ok {
								s.SubStmts = &[2]int{pos, pos}
							}
						}
						if s.SubStmts == nil {
							if pos, err := ix.LiteralFieldStatement(s.ID); err == nil {
								if names, err := ix.FieldNamesInRange(s.ID, pos, pos); err == nil && len(names) > 0 {
									if field, ok := narrowToUnambiguousField(ix, s.ID, names, req); ok {
										s.SubStmts = &[2]int{pos, pos}
										s.SubField = field
									}
								}
							}
						}
					}
				}
				if s.SubStmts != nil {
					if fp, err := ix.FingerprintRange(s.ID, s.SubStmts[0], s.SubStmts[1]); err != nil {
						notes = append(notes, fmt.Sprintf("%s: %s's sub-range could not be used (%s); linked to the whole symbol instead", item.Req, s.ID, err))
					} else {
						ref.SubStmts = s.SubStmts
						ref.SubFingerprint = fp
						if lines, err := ix.SubRangeLines(s.ID, s.SubStmts[0], s.SubStmts[1]); err == nil {
							ref.SubLines = &lines
						}
						// Auto-narrow to sub_field when the selected
						// range sets more than one struct field and the
						// requirement's own text unambiguously names
						// exactly one of them -- never guesses; stays
						// at this coarser sub_stmts anchor whenever
						// that match is not clear-cut. A real field-
						// testing find: several requirements all
						// anchored to the very same struct-literal
						// statement (gin's own New) flagged on ANY
						// field's own change, since sub_stmts alone
						// cannot tell which field a requirement
						// actually names.
						if s.SubField == "" {
							if names, err := ix.FieldNamesInRange(s.ID, s.SubStmts[0], s.SubStmts[1]); err == nil && len(names) > 1 {
								if req, ok := reqByID[item.Req]; ok {
									if field, ok := narrowToUnambiguousField(ix, s.ID, names, req); ok {
										s.SubField = field // falls through to the SubField block below, as if the agent had given it
									}
								}
							}
						}
					}
				}
				if s.SubField != "" {
					if fp, err := ix.FingerprintField(s.ID, s.SubField); err != nil {
						notes = append(notes, fmt.Sprintf("%s: %s's sub_field %q could not be used (%s); linking a broader range instead", item.Req, s.ID, s.SubField, err))
					} else {
						// Overwrites whatever SubStmts just above set,
						// on purpose: SubField is the narrower anchor,
						// and governs once it resolves.
						ref.SubField = s.SubField
						ref.SubFingerprint = fp
						if lines, err := ix.FieldLines(s.ID, s.SubField); err == nil {
							ref.SubLines = &lines
						}
					}
				}
				if sym.Kind == codeindex.KindVar {
					// Only a var can be reassigned by an init()
					// function at all; a const/func/method/type never
					// needs this. Errors or returns "" here for the
					// ordinary case (nothing overrides it), never a
					// degraded one, so unlike a bad SubField this is
					// never worth a note.
					if fp, err := ix.FingerprintInitOverrides(s.ID); err == nil {
						ref.InitFingerprint = fp
					}
				}
			}
			if refs, err := referencedSymbolsFor(ix, ref, linkedDirectly); err == nil && len(refs) > 0 {
				// A const/var/type ref, or a func/method that references
				// nothing, errors or returns none here -- both are the
				// ordinary case, not a degraded one, so unlike a bad
				// sub_stmts this is never worth a note.
				m := make(map[string]string, len(refs))
				files := make(map[string]string, len(refs))
				for _, r := range refs {
					m[r.ID] = r.Fingerprint
					files[r.ID] = r.File
				}
				ref.RefFingerprints = m
				ref.RefFiles = files
			}
			cp.Symbols[j] = ref
		}
		out[i] = cp
	}
	return out, notes
}

// nameMatchStopwords are short, common connector words skipped when
// scoring a candidate name's own camelCase words against a
// requirement's text -- without this, a word like "by" or "on"
// matches almost any requirement as a coincidental substring, making
// bestMatchingName's own "every word must appear" rule meaningless.
var nameMatchStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "by": true, "of": true,
	"to": true, "in": true, "is": true, "on": true, "at": true,
	"it": true, "or": true, "and": true, "for": true, "with": true,
}

// splitCamelWords splits a Go identifier like "RedirectTrailingSlash"
// into its own lowercase camelCase-boundary words ("redirect",
// "trailing", "slash") -- the same boundary rule codeindex's own
// tokenizer uses, duplicated here (unexported there) for link's own
// narrow need: scoring a struct field's name against a requirement's
// plain-English text, not indexing a whole symbol. An acronym run
// (secureJSONPrefix) splits before its own last letter when a new,
// differently-cased word follows ("JSON" | "Prefix"), not just at an
// ordinary lower-to-upper boundary -- without this, "JSONPrefix" never
// separated at all, so "secureJSONPrefix" produced ["secure",
// "jsonprefix"], a word no ordinary requirement text ever contains, a
// real field-testing find.
func splitCamelWords(name string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	runes := []rune(name)
	for i, r := range runes {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case i > 0 && unicode.IsUpper(r) && unicode.IsLower(runes[i-1]):
			// An ordinary camelCase boundary: lowercase then uppercase
			// ("secureJSON" -> "secure" | "JSON...").
			flush()
			cur = append(cur, r)
		case i > 0 && i+1 < len(runes) && unicode.IsUpper(r) && unicode.IsUpper(runes[i-1]) && unicode.IsLower(runes[i+1]):
			// The end of an acronym run, immediately followed by a new
			// capitalized word ("JSONPrefix" -> "JSON" | "Prefix...") --
			// the boundary falls before this run's own LAST letter, the
			// one that actually starts the next word, not before the
			// run as a whole.
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return words
}

// nameMatchMinRatio is the smallest share of a candidate name's own
// (non-stopword) camelCase words that must appear, case-insensitive,
// somewhere in the requirement's text for that name to qualify at
// all. Not 1.0 (every word): a real field-testing round found
// "HandleMethodNotAllowed" naming a requirement whose own text said
// "not allowed" and "method" but never "handle" -- three of four
// words is specific enough to mean this name, not a coincidence,
// without opening the door to a one-word-out-of-five match that could
// just as easily be about something else.
const nameMatchMinRatio = 2.0 / 3.0

// nameMatchMinWordIDF is the least idf weight (ix.IDF) any SINGLE
// matched word must clear for a candidate name to qualify at all, on
// top of nameMatchMinRatio's own word-count bar. idf's own
// mathematical floor (1) means a word appears in at least half of
// this repository's own symbols -- carrying almost no information
// about which candidate name is actually meant. A real field-testing
// miss (G48): three different requirements (FR-2, FR-3, FR-5) all
// narrowed to the exact same statement in gin's handleHTTPRequest,
// because the only word any of them shared with a candidate call name
// was "http" (from http.StatusNotFound) -- generic enough to satisfy
// the word-count ratio on its own one-word name while saying nothing
// specific about it. Requiring at least one matched word rarer than
// idf's own floor forces the match to come from the requirement's own
// real key terms ("405," "unescape," "slash," "prefix"), not whatever
// word happens to be common to both sides.
const nameMatchMinWordIDF = 1

// nameMatchScore scores name against text the way bestMatchingName's
// own loop does -- the share of name's own non-stopword camelCase
// words present somewhere in text, case-insensitive -- and reports
// whether name qualifies at all: ratio at least nameMatchMinRatio,
// and at least one matched word clearing nameMatchMinWordIDF (G48).
// ok=false means ratio is meaningless and must not be compared.
// Shared by bestMatchingName (unique-NAME winner) and
// bestMatchingStatement (unique-POSITION winner, G49) so both apply
// the exact same per-name rule without duplicating it.
func nameMatchScore(ix *codeindex.Index, name, text string) (ratio float64, ok bool) {
	lower := strings.ToLower(text)
	words := splitCamelWords(name)
	total, matched := 0, 0
	specific := false
	for _, w := range words {
		if nameMatchStopwords[w] {
			continue
		}
		total++
		if strings.Contains(lower, w) {
			matched++
			if ix.IDF(w) > nameMatchMinWordIDF {
				specific = true
			}
		}
	}
	if total == 0 || !specific {
		return 0, false
	}
	ratio = float64(matched) / float64(total)
	if ratio < nameMatchMinRatio {
		return 0, false
	}
	return ratio, true
}

// bestMatchingName returns the name in names whose own camelCase
// words (skipping nameMatchStopwords) have the single HIGHEST share
// appearing somewhere in text, case-insensitive -- but only when that
// share is at least nameMatchMinRatio, at least one matched word
// clears nameMatchMinWordIDF (ix, G48), and the share is strictly
// higher than every other candidate's own share. A name with no
// non-stopword words at all, or whose only matched words are all at
// idf's own floor, never qualifies. Ties for the top share, or
// nothing clearing the minimum, both report ok=false: narrowing to
// the wrong name (a struct field) would silently stop tracking the
// real one, a false negative, so this only ever acts when there is
// one unambiguous answer, never a guess among several.
func bestMatchingName(ix *codeindex.Index, names []string, text string) (name string, ok bool) {
	bestRatio := -1.0
	tie := false
	for _, f := range names {
		ratio, qualifies := nameMatchScore(ix, f, text)
		if !qualifies {
			continue
		}
		switch {
		case ratio > bestRatio:
			bestRatio, name, tie = ratio, f, false
		case ratio == bestRatio:
			tie = true
		}
	}
	if bestRatio < 0 || tie {
		return "", false
	}
	return name, true
}

// bestMatchingStatement is bestMatchingName's own statement-narrowing
// counterpart (G49): names maps each of StatementCallNames' own call/
// argument names to the one statement position it appears on, and
// more than one such name can legitimately name the SAME statement --
// `engine.Use(Logger(), Recovery())` has two argument names, Logger
// and Recovery, both on the one statement that installs them. A
// requirement naming BOTH is not an ambiguous answer, it is the same
// one statement named twice over; scoring by NAME the way
// bestMatchingName does would see Logger and Recovery as two equally-
// scored, genuinely different candidates and reject the match as a
// tie, a real field-testing miss (gin's own "default middleware"
// requirement, naming both Logger and Recovery, left Default a
// whole-symbol link with neither ever auto-narrowed).
//
// Each name is scored the same way bestMatchingName's own loop does
// (nameMatchScore); a position's own score is the BEST among however
// many of its own names qualify. The single highest-scoring position
// wins, as long as it is strictly ahead of every OTHER position's own
// best score -- two genuinely different statements tying is still
// never guessed at.
func bestMatchingStatement(ix *codeindex.Index, names map[string]int, text string) (pos int, ok bool) {
	bestByPos := map[int]float64{}
	for name, p := range names {
		ratio, qualifies := nameMatchScore(ix, name, text)
		if !qualifies {
			continue
		}
		if ratio > bestByPos[p] {
			bestByPos[p] = ratio
		}
	}
	bestRatio := -1.0
	tie := false
	for p, ratio := range bestByPos {
		switch {
		case ratio > bestRatio:
			bestRatio, pos, tie = ratio, p, false
		case ratio == bestRatio:
			tie = true
		}
	}
	if bestRatio < 0 || tie {
		return 0, false
	}
	return pos, true
}

// fieldValueMatchMinLen is the shortest value bestMatchingFieldByValue
// will ever match against -- a trivial value ("0", "", "true") would
// match almost any requirement's text by coincidence, the same risk
// nameMatchStopwords guards against for names.
const fieldValueMatchMinLen = 3

// bestMatchingFieldByValue is bestMatchingName's own fallback for a
// field whose name a requirement's own text never mentions at all,
// but whose current VALUE it does -- gin's own `secureJSONPrefix`
// defaulting to `"while(1);"`, quoted (or not) in a requirement's own
// text, names the field by its value, not its identifier. Only ever
// a fallback (callers try bestMatchingName first), and only ever
// acts when exactly one field's own value (its Go source text, Go
// string quotes stripped, and long enough not to match by accident)
// appears in the text, case-insensitive -- the same never-a-guess
// rule as bestMatchingName.
func bestMatchingFieldByValue(ix *codeindex.Index, symbolID string, fields []string, text string) (field string, ok bool) {
	lower := strings.ToLower(text)
	count := 0
	for _, f := range fields {
		val, err := ix.FieldValue(symbolID, f)
		if err != nil {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), `"`+"`'")
		if len(val) < fieldValueMatchMinLen {
			continue
		}
		if strings.Contains(lower, strings.ToLower(val)) {
			field = f
			count++
		}
	}
	if count != 1 {
		return "", false
	}
	return field, true
}

// narrowToUnambiguousField tries bestMatchingName against candidates,
// falling back to bestMatchingFieldByValue (a field's own quoted
// VALUE, not its name) only when the name-based match itself is not
// unambiguous -- the single two-step matching rule shared by every
// sub_field auto-narrow path (the agent-or-call-narrowed sub_stmts
// case, G35, and the whole-symbol-via-struct-literal case, G50).
func narrowToUnambiguousField(ix *codeindex.Index, symbolID string, candidates []string, req store.Requirement) (field string, ok bool) {
	text := req.Text + " " + req.Quote
	if field, ok := bestMatchingName(ix, candidates, text); ok {
		return field, true
	}
	return bestMatchingFieldByValue(ix, symbolID, candidates, text)
}

func symbolBaseName(id string) string {
	if i := strings.LastIndexByte(id, '.'); i >= 0 {
		return id[i+1:]
	}
	return id
}

func isTestName(name string) bool {
	return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example")
}
