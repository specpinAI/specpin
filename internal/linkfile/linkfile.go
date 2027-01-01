// Package linkfile keeps the approved links of a connected repo in committed
// files, one per module, so a link travels with the code it is about through
// branches and merges:
//
//	.specpin/links/wallet.yaml    the links to the module Wallet's rules
//	.specpin/links/project.yaml   the links to project-wide rules
//
// One link is one line, sorted, so two branches that link different rules
// mostly merge without a conflict.
package linkfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"specpin.dev/specpin/internal/store"
)

const (
	// Dir is where the files are, from the repo's root.
	Dir = store.DirName + "/links"
	ext = ".yaml"
	// Version is the format written. A file with a higher one is refused.
	Version = 1
	// projectKey names the file of the project-wide rules.
	projectKey = "project"
	// moduleProjectKey names the file of a module whose own name gives
	// projectKey.
	moduleProjectKey = "module-project"
)

// Link is one line: a rule and a symbol that carries it. ID is "" when the
// line says that nothing carries the rule yet, or needs to.
type Link struct {
	RuleKey string
	Module  string // the file's module, "" for project-wide
	Status  store.LinkStatus
	How     string
	store.SymbolRef
}

// file and entry are the YAML.
type file struct {
	Version int     `yaml:"version"`
	Module  string  `yaml:"module"`
	Links   []entry `yaml:"links"`
}

type entry struct {
	Rule         string           `yaml:"rule"`
	Symbol       string           `yaml:"symbol"`
	RuleVersion  int              `yaml:"rule_version"`
	RuleTextHash string           `yaml:"rule_text_hash"`
	State        string           `yaml:"state"`
	MadeBy       string           `yaml:"made_by"`
	Status       store.LinkStatus `yaml:"status"`
	How          string           `yaml:"how"`
	Role         store.SymbolRole `yaml:"role"`
	Commit       string           `yaml:"commit"`
	File         string           `yaml:"file"`
	Lines        [2]int           `yaml:"lines"`
	Fingerprint  string           `yaml:"fingerprint"`

	SubStmts                    *[2]int           `yaml:"sub_stmts"`
	SubField                    string            `yaml:"sub_field"`
	SubLines                    *[2]int           `yaml:"sub_lines"`
	SubFingerprint              string            `yaml:"sub_fingerprint"`
	RefFingerprints             map[string]string `yaml:"ref_fingerprints"`
	RefFiles                    map[string]string `yaml:"ref_files"`
	InitFingerprint             string            `yaml:"init_fingerprint"`
	OutsideCallsFingerprint     string            `yaml:"outside_calls_fingerprint"`
	AnchorStmtTotal             int               `yaml:"anchor_stmt_total"`
	SiblingOverridesFingerprint string            `yaml:"sibling_overrides_fingerprint"`
}

// Key is a module's file name without its extension: lower case, with every
// run of anything but a-z and 0-9 turned into one "-". Project-wide rules
// ("") are in "project", so a module called Project is in "module-project". A
// name that loses letters that way gets a few characters of its hash, so two
// such modules don't share a file.
func Key(module string) string {
	if module == "" {
		return projectKey
	}
	var b strings.Builder
	lost, dash := false, false
	for _, r := range strings.ToLower(module) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
			lost = lost || r > 127
		}
	}
	k := b.String()
	if len(k) > 80 {
		k, lost = strings.TrimSuffix(k[:80], "-"), true
	}
	if k == projectKey && !lost {
		return moduleProjectKey
	}
	if lost || k == "" || k == moduleProjectKey || reserved.MatchString(k) {
		sum := sha256.Sum256([]byte(module))
		k = strings.TrimPrefix(k+"-"+hex.EncodeToString(sum[:4]), "-")
	}
	return k
}

// reserved are the names Windows keeps for devices, with any extension.
var reserved = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

