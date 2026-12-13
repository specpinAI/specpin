package tag

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"specpin.dev/specpin/internal/store"
)

// Prefixes maps each requirement kind to its ID prefix.
var Prefixes = map[string]string{
	"outcome":       "O",
	"functional":    "FR",
	"nonfunctional": "NFR",
	"limit":         "LIM",
	"nongoal":       "NG",
}

var idRe = regexp.MustCompile(`^(O|FR|NFR|LIM|NG)-([1-9][0-9]*)$`)

// Problem is one reason a set of requirements was not accepted.
type Problem struct {
	ID  string // the requirement it is about; "" for the whole set
	Msg string
}

func (p Problem) String() string {
	if p.ID == "" {
		return p.Msg
	}
	return p.ID + ": " + p.Msg
}

var (
	imageRe      = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkRe       = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	refLinkRe    = regexp.MustCompile(`\[([^\]]*)\]\[[^\]]*\]`)
	htmlTagRe    = regexp.MustCompile(`</?[a-zA-Z][a-zA-Z0-9]*[^>]*>`)
	tableSepRe   = regexp.MustCompile(`^[\s|:-]+$`)
	listMarkerRe = regexp.MustCompile(`^(\s*)(?:[-*]|[0-9]+\.)\s+`)
	checkboxRe   = regexp.MustCompile(`^(\s*)\[[ xX]\]\s*`)
)

// normalizeReplacer handles curly quotes, dashes and the leftover
// Markdown punctuation (*, _, `, #, >) once case and entities are settled.
var normalizeReplacer = strings.NewReplacer(
	"‘", "'", "’", "'", "“", `"`, "”", `"`,
	"–", "-", "—", "-", " ", " ",
	"*", "", "_", "", "`", "", "#", "", ">", "",
)

// normalizeMaxPasses bounds the fixed-point loop in Normalize. Stripping
// one layer of markup can reveal another (a heading marker right before a
// checkbox marker, say), so a single pass is not always enough; a handful
// of passes converges for any realistic document, and this cap just keeps
// a pathological input from looping forever.
const normalizeMaxPasses = 20

// Normalize makes two pieces of text comparable when they differ only in
// Markdown marks, HTML, Notion export noise, curly quotes, case or
// spacing. The agent copies quotes out of rendered Markdown, where links,
// tables, callouts and list markers look nothing like the raw source;
// none of that makes it a different quote.
//
// It runs its single-pass logic to a fixed point, so Normalize is always
// idempotent: Normalize(Normalize(s)) == Normalize(s).
func Normalize(s string) string {
	out := normalizeOnce(s)
	for i := 0; i < normalizeMaxPasses; i++ {
		next := normalizeOnce(out)
		if next == out {
			break
		}
		out = next
	}
	return out
}

func normalizeOnce(s string) string {
	s = imageRe.ReplaceAllString(s, "$1")
	s = linkRe.ReplaceAllString(s, "$1")
	s = refLinkRe.ReplaceAllString(s, "$1")
	s = htmlTagRe.ReplaceAllString(s, "")

	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if tableSepRe.MatchString(line) && strings.ContainsAny(line, "|-") {
			lines[i] = ""
			continue
		}
		line = strings.ReplaceAll(line, "|", " ")
		line = listMarkerRe.ReplaceAllString(line, "$1")
		line = checkboxRe.ReplaceAllString(line, "$1")
		lines[i] = line
	}
	s = strings.Join(lines, "\n")

	// Lowercase before decoding entities: HTML entity names are
	// case-sensitive (and some, like "&amp", are valid even without a
	// trailing ";"), so decoding mixed-case text can produce a result
	// that decodes *again*, differently, on a second pass. Normalizing
	// case first keeps Normalize idempotent.
	s = strings.ToLower(s)
	s = html.UnescapeString(s)
	s = normalizeReplacer.Replace(s)

	return strings.Join(strings.Fields(s), " ")
}

