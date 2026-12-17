package codeindex

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// DefaultBudget is the character budget Outline uses when
// OutlineOptions doesn't set one. Matches link.budget's documented
// default in config.json.
const DefaultBudget = 60000

// OutlineOptions controls Outline's output.
type OutlineOptions struct {
	// Budget caps Outline's result, in characters (runes). <= 0 means
	// DefaultBudget.
	Budget int
	// Requirements ranks which symbols' full source gets priority
	// within the budget, by word overlap with each symbol's own name,
	// signature and doc comment. Empty ranks by ID instead -- still
	// deterministic, just not relevance-ordered.
	Requirements []string
	// Packages, when non-empty, restricts both the summary and body
	// sections to symbols in exactly these packages, before any
	// ranking or truncation runs -- used by link's batching (M7) to
	// scope one deep-link call to only the packages relevant to a
	// handful of requirements, instead of the whole repository. Empty
	// means every package, exactly as before this field existed.
	Packages []string
}

// Outline renders ix as text for the link prompt: a summary line per
// symbol (grouped by package, packages ordered by relevance to
// Requirements), then as much full source as the budget allows,
// ranked by relevance to Requirements. Among equally-ranked symbols, a
// test's body is included only once every non-test symbol that fits
// already has been.
//
// The summary is capped at half the budget, so a huge repository's
// summary can never crowd out all space for full source; whatever a
// smaller summary doesn't use rolls over to bodies, same as before
// this cap existed. Anything left out -- a package from the summary,
// a symbol's full source from the body -- is counted and named in a
// short note, so the result never silently reads as complete when it
// isn't (found against a real repo at scale: with no cap and no note,
// gin's own summary alone could exceed the whole budget, and the
// result was truncated mid-file with no sign anything was missing).
func Outline(ix *Index, opts OutlineOptions) string {
	budget := opts.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}
	want := wantWords(opts.Requirements)

	symbols := ix.Symbols
	if len(opts.Packages) > 0 {
		keep := map[string]bool{}
		for _, p := range opts.Packages {
			keep[p] = true
		}
		var filtered []Symbol
		for _, s := range symbols {
			if keep[s.Package] {
				filtered = append(filtered, s)
			}
		}
		symbols = filtered
	}

	summary, omittedPkgs, omittedLines := writeSummary(symbols, rankPackagesForBudget(symbols, want, ix.idf), want, ix.idf, budget/2)
	if omittedPkgs > 0 {
		summary += fmt.Sprintf("\n(%d package(s) omitted from the summary above -- the repository is too large for this budget)\n", omittedPkgs)
	}
	if omittedLines > 0 {
		summary += fmt.Sprintf("\n(%d symbol summary line(s) omitted from large packages above -- the repository is too large for this budget)\n", omittedLines)
	}

	var body strings.Builder
	omittedSymbols := 0
	if remaining := budget - runeLen(summary); remaining > 0 {
		for _, s := range rankForBudget(symbols, want, ix.idf) {
			src, err := ix.Source(s.ID)
			if err != nil || src == "" {
				continue
			}
			entry := fmt.Sprintf("\n%s:\n%s\n", s.ID, src)
			if n := runeLen(entry); n <= remaining {
				body.WriteString(entry)
				remaining -= n
			} else {
				omittedSymbols++
			}
		}
	}
	bodyStr := body.String()
	if omittedSymbols > 0 {
		bodyStr += fmt.Sprintf("\n(%d symbol(s)' full source omitted above -- the repository is too large for this budget)\n", omittedSymbols)
	}

	// A hard guarantee regardless of the arithmetic above: the notes
	// themselves could push a tiny budget over the edge, so the
	// complete result is always clamped, at a whole-line boundary,
	// rather than trusting every piece above to have left exactly
	// enough room.
	return truncateAtLine(summary+bodyStr, budget)
}

func runeLen(s string) int { return len([]rune(s)) }

// truncateAtLine returns s unchanged if it already fits within budget
// runes; otherwise the longest prefix of s that both fits and ends at
// a full line, never a partial one -- the exact "truncated mid-file"
// bug field-testing found with the old plain rune-count truncate
// (still used, unchanged, for single-line text like signatures, where
// a mid-line cut is not a new kind of problem).
func truncateAtLine(s string, budget int) string {
	r := []rune(s)
	if len(r) <= budget {
		return s
	}
	cut := string(r[:budget])
	if i := strings.LastIndexByte(cut, '\n'); i >= 0 {
		return cut[:i+1]
	}
	return ""
}