// Encode writes one module's file. The order of links doesn't matter.
func Encode(module string, links []Link) []byte {
	links = append([]Link(nil), links...)
	sortLinks(links)
	title := strings.Join(strings.Fields(module), " ")
	if title == "" {
		title = "project-wide rules"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# specpin links for %s. Written by specpin; commit this file.\n", title)
	b.WriteString("# One link per line, so git can merge most changes on its own.\n")
	fmt.Fprintf(&b, "version: %d\nmodule: %s\nlinks:\n", Version, quote(module))
	for _, l := range links {
		b.WriteString("  - {" + strings.Join(fields(l), ", ") + "}\n")
	}
	return []byte(b.String())
}

// fields are a line's "name: value" parts. The first five say what is linked
// to what; those after them are what verify compares the code with, and an
// empty one is left out.
func fields(l Link) []string {
	out := []string{
		"rule: " + quote(l.RuleKey),
		"symbol: " + quote(l.ID),
		fmt.Sprintf("rule_version: %d", l.RuleVersion),
		"rule_text_hash: " + quote(l.RuleTextHash),
		"state: " + stateOrCurrent(l.State),
	}
	add := func(name string, set bool, v any) {
		if set {
			out = append(out, name+": "+quote(v))
		}
	}
	add("made_by", l.MadeBy != "", l.MadeBy)
	add("status", l.Status != "", l.Status)
	add("how", l.How != "", l.How)
	add("role", l.Role != "", l.Role)
	add("commit", l.Commit != "", l.Commit)
	add("file", l.File != "", l.File)
	add("lines", l.Lines != [2]int{}, l.Lines)
	add("fingerprint", l.Fingerprint != "", l.Fingerprint)
	add("sub_stmts", l.SubStmts != nil, l.SubStmts)
	add("sub_field", l.SubField != "", l.SubField)
	add("sub_lines", l.SubLines != nil, l.SubLines)
	add("sub_fingerprint", l.SubFingerprint != "", l.SubFingerprint)
	add("ref_fingerprints", len(l.RefFingerprints) > 0, l.RefFingerprints)
	add("ref_files", len(l.RefFiles) > 0, l.RefFiles)
	add("init_fingerprint", l.InitFingerprint != "", l.InitFingerprint)
	add("outside_calls_fingerprint", l.OutsideCallsFingerprint != "", l.OutsideCallsFingerprint)
	add("anchor_stmt_total", l.AnchorStmtTotal != 0, l.AnchorStmtTotal)
	add("sibling_overrides_fingerprint", l.SiblingOverridesFingerprint != "", l.SiblingOverridesFingerprint)
	return out
}

// quote writes v as JSON, which is YAML too. Maps come out with sorted keys.
func quote(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v) // strings, ints and maps of strings can't fail
	return strings.TrimSuffix(b.String(), "\n")
}

func stateOrCurrent(s string) string {
	if s == "" {
		return store.LinkCurrent
	}
	return s
}

var (
	commitRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	lineRe   = regexp.MustCompile(`line (\d+)`)
	states   = map[string]bool{store.LinkCurrent: true, store.LinkNeedsRecheck: true, store.LinkOrphaned: true}
	statuses = map[store.LinkStatus]bool{"": true, store.Implemented: true, store.Partial: true, store.NotImplemented: true, store.NotApplicable: true}
)

// Parse reads one file. name is what an error calls it.
func Parse(name string, data []byte) ([]Link, error) {
	var head struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &head); err != nil {
		return nil, broken(name, err.Error())
	}
	if head.Version > Version {
		return nil, fmt.Errorf("%s was written by a newer specpin. Update specpin and try again", name)
	}
	if head.Version != Version {
		return nil, broken(name, "")
	}
	var f file
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&f); err != nil {
		return nil, broken(name, err.Error())
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, broken(name, "")
	}
	links := make([]Link, 0, len(f.Links))
	for _, e := range f.Links {
		if e.Rule == "" || !states[stateOrCurrent(e.State)] || !statuses[e.Status] {
			return nil, broken(name, "")
		}
		if e.Commit != "" && !commitRe.MatchString(e.Commit) {
			return nil, broken(name, "") // it is handed to git, so it can't be anything
		}
		links = append(links, Link{
			RuleKey: e.Rule, Module: f.Module, Status: e.Status, How: e.How,
			SymbolRef: store.SymbolRef{
				ID: e.Symbol, Role: e.Role, File: e.File, Lines: e.Lines, Fingerprint: e.Fingerprint,
				SubStmts: e.SubStmts, SubField: e.SubField, SubLines: e.SubLines, SubFingerprint: e.SubFingerprint,
				RefFingerprints: e.RefFingerprints, RefFiles: e.RefFiles, InitFingerprint: e.InitFingerprint,
				OutsideCallsFingerprint: e.OutsideCallsFingerprint, AnchorStmtTotal: e.AnchorStmtTotal,
				SiblingOverridesFingerprint: e.SiblingOverridesFingerprint,
				RuleMark:                    store.RuleMark{RuleVersion: e.RuleVersion, RuleTextHash: e.RuleTextHash, State: stateOrCurrent(e.State), Commit: e.Commit, MadeBy: e.MadeBy},
			},
		})
	}
	return links, nil
}

