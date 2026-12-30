package remote

import (
	"sort"

	"specpin.dev/specpin/wire"
)

// Change is one rule that is new, changed or retired between two copies.
type Change struct {
	Key     string `json:"key"`
	Text    string `json:"text"` // the new text (the old one for a retired rule)
	OldText string `json:"old_text,omitempty"`
	From    int    `json:"from,omitempty"` // old rule version (changed, retired)
	To      int    `json:"to,omitempty"`   // new rule version (new, changed)
}

// Changes is what pull prints.
type Changes struct {
	New, Changed, Retired []Change
	// Moved counts rules whose module, roles or contract flag changed but
	// whose text didn't: they're in the new copy, nothing to recheck.
	Moved int
}

// Diff compares an old copy (nil on the first pull) with a new one.
// A rule that left this repo's filter (moved to another module) shows as
// retired here: for this repo it is gone, and its links are orphaned.
func Diff(old, nu *Copy) Changes {
	ch := Changes{New: []Change{}, Changed: []Change{}, Retired: []Change{}} // [] in JSON, not null
	prev := map[string]wire.Rule{}
	if old != nil {
		for _, r := range old.Rules {
			prev[r.Key] = r
		}
	}
	seen := map[string]bool{}
	for _, r := range nu.Rules {
		seen[r.Key] = true
		o, ok := prev[r.Key]
		switch {
		case !ok:
			ch.New = append(ch.New, Change{Key: r.Key, Text: r.Text, To: r.Version})
		case o.Version != r.Version || o.TextHash != r.TextHash:
			ch.Changed = append(ch.Changed, Change{Key: r.Key, Text: r.Text, OldText: o.Text, From: o.Version, To: r.Version})
		case o.Module != r.Module || o.Contract != r.Contract || !sameStrings(o.Roles, r.Roles):
			ch.Moved++
		}
	}
	for k, o := range prev {
		if !seen[k] {
			ch.Retired = append(ch.Retired, Change{Key: k, Text: o.Text, From: o.Version})
		}
	}
	for _, l := range [][]Change{ch.New, ch.Changed, ch.Retired} {
		SortByKey(l, func(c Change) string { return c.Key })
	}
	return ch
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// SortByKey sorts xs by the rule key each one has, and keeps the order of
// those with the same key.
func SortByKey[T any](xs []T, key func(T) string) {
	sort.SliceStable(xs, func(i, j int) bool { return LessKey(key(xs[i]), key(xs[j])) })
}

// LessKey orders FR-3 before FR-20: prefix first, then the number.
func LessKey(a, b string) bool {
	pa, na := splitKey(a)
	pb, nb := splitKey(b)
	if pa != pb {
		return pa < pb
	}
	if na != nb {
		return na < nb
	}
	return a < b
}

// Modules lists the modules the copy's rules belong to, by name, with
// project-wide ("") last.
func Modules(c *Copy) []string {
	seen := map[string]bool{}
	var ms []string
	for _, r := range c.Rules {
		if !seen[r.Module] {
			seen[r.Module] = true
			ms = append(ms, r.Module)
		}
	}
	sort.Slice(ms, func(i, j int) bool { return LessModule(ms[i], ms[j]) })
	return ms
}

// LessModule orders modules by name, project-wide ("") last.
func LessModule(a, b string) bool {
	if (a == "") != (b == "") {
		return a != ""
	}
	return a < b
}

// ModuleTitle is the heading for a module's rules.
func ModuleTitle(m string) string {
	if m == "" {
		return projectWide
	}
	return m
}

func splitKey(k string) (string, int) {
	i := len(k)
	for i > 0 && k[i-1] >= '0' && k[i-1] <= '9' {
		i--
	}
	n := 0
	for _, c := range k[i:] {
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			break
		}
	}
	return k[:i], n
}
