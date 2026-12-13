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
}

// Outline renders ix as text for the link prompt: a summary line per
// symbol (grouped by package), then as much full source as the budget
// allows, ranked by relevance to Requirements. Among equally-ranked
// symbols, a test's body is included only once every non-test symbol
// that fits already has been.
func Outline(ix *Index, opts OutlineOptions) string {
	budget := opts.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}

	var summary strings.Builder
	writeSummary(&summary, ix.Symbols)
	head := summary.String()
	if remaining := budget - runeLen(head); remaining <= 0 {
		return truncate(head, budget)
	}

	var body strings.Builder
	remaining := budget - runeLen(head)
	for _, s := range rankForBudget(ix.Symbols, opts.Requirements) {
		src, err := ix.Source(s.ID)
		if err != nil || src == "" {
			continue
		}
		entry := fmt.Sprintf("\n%s:\n%s\n", s.ID, src)
		if n := runeLen(entry); n <= remaining {
			body.WriteString(entry)
			remaining -= n
		}
	}
	return head + body.String()
}

func runeLen(s string) int { return len([]rune(s)) }

func writeSummary(b *strings.Builder, symbols []Symbol) {
	last := ""
	first := true
	for _, s := range symbols {
		if s.Package != last {
			if !first {
				b.WriteString("\n")
			}
			fmt.Fprintf(b, "## package %s\n\n", s.Package)
			last, first = s.Package, false
		}
		fmt.Fprintf(b, "%s | %s | %s | %s\n", s.ID, s.Kind, s.Signature, s.Doc)
	}
}

// rankForBudget sorts a copy of symbols by relevance to requirements
// (word overlap, descending), then non-test before test, then by ID --
// so the result is fully deterministic even when every score ties.
func rankForBudget(symbols []Symbol, requirements []string) []Symbol {
	want := map[string]bool{}
	for _, r := range requirements {
		for _, w := range tokenize(r) {
			want[w] = true
		}
	}
	type scored struct {
		sym   Symbol
		score int
	}
	list := make([]scored, len(symbols))
	for i, s := range symbols {
		text := symbolName(s.ID) + " " + s.Signature + " " + s.Doc
		score := 0
		for _, w := range tokenize(text) {
			if want[w] {
				score++
			}
		}
		list[i] = scored{sym: s, score: score}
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

func symbolName(id string) string {
	if i := strings.LastIndexByte(id, '.'); i >= 0 {
		return id[i+1:]
	}
	return id
}

// tokenize lowercases s and splits it into words, additionally breaking
// camelCase/PascalCase identifiers apart (codeTTL -> code, TTL), since
// most of what it tokenizes is Go identifier text, not prose.
func tokenize(s string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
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
