package linkfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"

	"specpin.dev/specpin/internal/atomicfile"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/store"
)

// Attribute is the .gitattributes line that makes GitHub fold link changes in
// a pull request. A reviewer can still open them.
const Attribute = Dir + "/** linguist-generated=true"

// Load reads the links as they are in the work tree, sorted.
func Load(root string) ([]Link, error) {
	names, err := onDisk(root)
	if err != nil {
		return nil, err
	}
	return read(names, func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	})
}

// LoadAt reads the links committed at commit. The work tree isn't looked at.
func LoadAt(root, commit string) ([]Link, error) {
	all, err := gitx.FilesAt(root, commit, Dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, n := range all {
		if path.Dir(n) == Dir && path.Ext(n) == ext {
			names = append(names, n)
		}
	}
	return read(names, func(name string) ([]byte, error) { return gitx.ShowFileAt(root, commit, name) })
}

// onDisk lists the files there are, by their path from root.
func onDisk(root string) ([]string, error) {
	es, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(Dir)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range es {
		if e.Type().IsRegular() && filepath.Ext(e.Name()) == ext {
			names = append(names, Dir+"/"+e.Name())
		}
	}
	return names, nil
}

func read(names []string, get func(string) ([]byte, error)) ([]Link, error) {
	var links []Link
	for _, name := range names {
		data, err := get(name)
		if err != nil {
			return nil, err
		}
		ls, err := Parse(name, data)
		if err != nil {
			return nil, err
		}
		links = append(links, ls...)
	}
	sortLinks(links)
	for i := 1; i < len(links); i++ {
		if links[i].RuleKey == links[i-1].RuleKey && links[i].ID == links[i-1].ID {
			return nil, fmt.Errorf("%s has two lines for %s and %s, probably from a merge. Keep one of them", Dir, links[i].RuleKey, nameOf(links[i].ID))
		}
	}
	return links, nil
}

func nameOf(symbol string) string {
	if symbol == "" {
		return "no code"
	}
	return symbol
}

// Saved says what Save did.
type Saved struct {
	Changed bool     // a links file was written or removed
	Notes   []string // for the person, a sentence each
}

// Save makes the files say exactly links. moduleOf gives a rule's module now,
// so a rule that moved takes its links to the other file; for a rule it
// doesn't know (orphaned) the link stays in the file it was in. Files that
// would stay the same aren't touched, and those with nothing left are removed.
func Save(root string, links []Link, moduleOf func(ruleKey string) (module string, ok bool)) (Saved, error) {
	var res Saved
	if _, err := gitx.EnsureSpecpinExcluded(root); err != nil {
		return res, err
	}
	type group struct {
		module string
		links  []Link
	}
	files := map[string]*group{}
	for _, l := range links {
		if m, ok := moduleOf(l.RuleKey); ok {
			l.Module = m
		}
		name := Dir + "/" + Key(l.Module) + ext
		g := files[name]
		if g == nil {
			g = &group{module: l.Module}
			files[name] = g
		}
		g.module = min(g.module, l.Module) // two names can share a file
		g.links = append(g.links, l)
	}
	old, err := onDisk(root)
	if err != nil {
		return res, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		data := Encode(files[name].module, files[name].links)
		have, err := os.ReadFile(p)
		if err == nil && bytes.Equal(bytes.ReplaceAll(have, []byte("\r\n"), []byte("\n")), data) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return res, err
		}
		if err := atomicfile.Write(p, data, 0o644); err != nil {
			return res, err
		}
		res.Changed = true
	}
	for _, name := range old {
		if files[name] != nil {
			continue
		}
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(name))); err != nil {
			return res, err
		}
		res.Changed = true
	}
	if len(names) == 0 {
		return res, nil
	}
	added, err := gitx.EnsureAttribute(root, Attribute)
	if err != nil {
		return res, err
	}
	if added {
		res.Notes = append(res.Notes, "Added a line to .gitattributes, so GitHub folds link changes in pull requests.")
	}
	if res.Changed {
		if gitx.Ignored(root, names[0]) {
			res.Notes = append(res.Notes, "Your .gitignore hides "+Dir+", so teammates and CI won't get these links. Take .specpin out of it.")
		} else {
			add := Dir
			if added {
				add += " .gitattributes"
			}
			res.Notes = append(res.Notes, "Links changed. Commit them with your code: git add "+add)
		}
	}
	return res, nil
}

// Approved returns a doc's approved links: from the committed files for the
// pulled rules, from its newest approved link set for a doc imported here.
// The meta is nil when there are none.
func Approved(st *store.Store, d *store.Doc) (*store.LinkSetMeta, []store.LinkItem, error) {
	if d.Slug != store.PulledDoc {
		ls := d.ApprovedLinkSet()
		if ls == nil {
			return nil, nil, nil
		}
		items, err := st.LinkItems(d.Slug, ls.K)
		return ls, items, err
	}
	links, err := Load(st.Root)
	if err != nil || len(links) == 0 {
		return nil, nil, err
	}
	items := Items(links)
	return committedMeta(st.Root, d, items), items, nil
}

// committedMeta describes the committed links as the one link set they are.
// Its commit is the newest any link was approved at.
func committedMeta(root string, d *store.Doc, items []store.LinkItem) *store.LinkSetMeta {
	m := &store.LinkSetMeta{K: 1, Status: store.LinkApproved, Commit: gitx.Newest(root, commits(items))}
	if b := d.Baseline(); b != nil {
		m.DocVersion = b.N
	}
	return m
}

// commits lists every commit items name, once each, sorted.
func commits(items []store.LinkItem) []string {
	seen := map[string]bool{}
	var out []string
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, it := range items {
		add(it.Commit)
		for _, s := range it.Symbols {
			add(s.Commit)
		}
	}
	sort.Strings(out)
	return out
}

// Replace makes items the approved links to the pulled rules.
func Replace(st *store.Store, d *store.Doc, items []store.LinkItem) (Saved, error) {
	was, err := Load(st.Root)
	if err != nil {
		return Saved{}, err
	}
	file := map[string]string{}
	for _, l := range was {
		file[l.RuleKey] = l.Module
	}
	links := Flatten(items)
	for i := range links {
		links[i].Module = file[links[i].RuleKey]
	}
	moduleOf, err := modules(st, d)
	if err != nil {
		return Saved{}, err
	}
	return Save(st.Root, links, moduleOf)
}

func modules(st *store.Store, d *store.Doc) (func(string) (string, bool), error) {
	byKey := map[string]string{}
	if b := d.Baseline(); b != nil {
		reqs, err := st.Requirements(d.Slug, b.N)
		if err != nil {
			return nil, err
		}
		for _, r := range reqs {
			byKey[r.ID] = r.Module
		}
	}
	return func(key string) (string, bool) { m, ok := byKey[key]; return m, ok }, nil
}