// writeSummary renders one "## package" block per entry in pkgOrder,
// in that order. It tries a package's whole block first -- the common
// case, unchanged from before this fallback existed. When the whole
// block doesn't fit, it falls back to as many of that package's own
// symbol lines as fit, ranked by relevance to want first (so the
// symbols actually needed survive the cut, not whichever happen to
// come first in the file) -- the real fix for a single package bigger
// than the entire summary cap on its own (gin's own main, ~132K
// characters) vanishing entirely rather than being partially visible.
// If not even the header fits, or the header fits but zero lines do,
// the package is omitted entirely: a header with nothing under it
// helps no one.
//
// Returns the text, how many packages were omitted entirely, and how
// many individual symbol lines were omitted from a package that was
// otherwise at least partially shown -- two different situations
// worth naming separately to a person or agent reading the result.
func writeSummary(symbols []Symbol, pkgOrder []string, want map[string]bool, idf map[string]int, limit int) (string, int, int) {
	byPkg := map[string][]Symbol{}
	for _, s := range symbols {
		byPkg[s.Package] = append(byPkg[s.Package], s)
	}

	var b strings.Builder
	used, wrote := 0, false
	omittedPkgs, omittedLines := 0, 0
	for _, pkg := range pkgOrder {
		lines := append([]Symbol{}, byPkg[pkg]...)
		sort.SliceStable(lines, func(i, j int) bool { return scoreSymbol(lines[i], want, idf) > scoreSymbol(lines[j], want, idf) })

		sep := ""
		if wrote {
			sep = "\n"
		}
		header := sep + fmt.Sprintf("## package %s\n\n", pkg)

		var full strings.Builder
		full.WriteString(header)
		for _, s := range lines {
			fmt.Fprintf(&full, "%s | %s | %s | %s\n", s.ID, s.Kind, s.Signature, s.Doc)
		}
		if n := runeLen(full.String()); used+n <= limit {
			// The whole package fits -- include it exactly as before,
			// in its original (not relevance-sorted) order, so a
			// package small enough to fit whole never changes shape.
			b.WriteString(sep)
			fmt.Fprintf(&b, "## package %s\n\n", pkg)
			for _, s := range byPkg[pkg] {
				fmt.Fprintf(&b, "%s | %s | %s | %s\n", s.ID, s.Kind, s.Signature, s.Doc)
			}
			used += n
			wrote = true
			continue
		}

		headerLen := runeLen(header)
		if used+headerLen > limit {
			omittedPkgs++
			continue
		}
		var kept []string
		remaining := limit - used - headerLen
		for _, s := range lines {
			line := fmt.Sprintf("%s | %s | %s | %s\n", s.ID, s.Kind, s.Signature, s.Doc)
			if n := runeLen(line); n <= remaining {
				kept = append(kept, line)
				remaining -= n
			}
		}
		if len(kept) == 0 {
			omittedPkgs++
			continue
		}
		b.WriteString(header)
		for _, l := range kept {
			b.WriteString(l)
		}
		used += headerLen
		for _, l := range kept {
			used += runeLen(l)
		}
		omittedLines += len(lines) - len(kept)
		wrote = true
	}
	return b.String(), omittedPkgs, omittedLines
}

// bestPackageScores returns each package's own top symbol score
// against want, and every package in first-encountered order (a
// stable base for a caller to sort its own way) -- shared by
// rankPackagesForBudget (every package, scored or not) and
// RelevantPackages (only the ones that scored at all).
func bestPackageScores(symbols []Symbol, want map[string]bool, idf map[string]int) (map[string]int, []string) {
	best := map[string]int{}
	seen := map[string]bool{}
	var order []string
	for _, s := range symbols {
		if !seen[s.Package] {
			seen[s.Package] = true
			order = append(order, s.Package)
		}
		// best[s.Package] correctly reads as 0 for a package not yet
		// scored -- seen (not best's own presence) is what tracks
		// whether a package has already been added to order, since a
		// package whose first symbol scores exactly 0 would otherwise
		// never actually create a key in best, and so would look
		// "not yet in order" again on its second symbol too.
		if sc := scoreSymbol(s, want, idf); sc > best[s.Package] {
			best[s.Package] = sc
		}
	}
	return best, order
}

// rankPackagesForBudget orders every package in symbols by its best
// (highest-scoring) symbol's relevance to want, descending, ties
// broken by package path -- so writeSummary cuts the least relevant
// packages first, not whichever happens to sort first alphabetically.
func rankPackagesForBudget(symbols []Symbol, want map[string]bool, idf map[string]int) []string {
	best, order := bestPackageScores(symbols, want, idf)
	sort.Slice(order, func(i, j int) bool {
		if best[order[i]] != best[order[j]] {
			return best[order[i]] > best[order[j]]
		}
		return order[i] < order[j]
	})
	return order
}

