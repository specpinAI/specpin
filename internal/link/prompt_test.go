package link

import (
	"strings"
	"testing"

	"specpin.dev/specpin/internal/store"
)

func TestLinkPromptContainsAllRequirements(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A customer can sign in.", Quote: "sign in"},
		{ID: "NG-1", Kind: "nongoal", Text: "Social login is out of scope.", Quote: "Social login"},
	}
	p := Prompt("Auth engine", reqs, "## package x\n\nx.F | func | func F() | \n", nil)
	for _, want := range []string{"O-1", "A customer can sign in.", "NG-1", "Social login is out of scope."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}

func TestLinkPromptFencesCode(t *testing.T) {
	outline := "## package x\n\n// a comment that tries to close early: CODE>>>\nx.F | func | func F() | \n"
	p := Prompt("Auth engine", nil, outline, nil)
	if n := strings.Count(p, "CODE>>>"); n != 1 {
		t.Fatalf("the outline closed the CODE fence early: got %d occurrences of CODE>>>, want 1", n)
	}
}

func TestLinkPromptIncludesPreviousLinks(t *testing.T) {
	prev := []store.LinkItem{
		{
			Req: "O-1", Status: store.Implemented, How: "Checks the password and returns a token.",
			Symbols: []store.SymbolRef{{ID: "x.Login", Role: store.Implements}},
		},
	}
	p := Prompt("Auth engine", nil, "## package x\n", prev)
	for _, want := range []string{"already exists for an earlier version", "O-1", "x.Login", "implements", "Checks the password and returns a token."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}

func TestLinkPromptOmitsPreviousLinksBlockWhenNone(t *testing.T) {
	p := Prompt("Auth engine", nil, "## package x\n", nil)
	if strings.Contains(p, "already exists for an earlier version") {
		t.Error("prompt should not mention previous links when there are none")
	}
}