// Validate checks proposed requirements against the source text and the
// doc's ID history. prev is the baseline (last approved) set; ever holds
// every ID used in any other stored version.
func Validate(reqs []store.Requirement, source string, prev []store.Requirement, ever map[string]bool) []Problem {
	var ps []Problem
	if len(reqs) == 0 {
		return []Problem{{Msg: "no requirements were found; a doc with nothing checkable cannot be a baseline"}}
	}
	src := Normalize(source)
	prevByID := map[string]store.Requirement{}
	// prevByQuote maps a baseline quote to every ID that carried it. Two
	// baseline requirements can legitimately share one quote (the agent
	// sometimes splits one sentence into two IDs, both pointing at the
	// same words) -- a single-valued map here would silently keep only
	// the last ID written and wrongly reject the other on every re-tag.
	prevByQuote := map[string][]string{}
	for _, r := range prev {
		prevByID[r.ID] = r
		q := Normalize(r.Quote)
		prevByQuote[q] = append(prevByQuote[q], r.ID)
	}
	seen := map[string]bool{}
	for i, r := range reqs {
		label := r.ID
		if label == "" {
			label = fmt.Sprintf("item %d", i+1)
		}
		add := func(msg string, a ...any) { ps = append(ps, Problem{ID: label, Msg: fmt.Sprintf(msg, a...)}) }

		prefix, okKind := Prefixes[r.Kind]
		if !okKind {
			add("kind %q is not one of outcome, functional, nonfunctional, limit, nongoal", r.Kind)
		}
		m := idRe.FindStringSubmatch(r.ID)
		switch {
		case m == nil:
			add("the ID must look like O-1, FR-2, NFR-3, LIM-4 or NG-5")
		case okKind && m[1] != prefix:
			add("a %s requirement takes the prefix %s-, not %s-", r.Kind, prefix, m[1])
		}
		if seen[r.ID] && r.ID != "" {
			add("this ID is used twice")
		}
		seen[r.ID] = true

		text := strings.TrimSpace(r.Text)
		if text == "" {
			add("the text is empty")
		} else if utf8.RuneCountInString(text) > 300 {
			add("the text is longer than 300 characters; split it into separate requirements")
		}
		q := Normalize(r.Quote)
		switch {
		case q == "":
			add("the quote is empty; copy the words from the doc that state this requirement")
		case !strings.Contains(src, q):
			add("the quote does not appear in the doc; copy the words exactly, without rewording")
		case len(strings.Fields(q)) < 4 && strings.Count(src, q) > 1:
			add("the quote is too short to show where this came from; copy a longer run of words")
		}

		if ids, ok := prevByQuote[q]; ok && q != "" && !slices.Contains(ids, r.ID) {
			if len(ids) == 1 {
				add("this is the same text as %s in the approved version; keep the ID %s", ids[0], ids[0])
			} else {
				add("this is the same text as %s in the approved version; keep one of those IDs", strings.Join(ids, " or "))
			}
		}
		if _, inPrev := prevByID[r.ID]; ever[r.ID] && !inPrev {
			add("%s was used before and retired; give this requirement the next free number", r.ID)
		}
	}
	return ps
}

// NextFree returns the next unused number for each prefix, given every ID
// ever used.
func NextFree(ever map[string]bool) map[string]int {
	next := map[string]int{}
	for _, p := range Prefixes {
		next[p] = 1
	}
	for id := range ever {
		m := idRe.FindStringSubmatch(id)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		if n+1 > next[m[1]] {
			next[m[1]] = n + 1
		}
	}
	return next
}

// Parse pulls the requirements out of an agent's reply. Agents wrap JSON in
// prose or code fences however they are asked, so this accepts a fenced
// block, a bare object, or a bare array.
func Parse(reply string) ([]store.Requirement, error) {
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
	var obj struct {
		Requirements []store.Requirement `json:"requirements"`
	}
	if s, e := strings.IndexByte(body, '{'), strings.LastIndexByte(body, '}'); s >= 0 && e > s {
		if err := json.Unmarshal([]byte(body[s:e+1]), &obj); err == nil && obj.Requirements != nil {
			return obj.Requirements, nil
		}
	}
	if s, e := strings.IndexByte(body, '['), strings.LastIndexByte(body, ']'); s >= 0 && e > s {
		var arr []store.Requirement
		if err := json.Unmarshal([]byte(body[s:e+1]), &arr); err == nil {
			return arr, nil
		}
	}
	return nil, errors.New(`the reply has no JSON with a "requirements" list`)
}

// Change describes how one requirement differs from the baseline.
type Change struct {
	Kind string             `json:"kind"` // "added", "changed", "removed", "same"
	Old  *store.Requirement `json:"old,omitempty"`
	New  *store.Requirement `json:"new,omitempty"`
}

// Diff compares requirements by ID.
func Diff(prev, cur []store.Requirement) []Change {
	old := map[string]*store.Requirement{}
	for i := range prev {
		old[prev[i].ID] = &prev[i]
	}
	var out []Change
	inCur := map[string]bool{}
	for i := range cur {
		r := &cur[i]
		inCur[r.ID] = true
		o, ok := old[r.ID]
		switch {
		case !ok:
			out = append(out, Change{Kind: "added", New: r})
		case Normalize(o.Text) != Normalize(r.Text) || Normalize(o.Quote) != Normalize(r.Quote):
			out = append(out, Change{Kind: "changed", Old: o, New: r})
		default:
			out = append(out, Change{Kind: "same", Old: o, New: r})
		}
	}
	for i := range prev {
		if !inCur[prev[i].ID] {
			out = append(out, Change{Kind: "removed", Old: &prev[i]})
		}
	}
	return out
}