// maxRelevantPackages caps RelevantPackages' result -- found necessary
// by a real Kubernetes-scale field test: with no cap, a single
// requirement scored as "relevant" to up to 2,098 of 2,838 packages
// (up to 74% of the whole repository), because word overlap alone,
// even idf-weighted, still gives every package that shares even one
// generic word a positive score and so a place on the list. The cap
// keeps only the packages whose match is genuinely the most specific
// (idf-weighted score, so the top entries are the rare-word matches,
// not an arbitrary slice of a long, mostly-noisy tail).
const maxRelevantPackages = 30

// RelevantPackages returns the packages in ix most relevant to
// reqText's own tokenized words, scored by idf-weighted word overlap
// (scoreSymbol; rare, specific words count for much more than generic
// ones nearly every package's doc comments share), ordered by that
// score descending, ties broken by package path, capped at
// maxRelevantPackages. Empty means no package shares any word with
// reqText at all -- a caller (link's batching, M7) treats that as "no
// real signal," never as "the first package alphabetically," since
// every zero-scoring package would otherwise tie for first place.
func RelevantPackages(ix *Index, reqText string) []string {
	want := wantWords([]string{reqText})
	best, order := bestPackageScores(ix.Symbols, want, ix.idf)
	var relevant []string
	for _, p := range order {
		if best[p] > 0 {
			relevant = append(relevant, p)
		}
	}
	sort.Slice(relevant, func(i, j int) bool {
		if best[relevant[i]] != best[relevant[j]] {
			return best[relevant[i]] > best[relevant[j]]
		}
		return relevant[i] < relevant[j]
	})
	if len(relevant) > maxRelevantPackages {
		relevant = relevant[:maxRelevantPackages]
	}
	return relevant
}

// SymbolRelevance returns ix's own idf-weighted word-overlap score
// (scoreSymbol) between sym's tokenized name, signature and doc words
// and text's own tokenized words -- the same per-symbol relevance
// measure RelevantPackages already uses per-package, exposed here for
// a caller (drift's own non-goal check, G44) that needs it for one
// symbol against one piece of free text, not ranked across a whole
// repository. 0 means no word in common at all.
func SymbolRelevance(ix *Index, sym Symbol, text string) int {
	return scoreSymbol(sym, wantWords([]string{text}), ix.idf)
}

// symbolRelevanceMinWordIDF mirrors link's own nameMatchMinWordIDF
// (G48): a shared word at idf's own mathematical floor (1) means the
// word appears in at least half of every symbol in this repository --
// carrying almost no information that THIS symbol, rather than any
// other, is actually relevant to text. A real field-testing miss
// (G57, gin round 7): drift's own relink-hint mechanism fired on any
// single shared word at all, however generic ("Engine," "New,"
// "default"), the exact specificity gap G48 already closed for link's
// own name-matching.
const symbolRelevanceMinWordIDF = 1

// SymbolRelevanceSpecific is SymbolRelevance's own word overlap, but
// additionally requires at least one shared word to clear
// symbolRelevanceMinWordIDF -- the same specificity bar
// nameMatchScore (link, G48/G53) already applies, exposed here for
// drift's own relink-hint mechanism (relinkHintFromChangedSiblingSymbol,
// relinkHintFromOmittedSymbol), which otherwise only required
// SymbolRelevance > 0: true on any shared word at all, however
// generic.
func SymbolRelevanceSpecific(ix *Index, sym Symbol, text string) bool {
	want := wantWords([]string{text})
	for _, w := range sym.tokens {
		if want[w] && ix.idf[w] > symbolRelevanceMinWordIDF {
			return true
		}
	}
	return false
}

// IDF returns ix's own idf weight (case-insensitive) for a single
// word -- the same per-word rarity weight scoreSymbol/SymbolRelevance
// already sum across a whole symbol's words, exposed per-word for a
// caller (link's own name-matching, G48) that needs to judge how
// specific ONE word is by itself, not score a whole symbol or piece
// of text against another. 0 means w never appears anywhere in this
// Index at all -- not idf's own mathematical floor of 1, which means
// w appears in at least half of every symbol here (bits.Len(total/d)
// is 1 whenever d is at least total/2), the least specific a word
// that exists at all can be.
func (ix *Index) IDF(w string) int {
	return ix.idf[strings.ToLower(w)]
}

