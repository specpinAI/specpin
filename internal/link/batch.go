package link

import (
	"sort"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// maxBatchSize caps how many requirements one deep-link call covers --
// a constant, not user-facing, chosen to keep one agent reply's own
// complexity bounded regardless of how many requirements share a
// relevant area of a large repository.
const maxBatchSize = 20

// perReqBudget is how many characters of codeindex.Outline one
// requirement is worth, used to scale a batch's own budget by how
// many requirements it actually holds (link.go), rather than always
// reaching for the repository-wide default -- found necessary by a
// real gin relink sending ~60,000 characters for a single
// requirement with nothing to narrow its scope.
const perReqBudget = 8000

// batchBudget returns the codeindex.Outline budget for a batch of
// numReqs requirements: scaled by how many requirements it actually
// holds, capped at the repository-wide default. A one-requirement
// batch (falling into batchRequirements' unscoped bucket, no
// packages to narrow by) gets roughly perReqBudget instead of the
// full default -- found necessary by a real gin relink sending
// ~60,000 characters for a single requirement. A full,
// many-requirement batch is unaffected: perReqBudget*numReqs exceeds
// DefaultBudget well before maxBatchSize is reached, so this still
// returns DefaultBudget, same as before this existed.
func batchBudget(numReqs int) int {
	return min(codeindex.DefaultBudget, perReqBudget*numReqs)
}

// batch is one deep-link call's worth of requirements, scoped to
// specific packages -- nil packages means unscoped: the full-repo,
// budget-capped outline, the same behavior as before batching existed.
type batch struct {
	reqs     []store.Requirement
	packages []string
}

// batchRequirements groups reqs into deterministic batches, with no
// agent call involved in deciding them: each requirement is bucketed
// by its own single most relevant package
// (codeindex.RelevantPackages's first entry), then chunked into
// groups of at most maxBatchSize. A requirement with no package
// scoring any lexical overlap falls into one shared, unscoped batch
// that later gets the full repository outline -- a weak match never
// loses coverage, only the scaling benefit.
//
// A batch's own packages are the union of every package any of its
// member requirements finds relevant, not just the bucket's primary
// pick, so a requirement's secondary relevant packages still show up
// once it's decided which call it belongs to.
//
// Deterministic regardless of reqs' input order: bucket keys are
// sorted by package path, requirements within a bucket are sorted by
// ID, and chunking is positional.
func batchRequirements(reqs []store.Requirement, ix *codeindex.Index) []batch {
	relByReq := map[string][]string{}
	for _, r := range reqs {
		relByReq[r.ID] = codeindex.RelevantPackages(ix, r.Text)
	}

	byPrimary := map[string][]store.Requirement{}
	var primaries []string
	var unscoped []store.Requirement
	for _, r := range reqs {
		rel := relByReq[r.ID]
		if len(rel) == 0 {
			unscoped = append(unscoped, r)
			continue
		}
		primary := rel[0]
		if _, ok := byPrimary[primary]; !ok {
			primaries = append(primaries, primary)
		}
		byPrimary[primary] = append(byPrimary[primary], r)
	}
	sort.Strings(primaries)

	var batches []batch
	for _, pkg := range primaries {
		group := append([]store.Requirement{}, byPrimary[pkg]...)
		sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
		for i := 0; i < len(group); i += maxBatchSize {
			end := i + maxBatchSize
			if end > len(group) {
				end = len(group)
			}
			chunk := group[i:end]
			pkgSet := map[string]bool{}
			for _, r := range chunk {
				for _, p := range relByReq[r.ID] {
					pkgSet[p] = true
				}
			}
			var pkgs []string
			for p := range pkgSet {
				pkgs = append(pkgs, p)
			}
			sort.Strings(pkgs)
			batches = append(batches, batch{reqs: chunk, packages: pkgs})
		}
	}
	if len(unscoped) > 0 {
		sort.Slice(unscoped, func(i, j int) bool { return unscoped[i].ID < unscoped[j].ID })
		batches = append(batches, batch{reqs: unscoped, packages: nil})
	}
	return batches
}
