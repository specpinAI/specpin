package drift

import (
	"errors"
	"sync"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
)

// bases knows, for every link, a commit where the code was as the link says.
// The links of a local doc were all approved at one commit. The committed
// links of a connected repo each name their own.
type bases struct {
	all  string // for a link that names none
	link map[[2]string]string
}

// of returns the commit for one link, or "" when this repo has none.
func (b bases) of(req, symbol string) string {
	if c, ok := b.link[[2]string{req, symbol}]; ok {
		return c
	}
	return b.all
}

func (b bases) any() bool {
	for _, c := range b.link {
		if c != "" {
			return true
		}
	}
	return b.all != ""
}

// maxBaseSearch is how many commits of one file baseCommits looks through.
const maxBaseSearch = 50

// baseCommits finds each link's commit in the history of head. A squash or a rebase leaves the one a
// link was approved at out of the history. The latest commit where the linked
// code has the link's fingerprint shows the same code, so that one is used.
func baseCommits(root, head string, ls *store.LinkSetMeta, items []store.LinkItem) bases {
	b := bases{link: map[[2]string]string{}}
	have := map[string]bool{}
	reachable := func(c string) bool {
		ok, seen := have[c]
		if !seen {
			ok = gitx.CommitReachable(root, c)
			have[c] = ok
		}
		return ok
	}
	if ls.Commit != "" && reachable(ls.Commit) {
		b.all = ls.Commit
	}
	fingerprints := map[string]map[string]string{} // commit -> symbol -> fingerprint
	for _, it := range items {
		for _, s := range it.Symbols {
			if s.Commit == "" {
				continue
			}
			c := s.Commit
			if !reachable(c) {
				c = ""
				for _, candidate := range gitx.FileCommits(root, head, s.File, maxBaseSearch) {
					fps := fingerprints[candidate]
					if fps == nil {
						fps = map[string]string{}
						syms, err := codeindex.SymbolsAt(root, candidate)
						if err != nil {
							break
						}
						for _, sym := range syms {
							fps[sym.ID] = sym.Fingerprint
						}
						fingerprints[candidate] = fps
					}
					if fps[s.ID] == s.Fingerprint {
						c = candidate
						break
					}
				}
			}
			b.link[[2]string{it.Req, s.ID}] = c
		}
	}
	return b
}

// errNoOldCode means this repo has no commit to read a link's old code from.
var errNoOldCode = errors.New("the approved commit is not in this repository's history (a shallow checkout?); fetch more history to compare the code")

// oldCode reads the code links were approved against, one index per commit.
type oldCode struct {
	root  string
	bases bases

	mu    sync.Mutex
	built map[string]*codeindex.Index
}

func (o *oldCode) at(req, symbol string) (*codeindex.Index, error) {
	c := o.bases.of(req, symbol)
	if c == "" {
		return nil, errNoOldCode
	}
	return o.build(c)
}

// build reads the code at one commit, once.
func (o *oldCode) build(c string) (*codeindex.Index, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if ix := o.built[c]; ix != nil {
		return ix, nil
	}
	ix, err := codeindex.BuildAt(o.root, c)
	if err != nil {
		return nil, err
	}
	if o.built == nil {
		o.built = map[string]*codeindex.Index{}
	}
	o.built[c] = ix
	return ix, nil
}

// byReq keys items by their requirement.
func byReq(items []store.LinkItem) map[string]store.LinkItem {
	out := map[string]store.LinkItem{}
	for _, it := range items {
		out[it.Req] = it
	}
	return out
}
