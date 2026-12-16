package link

import (
	"regexp"
	"strconv"

	"specpin.dev/specpin/internal/store"
)

// BatchStats summarizes one prepared batch's real `codeindex.Outline`
// output -- for `specpin link --stats`, so a later fix's effect on
// prompt size or how much got omitted can be checked against a real
// number instead of re-derived by hand each time (the exact ask
// behind a second round of field-testing against gin: "add a stats
// report so every later step has a number to beat").
type BatchStats struct {
	ReqIDs      []string
	Packages    []string
	PromptChars int
	// OmittedPkgs, OmittedLines and OmittedBodies are parsed from
	// Outline's own plain-English notes rather than a new structured
	// return from codeindex.Outline -- keeps this purely a reporting
	// addition, with no change to Outline's own signature or behavior.
	OmittedPkgs   int
	OmittedLines  int
	OmittedBodies int
}

var (
	omittedPkgsRe   = regexp.MustCompile(`\((\d+) package\(s\) omitted from the summary`)
	omittedLinesRe  = regexp.MustCompile(`\((\d+) symbol summary line\(s\) omitted`)
	omittedBodiesRe = regexp.MustCompile(`\((\d+) symbol\(s\)' full source omitted`)
)

func extractCount(re *regexp.Regexp, s string) int {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Stats returns per-batch statistics for slug's current batches,
// without calling an agent -- the same batches `--print-prompt` would
// show.
func Stats(st *store.Store, slug string, opts Options) ([]BatchStats, error) {
	p, err := prepare(st, slug, opts)
	if err != nil {
		return nil, err
	}
	out := make([]BatchStats, len(p.batches))
	for i, b := range p.batches {
		out[i] = BatchStats{
			ReqIDs:        reqIDs(b.reqs),
			Packages:      b.packages,
			PromptChars:   runeLen(b.prompt),
			OmittedPkgs:   extractCount(omittedPkgsRe, b.prompt),
			OmittedLines:  extractCount(omittedLinesRe, b.prompt),
			OmittedBodies: extractCount(omittedBodiesRe, b.prompt),
		}
	}
	return out, nil
}

func runeLen(s string) int { return len([]rune(s)) }
