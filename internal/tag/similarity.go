package tag

import (
	"sort"
	"strings"

	"specpin.dev/specpin/internal/store"
)

// suspectThreshold is the similarity score at or above which a removed and
// an added requirement are flagged as a possible rewording-and-renumber
// rather than a real replacement.
const suspectThreshold = 0.6

var stopWords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "be": true,
	"to": true, "of": true, "and": true, "or": true, "in": true, "on": true,
	"for": true, "with": true, "after": true, "before": true,
}

func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(Normalize(s)) {
		if !stopWords[w] {
			set[w] = true
		}
	}
	return set
}

// Similarity scores how alike a and b are, after Normalize and dropping
// stop words (numbers are kept: a changed number is exactly the kind of
// edit a renumber check should not paper over).
//
// The plan this implements calls this score "Jaccard similarity", but its
// own worked example -- "after 3 wrong codes the account locks" vs "after
// 5 wrong codes the account is locked" scoring >= 0.6 -- only holds for
// the Dice coefficient (2|A∩B| / (|A|+|B|), giving exactly 0.6); true
// Jaccard (|A∩B| / |A∪B|) gives 0.43 on the same pair. This implements
// Dice to match the worked example and the 0.6 threshold; see the H3
// progress log entry in docs/plan/v0.1.md.
func Similarity(a, b string) float64 {
	sa, sb := wordSet(a), wordSet(b)
	if len(sa) == 0 && len(sb) == 0 {
		return 1
	}
	if len(sa) == 0 || len(sb) == 0 {
		return 0
	}
	inter := 0
	for w := range sa {
		if sb[w] {
			inter++
		}
	}
	return 2 * float64(inter) / float64(len(sa)+len(sb))
}

// SuspectRenumbers compares requirements removed from the baseline with
// ones added in the same tagging, and flags pairs similar enough that the
// agent may have reworded and renumbered a requirement instead of keeping
// its ID stable.
func SuspectRenumbers(prev, cur []store.Requirement) []store.Suspect {
	var removed, added []*store.Requirement
	for _, c := range Diff(prev, cur) {
		switch c.Kind {
		case "removed":
			removed = append(removed, c.Old)
		case "added":
			added = append(added, c.New)
		}
	}
	var out []store.Suspect
	for _, o := range removed {
		for _, n := range added {
			if score := Similarity(o.Text, n.Text); score >= suspectThreshold {
				out = append(out, store.Suspect{Old: o.ID, New: n.ID, Score: score})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Old != out[j].Old {
			return out[i].Old < out[j].Old
		}
		return out[i].New < out[j].New
	})
	return out
}
