package drift

import (
	"fmt"
	"strings"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
)

// CodeComparison is the old and new code for one requirement's linked
// symbols, for showing side by side (the Drift proof screen, U5).
type CodeComparison struct {
	OldCode string `json:"old"`
	NewCode string `json:"new"`
}

// BuildCodeComparison returns reqID's old code (at slug's approved
// link set commit) and current code at root, side by side symbol by
// symbol -- unlike ExplainReport's internal OldCode/NewCode (built to
// give an agent prompt minimal, relevant context, so New omits any
// symbol that did not change), both sides here always cover the same
// set of originally linked symbols, so an unchanged symbol reads the
// same on both sides instead of looking deleted.
func BuildCodeComparison(st *store.Store, root, slug, reqID string) (*CodeComparison, error) {
	d, err := st.Doc(slug)
	if err != nil {
		return nil, err
	}
	baseline := d.Baseline()
	if baseline == nil {
		return nil, fmt.Errorf("%s has no approved baseline yet", slug)
	}
	reqs, err := st.Requirements(slug, baseline.N)
	if err != nil {
		return nil, err
	}
	var req *store.Requirement
	for i := range reqs {
		if reqs[i].ID == reqID {
			req = &reqs[i]
			break
		}
	}
	if req == nil {
		return nil, fmt.Errorf("%s has no requirement %q", slug, reqID)
	}

	ls, all, err := linkfile.Approved(st, d)
	if err != nil {
		return nil, err
	}
	if ls == nil {
		return nil, fmt.Errorf("%s has no approved link set yet", slug)
	}
	items := byReq(all)
	item, ok := items[reqID]
	if !ok {
		return nil, fmt.Errorf("%s's approved link set has no requirement %q", slug, reqID)
	}
	// Built from the WHOLE doc's own approved link set (items already
	// has every requirement, not just reqID's own), the same G54
	// exclusion checkDoc/Ack already build.
	linkedDirectly := map[string]bool{}
	linkedWhole := map[string]bool{}
	for _, it := range items {
		for _, s := range it.Symbols {
			if s.Role == store.Implements {
				linkedDirectly[s.ID] = true
				if s.SubStmts == nil && s.SubField == "" {
					linkedWhole[s.ID] = true
				}
			}
		}
	}

	if ls.Commit == "" {
		return nil, fmt.Errorf("%s's link set has no commit to compare against (it was approved with --dirty on a repo with no history)", slug)
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		return nil, err
	}
	olds := &oldCode{root: root, bases: baseCommits(root, "HEAD", ls, all)}

	var oldParts, newParts []string
	for _, ref := range item.Symbols {
		oldIx, err := olds.at(reqID, ref.ID)
		if err != nil {
			return nil, err
		}
		if ref.SubLines != nil {
			// Already resolved and stored by Fill, same as Lines is --
			// no arithmetic needed here.
			if src, err := oldIx.SourceLines(ref.File, ref.SubLines[0], ref.SubLines[1]); err == nil {
				oldParts = append(oldParts, src)
			}
		} else if src, err := oldIx.Source(ref.ID); err == nil {
			oldParts = append(oldParts, src)
		}

		sr := checkSymbol(ref, ix, linkedDirectly, linkedWhole)
		if sr.State == SymMissing {
			continue
		}
		if sr.SubLines != nil {
			if src, err := ix.SourceLines(sr.File, sr.SubLines[0], sr.SubLines[1]); err == nil {
				newParts = append(newParts, src)
			}
		} else if src, err := ix.Source(sr.ID); err == nil {
			newParts = append(newParts, src)
		}
		// When this symbol's own text is unchanged and what actually
		// drifted is a package-level reference, show that referenced
		// symbol's own old/new code too -- otherwise both sides would
		// read identically here, leaving the real change invisible.
		for _, refID := range sr.ChangedRefs {
			if src, err := oldIx.Source(refID); err == nil {
				oldParts = append(oldParts, src)
			}
			if src, err := ix.Source(refID); err == nil {
				newParts = append(newParts, src)
			}
		}
	}
	return &CodeComparison{
		OldCode: strings.Join(oldParts, "\n\n"),
		NewCode: strings.Join(newParts, "\n\n"),
	}, nil
}
