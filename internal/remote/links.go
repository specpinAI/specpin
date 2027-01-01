package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// Link is one link to a pulled rule.
type Link = linkfile.Link

// Links is the approved links to the pulled rules.
type Links struct {
	All []Link

	old bool // older records on this machine still have to be moved to the files
}

// LoadLinks reads the approved links from the committed files. Links from
// before those files existed are added to them, once: those of an earlier
// version, or, before the first pull, those made to local docs for rules c
// also has. A rule the files already have a link for keeps what they say.
// Nothing is written until Save is called.
func LoadLinks(st *store.Store, c *Copy) (*Links, error) {
	all, err := linkfile.Load(st.Root)
	if err != nil {
		return nil, err
	}
	l := &Links{All: all}
	d, err := st.Doc(store.PulledDoc)
	switch {
	case errors.Is(err, store.ErrNoDoc):
		d = nil
	case err != nil:
		return nil, err
	case d.LinksMoved:
		return l, nil
	}
	l.old = true
	var items []store.LinkItem
	if d != nil && len(d.LinkSets) > 0 {
		if ls := d.ApprovedLinkSet(); ls != nil {
			if items, err = st.LinkItems(d.Slug, ls.K); err != nil {
				return nil, err
			}
			setCommit(items, ls.Commit)
		}
	} else if items, err = fromLocalDocs(st, c); err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, k := range all {
		have[k.RuleKey] = true
	}
	for _, k := range linkfile.Flatten(items) {
		if !have[k.RuleKey] {
			l.All = append(l.All, k)
		}
	}
	return l, nil
}

// MoveOld moves links from before the committed files into them. It does
// nothing when that has been done.
func MoveOld(st *store.Store, c *Copy) (linkfile.Saved, error) {
	if d, err := st.Doc(store.PulledDoc); err != nil || d.LinksMoved {
		return linkfile.Saved{}, err
	}
	l, err := LoadLinks(st, c)
	if err != nil {
		return linkfile.Saved{}, err
	}
	Mark(l.All, c, nil)
	return l.Save(st, c)
}

func setCommit(items []store.LinkItem, commit string) {
	for i := range items {
		if len(items[i].Symbols) == 0 {
			items[i].Commit = commit
		}
		for j := range items[i].Symbols {
			items[i].Symbols[j].Commit = commit
		}
	}
}

// fromLocalDocs takes over links made before the repo was connected. IDs are
// only unique within a local doc, so a link is taken when the rule's text is
// the same, or when exactly one doc uses that ID.
func fromLocalDocs(st *store.Store, c *Copy) ([]store.LinkItem, error) {
	docs, err := st.LocalDocs()
	if err != nil {
		return nil, err
	}
	type found struct {
		item store.LinkItem
		same bool
	}
	byKey := map[string][]found{}
	for _, d := range docs {
		ls := d.ApprovedLinkSet()
		if ls == nil {
			continue
		}
		reqs, err := st.Requirements(d.Slug, ls.DocVersion)
		if err != nil {
			return nil, err
		}
		items, err := st.LinkItems(d.Slug, ls.K)
		if err != nil {
			return nil, err
		}
		texts := map[string]string{}
		for _, r := range reqs {
			texts[r.ID] = r.Text
		}
		for _, it := range items {
			r, ok := c.Rule(it.Req)
			if !ok {
				continue
			}
			mark := store.RuleMark{RuleTextHash: hash(texts[it.Req]), Commit: ls.Commit}
			it.Symbols = append([]store.SymbolRef(nil), it.Symbols...)
			for i := range it.Symbols {
				it.Symbols[i].RuleMark = mark
			}
			if len(it.Symbols) == 0 {
				it.RuleMark = mark
			}
			byKey[it.Req] = append(byKey[it.Req], found{it, mark.RuleTextHash == r.TextHash})
		}
	}
	var out []store.LinkItem
	for _, r := range c.Rules {
		fs := byKey[r.Key]
		pick := -1
		for i, f := range fs {
			if f.same {
				pick = i
				break
			}
		}
		if pick < 0 && len(fs) == 1 {
			pick = 0
		}
		if pick >= 0 {
			out = append(out, fs[pick].item)
		}
	}
	return out, nil
}

// Save writes l.All to the committed files, each link in the file of its
// rule's module in c. A link that is no longer in l.All is removed.
func (l *Links) Save(st *store.Store, c *Copy) (linkfile.Saved, error) {
	res, err := linkfile.Save(st.Root, l.All, func(key string) (string, bool) {
		r, ok := c.Rule(key)
		return r.Module, ok
	})
	if err != nil || !l.old {
		return res, err
	}
	// The files have them now. A proposal still waiting stays.
	d, err := st.Doc(store.PulledDoc)
	if err != nil {
		return res, err
	}
	d.LinksMoved = true
	for _, ls := range append([]store.LinkSetMeta{}, d.LinkSets...) {
		if ls.Status == store.LinkApproved {
			if err := st.DropLinkSet(d, ls.K); err != nil {
				return res, err
			}
		}
	}
	l.old = false
	return res, st.SaveDoc(d)
}

// Mark updates every link's state against c and returns how many changed:
//   - the rule is gone: orphaned
//   - the rule's wording changed since the link was made: needs recheck, and
//     it stays so until a person rechecks it
//   - the link is older than the connection: with the same wording it takes
//     the rule's version and stays current, otherwise it needs recheck
//   - an orphaned link whose rule comes back needs recheck, because nobody
//     checked it while it was gone
//
// approved, when set, says that an owner approved the linked code as it is
// now for the rule's current version. Such a link needs no recheck.
func Mark(links []Link, c *Copy, approved func(Link) bool) (changed int) {
	byKey := map[string]wire.Rule{}
	for _, r := range c.Rules {
		byKey[r.Key] = r
	}
	for i := range links {
		l := &links[i]
		before := l.State
		r, ok := byKey[l.RuleKey]
		switch {
		case !ok:
			l.State = store.LinkOrphaned
		case approved != nil && l.RuleVersion != r.Version && approved(*l):
			l.State = store.LinkCurrent
		case l.State == store.LinkOrphaned:
			l.State = store.LinkNeedsRecheck
		case l.State == store.LinkNeedsRecheck:
		case l.RuleVersion == 0 && l.RuleTextHash != "" && l.RuleTextHash == r.TextHash:
			l.RuleVersion, l.State = r.Version, store.LinkCurrent
		case l.RuleVersion != r.Version || (l.RuleTextHash != "" && l.RuleTextHash != r.TextHash):
			// The hash matters when specpin.yaml moved to another project,
			// which counts its versions on its own.
			l.State = store.LinkNeedsRecheck
		default:
			l.State = store.LinkCurrent
		}
		if l.State != before {
			changed++
		}
	}
	return changed
}

// Recheck records that a person confirmed the code still matches the rule's
// current wording.
func Recheck(l *Link, r wire.Rule) {
	l.RuleVersion, l.RuleTextHash, l.State = r.Version, r.TextHash, store.LinkCurrent
}

// hash is the server's hash of a rule's text.
func hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}