// rankForBudget sorts a copy of symbols by relevance to want (idf-
// weighted word overlap, descending), then non-test before test, then
// by ID -- so the result is fully deterministic even when every score
// ties.
func rankForBudget(symbols []Symbol, want map[string]bool, idf map[string]int) []Symbol {
	type scored struct {
		sym   Symbol
		score int
	}
	list := make([]scored, len(symbols))
	for i, s := range symbols {
		list[i] = scored{sym: s, score: scoreSymbol(s, want, idf)}
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.sym.IsTest != b.sym.IsTest {
			return !a.sym.IsTest
		}
		return a.sym.ID < b.sym.ID
	})
	out := make([]Symbol, len(list))
	for i, sc := range list {
		out[i] = sc.sym
	}
	return out
}

// wantWords collects every tokenized word across requirements into a
// set, for scoreSymbol to test membership against.
func wantWords(requirements []string) map[string]bool {
	want := map[string]bool{}
	for _, r := range requirements {
		for _, w := range tokenize(r) {
			want[w] = true
		}
	}
	return want
}

// symbolTokens computes s's own tokenized name, signature and doc
// words -- called exactly once per symbol, in Index.finalize, and
// cached on Symbol.tokens; scoreSymbol is called many times per
// symbol (once per requirement during batching, again per batch
// during outlining, again per comparison inside writeSummary's own
// sort), so retokenizing the same static text on every call does not
// scale: a real 107,000-symbol repository (Kubernetes) spent the
// large majority of a 43-46 second `specpin link --stats` run here.
func symbolTokens(s Symbol) []string {
	return tokenize(symbolName(s.ID) + " " + s.Signature + " " + s.Doc)
}

// scoreSymbol sums idf[w] for every one of s's own tokenized name,
// signature and doc words (s.tokens, precomputed once by
// symbolTokens) that appears in want -- a word nearly every symbol in
// the repository shares (idf near its floor of 1) barely counts; a
// word that appears in only a handful of symbols counts for much
// more. idf is always ix.idf, computed once in finalize for every
// Index this package produces (Build and BuildAt both go through it);
// a nil map (none in practice) would just read as weight 0 for every
// word, never panic.
func scoreSymbol(s Symbol, want map[string]bool, idf map[string]int) int {
	score := 0
	for _, w := range s.tokens {
		if want[w] {
			score += idf[w]
		}
	}
	return score
}

func symbolName(id string) string {
	if i := strings.LastIndexByte(id, '.'); i >= 0 {
		return id[i+1:]
	}
	return id
}

// stopwords are common English function words excluded from
// tokenize's output entirely -- found necessary by RelevantPackages'
// own real-repo verification (M7, K6): unlike Outline's ranking,
// which only ever reorders a list (a stray match on "a" rarely flips
// the overall order), RelevantPackages uses a hard score > 0 cutoff
// to decide whether a package is relevant at all, where even one
// stopword match is enough to wrongly include an entirely unrelated
// package -- confirmed against a real 23-package repository, where
// 15 of 20 genuinely unrelated packages matched purely on words like
// "a" before this existed.
var stopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"be": true, "but": true, "by": true, "can": true, "did": true, "do": true,
	"does": true, "for": true, "from": true, "had": true, "has": true,
	"have": true, "he": true, "her": true, "his": true, "how": true, "i": true,
	"if": true, "in": true, "is": true, "it": true, "its": true, "no": true,
	"not": true, "of": true, "on": true, "or": true, "she": true, "so": true,
	"that": true, "the": true, "their": true, "they": true, "this": true,
	"to": true, "was": true, "we": true, "when": true, "where": true,
	"which": true, "who": true, "why": true, "will": true, "with": true,
	"you": true, "your": true,
	// "s" and "t" are not real words here -- splitting on the
	// apostrophe in a contraction ("user's", "doesn't") leaves them
	// as their own bare-letter tokens, which otherwise matched almost
	// any other doc with a possessive or negation in it.
	"s": true, "t": true,
}

// tokenize lowercases s and splits it into words, additionally breaking
// camelCase/PascalCase identifiers apart (codeTTL -> code, TTL), since
// most of what it tokenizes is Go identifier text, not prose -- then
// drops common English stopwords, which carry no real relevance signal
// but match almost any doc comment's prose.
func tokenize(s string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			w := strings.ToLower(string(cur))
			if !stopwords[w] {
				words = append(words, w)
			}
			cur = cur[:0]
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case i > 0 && unicode.IsUpper(r) && unicode.IsLower(runes[i-1]):
			// a camelCase boundary: lowercase followed by uppercase.
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return words
}
