package link

import (
	"fmt"
	"strings"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// Problem is one reason a proposed link set was not accepted.
type Problem struct {
	Req string // the requirement it is about; "" for the whole set
	Msg string
}

func (p Problem) String() string {
	if p.Req == "" {
		return p.Msg
	}
	return p.Req + ": " + p.Msg
}

const maxHowLen = 400

// Validate checks a proposed link set against reqs (the requirements it
// must cover, each exactly once) and ix (the only place a symbol ID may
// come from).
func Validate(items []store.LinkItem, reqs []store.Requirement, ix *codeindex.Index) []Problem {
	var ps []Problem
	reqByID := map[string]store.Requirement{}
	for _, r := range reqs {
		reqByID[r.ID] = r
	}

	seenReq := map[string]int{}
	for _, item := range items {
		seenReq[item.Req]++
	}
	for id := range reqByID {
		if seenReq[id] == 0 {
			ps = append(ps, Problem{Req: id, Msg: "this requirement was not linked"})
		}
	}

	for _, item := range items {
		add := func(msg string, a ...any) {
			ps = append(ps, Problem{Req: item.Req, Msg: fmt.Sprintf(msg, a...)})
		}
		req, known := reqByID[item.Req]
		if !known {
			add("not a requirement of this doc version")
			continue
		}
		if seenReq[item.Req] > 1 {
			add("listed more than once")
		}

		how := strings.TrimSpace(item.How)
		switch {
		case how == "":
			add(`"how" is empty; say in plain English what carries this requirement`)
		case len([]rune(how)) > maxHowLen:
			add(`"how" is longer than %d characters`, maxHowLen)
		}

		implementsCount := 0
		seenSym := map[string]bool{}
		for _, s := range item.Symbols {
			if seenSym[s.ID] {
				add("%s is listed twice for this requirement", s.ID)
			}
			seenSym[s.ID] = true

			sym, ok := ix.Lookup(s.ID)
			if !ok {
				add("%s is not a known symbol", s.ID)
				continue
			}
			switch s.Role {
			case store.Implements:
				if sym.IsTest {
					add(`%s is a test, so it cannot have role "implements"`, s.ID)
				} else {
					implementsCount++
				}
			case store.Verifies:
				if !sym.IsTest || !isTestName(symbolBaseName(s.ID)) {
					add(`%s is not a test (Test…, Fuzz… or Example… in a _test.go file), so it cannot have role "verifies"`, s.ID)
				}
			default:
				add("%s has an unknown role %q", s.ID, s.Role)
			}

			// sub_lines' own rules (func/method only, in range, whole
			// statements) all live in FingerprintRange; reusing its
			// error here instead of re-checking them keeps there being
			// exactly one place that decides what a valid range is.
			if s.SubLines != nil {
				if _, err := ix.FingerprintRange(s.ID, s.SubLines[0], s.SubLines[1]); err != nil {
					add("%s", err)
				}
			}
		}

		if req.Kind == "nongoal" {
			switch item.Status {
			case store.Partial, store.NotImplemented:
				add(`a non-goal must be "not_applicable", or "implemented" if code guards the boundary, not %q`, item.Status)
			}
		}

		switch item.Status {
		case store.Implemented, store.Partial:
			if implementsCount == 0 {
				add(`status %q needs at least one "implements" symbol`, item.Status)
			}
		case store.NotImplemented, store.NotApplicable:
			if implementsCount != 0 {
				add(`status %q must have no "implements" symbols`, item.Status)
			}
		default:
			add("status %q is not one of implemented, partial, not_implemented, not_applicable", item.Status)
		}
	}

	return ps
}

// Fill overwrites every symbol's file, lines and fingerprint with the
// code index's own values, discarding whatever an agent supplied for
// them -- those three fields never come from a reply. SubLines is kept
// as the agent gave it (the chosen range is its own intent, not
// something the index can supply), but SubFingerprint is always
// computed fresh here too, never trusted from a reply. Call it only
// after Validate reports no problems; it assumes every symbol ID
// exists and every SubLines range is valid.
func Fill(items []store.LinkItem, ix *codeindex.Index) []store.LinkItem {
	out := make([]store.LinkItem, len(items))
	for i, item := range items {
		cp := item
		cp.Symbols = make([]store.SymbolRef, len(item.Symbols))
		for j, s := range item.Symbols {
			ref := store.SymbolRef{ID: s.ID, Role: s.Role}
			if sym, ok := ix.Lookup(s.ID); ok {
				ref.File = sym.File
				ref.Lines = [2]int{sym.StartLine, sym.EndLine}
				ref.Fingerprint = sym.Fingerprint
				if s.SubLines != nil {
					ref.SubLines = s.SubLines
					if fp, err := ix.FingerprintRange(s.ID, s.SubLines[0], s.SubLines[1]); err == nil {
						ref.SubFingerprint = fp
					}
				}
			}
			cp.Symbols[j] = ref
		}
		out[i] = cp
	}
	return out
}

func symbolBaseName(id string) string {
	if i := strings.LastIndexByte(id, '.'); i >= 0 {
		return id[i+1:]
	}
	return id
}

func isTestName(name string) bool {
	return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example")
}
