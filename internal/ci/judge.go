package ci

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/drift"
	"specpin.dev/specpin/internal/link"
	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/wire"
)

// judgeTimeout is for one function, with the question back if there is one.
var judgeTimeout = 60 * time.Second

// maxUnavailable is how many calls in a row may fail before the server's model
// is taken to be away for this run.
const maxUnavailable = 3

// Server asks specpin's server for what an agent does on a laptop.
type Server struct {
	session *Session
	ix      *codeindex.Index

	mu       sync.Mutex
	noKey    bool // the project has no model key
	failures int  // in a row
}

// NewServer is for the code in ix.
func NewServer(s *Session, ix *codeindex.Index) *Server { return &Server{session: s, ix: ix} }

// The reasons why nothing is asked any more.
var (
	errNoKey = errors.New("no model key")
	errAway  = errors.New("the model can't be reached")
)

// NoKey reports whether the server said that the project has no model key.
func (s *Server) NoKey() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noKey
}

func (s *Server) stopped() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.noKey:
		return errNoKey
	case s.failures >= maxUnavailable:
		return errAway
	}
	return nil
}

// heard notes how a call ended, and makes the error safe to print: a status,
// never what was sent or what the server said about it.
func (s *Server) heard(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.failures = 0
		return nil
	}
	if api.HasCode(err, wire.CodeModelNotConfigured) {
		s.noKey = true
		return errNoKey
	}
	s.failures++
	var ae *api.Error
	switch {
	case errors.As(err, &ae):
		return fmt.Errorf("the server answered %d", ae.Status)
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("no answer in time")
	}
	return errors.New("the server can't be reached")
}

// Judge is drift.Judge through the server. The judged code goes with the code
// of the functions it calls. The model may ask for one more function once.
func (s *Server) Judge(in drift.ExplainInput) (*drift.Explanation, error) {
	if err := s.stopped(); err != nil {
		return nil, err
	}
	if len(in.NewCode) > wire.MaxCode {
		// It has the code of functions called since. Those go as callees too.
		in.NewCode, _ = s.ix.Source(in.Symbol)
	}
	if len(in.OldCode) > wire.MaxCode || len(in.NewCode) > wire.MaxCode {
		return nil, errors.New("the code is too long")
	}
	if len(link.ScanSecrets(in.OldCode+"\n"+in.NewCode)) > 0 {
		return nil, errors.New("the code looks like it has a secret in it, so it wasn't sent")
	}
	ctx, cancel := context.WithTimeout(context.Background(), judgeTimeout)
	defer cancel()
	req := wire.JudgeRequest{
		RuleKey: in.RuleKey, RuleText: in.ReqText, Symbol: in.Symbol, OldCode: in.OldCode, NewCode: in.NewCode,
		How: in.How, Commits: in.CommitSubjects, Identifiers: in.Identifiers,
		Callees: callees(s.ix, in.Symbol), Round: 1, PromptVersion: wire.ExplainPromptVersion, WantDraft: true,
	}
	ans, err := s.ask(ctx, req)
	if err != nil {
		return nil, err
	}
	if ans.Need != "" {
		asked := s.find(in.Symbol, ans.Need)
		req.Asked, req.Round = &asked, 2
		if ans, err = s.ask(ctx, req); err != nil {
			return nil, err
		}
	}
	e := &drift.Explanation{Verdict: drift.Verdict(ans.Verdict), Why: ans.Why, By: "specpin"}
	switch e.Verdict {
	case drift.StillMatches, drift.Unsure:
	case drift.Drifted:
		e.ProposedRule = ans.ProposedRule
	default: // it asked twice, or answered something else
		e.Verdict = drift.Unsure
	}
	if e.Why == "" {
		e.Why = "specpin couldn't tell whether this still matches the rule"
	}
	return e, nil
}

func (s *Server) ask(ctx context.Context, r wire.JudgeRequest) (*wire.JudgeAnswer, error) {
	c, err := s.session.Client(ctx)
	if err != nil {
		return nil, s.heard(err)
	}
	ans, err := c.Judge(ctx, r)
	return ans, s.heard(err)
}

// callees is the code of the functions that symbol calls directly, from this
// repo. Past the caps they go as signatures only, and so does one that looks
// like it has a secret in it.
func callees(ix *codeindex.Index, symbol string) []wire.CodeRef {
	refs, err := ix.DirectReferences(symbol)
	out := []wire.CodeRef{}
	if err != nil {
		return out // a const, say, calls nothing
	}
	full, size := 0, 0
	for _, r := range refs {
		if r.IsTest || (r.Kind != codeindex.KindFunc && r.Kind != codeindex.KindMethod) {
			continue
		}
		code, err := ix.Source(r.ID)
		if err != nil || full == wire.MaxCallees || size+len(code) > wire.MaxCode || len(link.ScanSecrets(code)) > 0 {
			out = append(out, wire.CodeRef{Symbol: r.ID, File: r.File, Code: r.Signature})
			continue
		}
		full, size = full+1, size+len(code)
		out = append(out, wire.CodeRef{Symbol: r.ID, File: r.File, Code: code})
	}
	return out
}