// broken is what a person reads about a file that doesn't parse: most often
// a merge conflict was left in it.
func broken(name, detail string) error {
	at := ""
	if m := lineRe.FindString(detail); m != "" {
		at = " (" + m + ")"
	}
	return fmt.Errorf("%s can't be read%s. If a merge left a conflict in it, fix that, or check the file out again", name, at)
}

// sortLinks orders links by rule, WAL-3 before WAL-20, then by symbol.
func sortLinks(links []Link) {
	sort.SliceStable(links, func(i, j int) bool {
		if links[i].RuleKey != links[j].RuleKey {
			return store.LessKey(links[i].RuleKey, links[j].RuleKey)
		}
		return links[i].ID < links[j].ID
	})
}

// Flatten is one Link for each symbol of items, and one for each item
// without any.
func Flatten(items []store.LinkItem) []Link {
	var out []Link
	for _, it := range items {
		for _, s := range it.Symbols {
			out = append(out, Link{RuleKey: it.Req, Status: it.Status, How: it.How, SymbolRef: s})
		}
		if len(it.Symbols) == 0 {
			out = append(out, Link{RuleKey: it.Req, Status: it.Status, How: it.How, SymbolRef: store.SymbolRef{RuleMark: it.RuleMark}})
		}
	}
	return out
}

// Items groups links by rule, the way the rest of specpin reads them. Lines
// of one rule can say different things after a merge: the worst status counts,
// and the first explanation that goes with it.
func Items(links []Link) []store.LinkItem {
	links = append([]Link(nil), links...)
	sortLinks(links)
	items := []store.LinkItem{}
	for _, l := range links {
		if len(items) == 0 || items[len(items)-1].Req != l.RuleKey {
			items = append(items, store.LinkItem{Req: l.RuleKey, Status: l.Status, How: l.How, Symbols: []store.SymbolRef{}})
		}
		it := &items[len(items)-1]
		if statusRank[l.Status] > statusRank[it.Status] {
			it.Status, it.How = l.Status, l.How
		}
		if l.ID != "" {
			it.Symbols = append(it.Symbols, l.SymbolRef)
			it.RuleMark = store.RuleMark{}
		} else if len(it.Symbols) == 0 {
			it.RuleMark = l.RuleMark
		}
	}
	return items
}

var statusRank = map[store.LinkStatus]int{store.NotApplicable: 0, store.Implemented: 1, store.Partial: 2, store.NotImplemented: 3}

// Change is what Diff found about one link.
type Change struct {
	Link Link // ours, or theirs when only they have it
	Side string
}

// The sides of a Change, as the server knows them too.
const (
	Added        = "added"
	Changed      = "changed"
	OnlyOnTarget = "only_on_target"
)

// Diff compares our links with the target's, by rule and symbol: what only we
// have, what differs in the rule it was made against or its state, and what
// only the target has.
func Diff(ours, theirs []Link) []Change {
	type id struct{ rule, symbol string }
	at := map[id]Link{}
	for _, l := range theirs {
		at[id{l.RuleKey, l.ID}] = l
	}
	var out []Change
	for _, l := range ours {
		k := id{l.RuleKey, l.ID}
		t, ok := at[k]
		delete(at, k)
		switch {
		case !ok:
			out = append(out, Change{l, Added})
		case l.RuleVersion != t.RuleVersion || l.RuleTextHash != t.RuleTextHash || l.State != t.State:
			out = append(out, Change{l, Changed})
		}
	}
	for _, l := range at {
		out = append(out, Change{l, OnlyOnTarget})
	}
	SortChanges(out)
	return out
}

// SortChanges orders changes by rule, then by symbol.
func SortChanges(cs []Change) {
	sort.SliceStable(cs, func(i, j int) bool {
		a, b := cs[i].Link, cs[j].Link
		if a.RuleKey != b.RuleKey {
			return store.LessKey(a.RuleKey, b.RuleKey)
		}
		return a.ID < b.ID
	})
}
