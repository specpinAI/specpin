package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// Link is one local link to a pulled rule: a linked symbol, or, for a rule
// the agent found no code for, that finding itself (Symbol is "").
type Link struct {
	RuleKey string
	Symbol  string // "example.com/app/wallet.ApproveRefund"
	store.RuleMark

	item, sym int // where it sits in Links.items; sym is -1 without a symbol
}

// Links is the approved links to the pulled rules, read from the store's
// link sets. Everything else a link set holds is kept as it is.
type Links struct {
	All []Link

	doc   *store.Doc
	meta  store.LinkSetMeta
	items []store.LinkItem
}

// LoadLinks reads the approved links to the pulled rules. Before the first
// pull there are none of those, so it offers the links made to local docs
// for rules c also has; they count only once Save is called.
func LoadLinks(st *store.Store, c *Copy) (*Links, error) {
	docs, err := st.Docs()
	if err != nil {
		return nil, err
	}
	l := &Links{}
	for _, d := range docs {
		if d.Slug == store.PulledDoc {
			l.doc = d
		}
	}
	if l.doc == nil || len(l.doc.LinkSets) == 0 {
		if err := l.fromLocalDocs(st, c); err != nil {
			return nil, err
		}
	} else if ls := l.doc.ApprovedLinkSet(); ls != nil {
		l.meta = *ls
		if l.items, err = st.LinkItems(l.doc.Slug, ls.K); err != nil {
			return nil, err
		}
	}
	l.All = List(l.items)
	return l, nil
}

// fromLocalDocs takes over links made before the repo was connected. IDs are
// only unique within a local doc, so a link is taken when the rule's text is
// the same, or when exactly one doc uses that ID.
func (l *Links) fromLocalDocs(st *store.Store, c *Copy) error {
	docs, err := st.LocalDocs()
	if err != nil {
		return err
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
			return err
		}
		items, err := st.LinkItems(d.Slug, ls.K)
		if err != nil {
			return err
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
			mark := store.RuleMark{RuleTextHash: hash(texts[it.Req])}
			it.Symbols = append([]store.SymbolRef(nil), it.Symbols...)
			for i := range it.Symbols {
				it.Symbols[i].RuleMark = mark
			}
			if len(it.Symbols) == 0 {
				it.RuleMark = mark
			}
			byKey[it.Req] = append(byKey[it.Req], found{it, mark.RuleTextHash == r.TextHash})
			if l.meta.ApprovedAt == nil || (ls.ApprovedAt != nil && ls.ApprovedAt.After(*l.meta.ApprovedAt)) {
				l.meta = *ls
			}
		}
	}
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
			l.items = append(l.items, fs[pick].item)
		}
	}
	return nil
}

// List flattens link items into links.
func List(items []store.LinkItem) []Link {
	var out []Link
	for i, it := range items {
		for j, s := range it.Symbols {
			out = append(out, Link{RuleKey: it.Req, Symbol: s.ID, RuleMark: s.RuleMark, item: i, sym: j})
		}
		if len(it.Symbols) == 0 {
			out = append(out, Link{RuleKey: it.Req, RuleMark: it.RuleMark, item: i, sym: -1})
		}
	}
	return out
}

// Save writes l.All back as a new approved link set. Links that are no longer
// in l.All are removed; nothing else about a link changes.
func (l *Links) Save(st *store.Store, now time.Time) error {
	items := make([]store.LinkItem, len(l.items))
	kept := make([]int, len(l.items))
	for i, it := range l.items {
		items[i] = it
		items[i].Symbols = nil
	}
	for _, k := range l.All {
		kept[k.item]++
		if k.sym < 0 {
			items[k.item].RuleMark = k.RuleMark
			continue
		}
		s := l.items[k.item].Symbols[k.sym]
		s.RuleMark = k.RuleMark
		items[k.item].Symbols = append(items[k.item].Symbols, s)
	}
	out := []store.LinkItem{}
	for i, it := range items {
		if kept[i] > 0 {
			if it.Symbols == nil {
				it.Symbols = l.items[i].Symbols // null or [], as it was
			}
			out = append(out, it)
		}
	}
	d, err := st.Doc(store.PulledDoc)
	if err != nil {
		return err
	}
	meta := l.meta
	meta.CreatedAt = now.UTC()
	if v := d.Version(meta.DocVersion); v == nil || len(d.LinkSets) == 0 {
		meta.DocVersion = d.Baseline().N
	}
	return st.AddApprovedLinks(d, out, meta)
}

// Mark updates every link's state against c and returns how many changed:
//   - the rule is gone: orphaned
//   - the rule's wording changed since the link was made: needs recheck, and
//     it stays so until a person rechecks it
//   - the link is older than the connection: with the same wording it takes
//     the rule's version and stays current, otherwise it needs recheck
//   - an orphaned link whose rule comes back needs recheck, because nobody
//     checked it while it was gone
func Mark(links []Link, c *Copy) (changed int) {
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
func (l *Link) Recheck(r wire.Rule) {
	l.RuleMark = store.RuleMark{RuleVersion: r.Version, RuleTextHash: r.TextHash, State: store.LinkCurrent}
}

// hash is the server's hash of a rule's text.
func hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}
