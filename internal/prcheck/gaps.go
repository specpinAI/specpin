package prcheck

import (
	"fmt"
	"path"
	"strings"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/linkfile"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// gaps lists the functions this branch added or changed that no link names.
// Tests are left out, and so are the paths the project's owner chose to
// ignore. Generated files, testdata/ and vendor/ aren't in the code index.
func (c *Comparison) gaps(rules *remote.Copy) ([]wire.Finding, error) {
	ignored, err := newIgnore(rules.Ignore)
	if err != nil {
		return nil, err
	}
	linked := map[string]bool{}
	for _, l := range c.ours {
		linked[l.ID] = true
	}
	var out []wire.Finding
	for _, s := range c.changedFuncs() {
		if linked[s.ID] || ignored.match(s.File) {
			continue
		}
		f := wire.Finding{Module: c.moduleOf(s.File), Symbol: s.ID, File: s.File, Kind: wire.KindNotCovered, Side: wire.SideChanged, BodyHash: c.checker.Index().BodyHash(s)}
		if _, was := c.baseIx.Lookup(s.ID); was {
			f.Text = Short(s.ID) + " changed and no rule is linked to it"
		} else {
			f.Side, f.Text = wire.SideAdded, Short(s.ID)+" is new and no rule is linked to it"
		}
		out = append(out, f)
	}
	return out, nil
}

// changedFuncs is the functions and methods in the files this branch changed
// whose code is new. One that only got another name or place isn't.
func (c *Comparison) changedFuncs() []codeindex.Symbol {
	changed := map[string]bool{}
	for _, f := range c.changedFiles {
		changed[f] = true
	}
	ix := c.checker.Index()
	var out []codeindex.Symbol
	for _, s := range ix.Symbols {
		if !changed[s.File] || s.IsTest || (s.Kind != codeindex.KindFunc && s.Kind != codeindex.KindMethod) {
			continue
		}
		if old, ok := c.baseIx.Lookup(s.ID); ok && old.Fingerprint == s.Fingerprint {
			continue
		}
		if _, ok := c.baseIx.Lookup(s.ID); !ok && len(c.baseIx.ByFingerprint(s.Fingerprint)) > 0 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// moduleOf guesses the module of a file: the one its links are filed under,
// or those of its folder. "" when that says nothing, or more than one thing.
func (c *Comparison) moduleOf(file string) string {
	for _, same := range []func(string) bool{
		func(f string) bool { return f == file },
		func(f string) bool { return path.Dir(f) == path.Dir(file) },
	} {
		found := map[string]bool{}
		for _, l := range c.ours {
			if l.ID != "" && l.Module != "" && same(l.File) {
				found[l.Module] = true
			}
		}
		if len(found) == 1 {
			for m := range found {
				return m
			}
		}
		if len(found) > 1 {
			return ""
		}
	}
	return ""
}

// notBuilt lists the approved rules that no link names code for. Contract
// rules may be built in another repo, and a non-goal is met by having no code.
// A rule with a link on the target only was either lost here, or this branch
// is behind; then the finding about that link says enough.
func (c *Comparison) notBuilt(rules *remote.Copy) []wire.Finding {
	has := codeFor(c.ours)
	fine := map[string]bool{} // a person approved that there is nothing to link
	for _, l := range c.ours {
		if l.Status == store.NotApplicable {
			fine[l.RuleKey] = true
		}
	}
	had, still := codeFor(c.baseLinks), codeFor(c.theirs)
	var out []wire.Finding
	for _, r := range rules.Rules {
		lost := had[r.Key] && still[r.Key]
		if has[r.Key] || fine[r.Key] || (still[r.Key] && !lost) || r.Contract || r.Kind == wire.KindNonGoal {
			continue
		}
		f := wire.Finding{RuleKey: r.Key, RuleVersion: r.Version, Module: r.Module, Kind: wire.KindNotBuilt, Side: wire.SideAdded,
			Text: r.Key + " has no code linked to it", LostCode: lost}
		if f.LostCode {
			f.Side = wire.SideOnlyOnTarget
			f.Text = fmt.Sprintf("%s has no code linked to it any more. On %s it has", r.Key, c.TargetName)
		}
		out = append(out, f)
	}
	return out
}

// codeFor is the rules that links name code for.
func codeFor(links []linkfile.Link) map[string]bool {
	out := map[string]bool{}
	for _, l := range links {
		if l.ID != "" {
			out[l.RuleKey] = true
		}
	}
	return out
}

// sameName finds the one function elsewhere that is called like a symbol that
// is gone, "" when there is none or it isn't clear which.
func sameName(ix *codeindex.Index, id string) string {
	found := ""
	for _, s := range ix.Symbols {
		if s.ID == id || s.IsTest || tail(s.ID) != tail(id) || (s.Kind != codeindex.KindFunc && s.Kind != codeindex.KindMethod) {
			continue
		}
		if found != "" {
			return ""
		}
		found = s.File
	}
	return found
}

// tail is a symbol's name without its package: Wallet.TopUp, or TopUp.
func tail(id string) string {
	s := Short(id)
	return s[strings.IndexByte(s, '.')+1:]
}