// find looks up the function the judge asked for by the name it used: with or
// without the package, and the judged function's own package first.
func (s *Server) find(judged, name string) wire.CodeRef {
	name = strings.TrimSuffix(strings.TrimSpace(name), "()")
	missing := wire.CodeRef{Symbol: name, NotFound: true}
	own, _ := s.ix.Lookup(judged)
	var found []codeindex.Symbol
	for _, sym := range s.ix.Symbols {
		if sym.IsTest || (sym.Kind != codeindex.KindFunc && sym.Kind != codeindex.KindMethod) {
			continue
		}
		if sym.ID == name || strings.HasSuffix(sym.ID, "/"+name) || strings.HasSuffix(sym.ID, "."+name) {
			if sym.Package == own.Package {
				found = []codeindex.Symbol{sym}
				break
			}
			found = append(found, sym)
		}
	}
	if len(found) != 1 {
		return missing
	}
	code, err := s.ix.Source(found[0].ID)
	if err != nil || len(code) > wire.MaxCode || len(link.ScanSecrets(code)) > 0 {
		return missing
	}
	return wire.CodeRef{Symbol: found[0].ID, File: found[0].File, Code: code}
}

// ---- links ----

// maxConfirmBytes keeps one request to a size the server takes.
const maxConfirmBytes = 400 << 10

// linkTimeout is for one request about many functions.
var linkTimeout = 3 * time.Minute

// Suggest asks which of these functions carry which rules. The first question
// has names, signatures and comments only, and the second the code of the
// functions that may fit. It returns no error for a model that isn't there:
// links are a help, and the check goes on without.
func (s *Server) Suggest(modules []wire.ModuleFunctions) ([]wire.SuggestedLink, error) {
	files := map[string]string{}
	pairs := map[wire.Pair]bool{}
	var order []wire.Pair
	for _, part := range split(modules) {
		for _, m := range part.Modules {
			for _, f := range m.Functions {
				files[f.Symbol] = f.File
			}
		}
		ans, err := call(s, func(ctx context.Context, c *api.Client) (*wire.ShortlistAnswer, error) { return c.Shortlist(ctx, part) })
		if err != nil {
			return nil, err
		}
		for _, p := range ans.Pairs {
			if _, sent := files[p.Symbol]; sent && !pairs[wire.Pair{RuleKey: p.RuleKey, Symbol: p.Symbol}] {
				pairs[wire.Pair{RuleKey: p.RuleKey, Symbol: p.Symbol}] = true
				order = append(order, p)
			}
		}
	}

	var links []wire.SuggestedLink
	for _, req := range s.confirmations(order, files) {
		ans, err := call(s, func(ctx context.Context, c *api.Client) (*wire.ConfirmAnswer, error) { return c.Confirm(ctx, req) })
		if err != nil {
			return nil, err
		}
		for _, l := range ans.Links {
			if !pairs[wire.Pair{RuleKey: l.RuleKey, Symbol: l.Symbol}] {
				continue // only what was asked about
			}
			delete(pairs, wire.Pair{RuleKey: l.RuleKey, Symbol: l.Symbol})
			l.File = files[l.Symbol]
			links = append(links, l)
		}
	}
	sortLinks(links)
	return links, nil
}

func call[T any](s *Server, do func(context.Context, *api.Client) (*T, error)) (*T, error) {
	if err := s.stopped(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), linkTimeout)
	defer cancel()
	c, err := s.session.Client(ctx)
	if err != nil {
		return nil, s.heard(err)
	}
	ans, err := do(ctx, c)
	return ans, s.heard(err)
}

// split cuts the question into requests of at most wire.MaxShortlist
// functions.
func split(modules []wire.ModuleFunctions) []wire.ShortlistRequest {
	var out []wire.ShortlistRequest
	left := 0
	for _, m := range modules {
		fs := m.Functions
		for len(fs) > 0 {
			if left == 0 {
				out = append(out, wire.ShortlistRequest{})
				left = wire.MaxShortlist
			}
			n := min(left, len(fs))
			last := &out[len(out)-1]
			last.Modules = append(last.Modules, wire.ModuleFunctions{Module: m.Module, Functions: fs[:n]})
			fs, left = fs[n:], left-n
		}
	}
	return out
}

// confirmations groups the pairs by function, and puts as many functions with
// their code into one request as it takes.
func (s *Server) confirmations(pairs []wire.Pair, files map[string]string) []wire.ConfirmRequest {
	bySymbol := map[string][]wire.Pair{}
	var symbols []string
	for _, p := range pairs {
		if bySymbol[p.Symbol] == nil {
			symbols = append(symbols, p.Symbol)
		}
		bySymbol[p.Symbol] = append(bySymbol[p.Symbol], p)
	}
	var out []wire.ConfirmRequest
	size := 0
	for _, sym := range symbols {
		code, err := s.ix.Source(sym)
		if err != nil || len(code) > wire.MaxCode || len(link.ScanSecrets(code)) > 0 {
			continue
		}
		if len(out) == 0 || len(out[len(out)-1].Functions) == wire.MaxConfirm || size+len(code) > maxConfirmBytes {
			out, size = append(out, wire.ConfirmRequest{}), 0
		}
		last := &out[len(out)-1]
		last.Functions = append(last.Functions, wire.CodeRef{Symbol: sym, File: files[sym], Code: code})
		last.Pairs = append(last.Pairs, bySymbol[sym]...)
		size += len(code)
	}
	return out
}

func sortLinks(links []wire.SuggestedLink) {
	sort.Slice(links, func(i, j int) bool {
		if links[i].RuleKey != links[j].RuleKey {
			return store.LessKey(links[i].RuleKey, links[j].RuleKey)
		}
		return links[i].Symbol < links[j].Symbol
	})
}
