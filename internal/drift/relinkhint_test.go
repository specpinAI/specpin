package drift

import (
	"testing"

	"specpin.dev/specpin/internal/store"
)

// Both texts literally mention Check (not just "checked"), so both
// score relevant to the same package and land in the same link batch
// -- a real test-fixture pitfall (M7's batchRequirements splits
// requirements with different relevance scores into separate
// batches, which this file's single fixed-reply setup() cannot
// handle).
var relinkHintReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "Check returns the correct result.", Quote: "Check returns the correct result."},
	{ID: "O-2", Kind: "outcome", Text: "Check should also run in another case.", Quote: "Check should also run in another case."},
}

const relinkHintReply = `{"items":[
	{"req":"O-1","status":"implemented","how":"Checks it.","symbols":[{"id":"x.Check","role":"implements"}]},
	{"req":"O-2","status":"not_implemented","how":"Nothing checks this yet.","symbols":[]}
]}`

// relinkHintPaddedSrc/relinkHintPaddedSrcChanged pad Check with eight
// unrelated symbols (G57): raises "check"'s own idf above
// symbolRelevanceMinWordIDF, since in a bare one-symbol repo "check"
// trivially sits AT idf's own floor (it appears in every symbol there
// is) -- a specificity floor, not a word-overlap one, so the fixture
// needs more symbols in the corpus, not more matching words.
const relinkHintPaddedSrc = "package x\n\n" +
	"func Check() bool { return true }\n\n" +
	"func Pad1() bool { return true }\nfunc Pad2() bool { return true }\n" +
	"func Pad3() bool { return true }\nfunc Pad4() bool { return true }\n" +
	"func Pad5() bool { return true }\nfunc Pad6() bool { return true }\n" +
	"func Pad7() bool { return true }\nfunc Pad8() bool { return true }\n"

const relinkHintPaddedSrcChanged = "package x\n\n" +
	"func Check() bool { return false }\n\n" +
	"func Pad1() bool { return true }\nfunc Pad2() bool { return true }\n" +
	"func Pad3() bool { return true }\nfunc Pad4() bool { return true }\n" +
	"func Pad5() bool { return true }\nfunc Pad6() bool { return true }\n" +
	"func Pad7() bool { return true }\nfunc Pad8() bool { return true }\n"

// TestRelinkHintWhenSiblingFileChanges is the real field-testing ask:
// a not_implemented requirement has no symbols of its own to notice
// drift with, so when its gap actually gets closed, nothing flags it
// on its own -- RelinkHint is the closest available signal (a
// sibling requirement's linked symbol, in a file that changed since
// this doc's link set was approved, shares a real word -- "check" --
// with O-2's own text).
func TestRelinkHintWhenSiblingFileChanges(t *testing.T) {
	// Padded with several unrelated symbols (G57): "check" needs an idf
	// above the specificity floor (symbolRelevanceMinWordIDF) to still
	// count as a real shared word, not just any shared word at all --
	// in a one-symbol repo "check" trivially sits AT that floor (it
	// appears in every symbol there is), which is exactly the
	// unspecific match G57 closes.
	st, r, _ := setup(t, relinkHintPaddedSrc, relinkHintReqs, relinkHintReply)

	r.Write("f.go", relinkHintPaddedSrcChanged)
	r.Commit("change Check")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	o2 := reqByID(t, rep, "O-2")
	if !o2.RelinkHint {
		t.Fatalf("want a relink hint when a sibling's linked file changed, got %+v", o2)
	}
	if o1 := reqByID(t, rep, "O-1"); o1.RelinkHint {
		t.Fatalf("RelinkHint should only ever be set for not_implemented, got %+v", o1)
	}
}

// TestNoRelinkHintWhenSharedWordIsAtTheSpecificityFloor is G57's own
// fix, end to end: in a bare one-symbol repo, "check" sits AT idf's
// own mathematical floor (it appears in every symbol there is) --
// carrying no more real signal than "http" did for link's own
// name-matching (G48). Before G57, SymbolRelevance's own `> 0` bar
// fired a relink hint on this alone; it must not anymore.
func TestNoRelinkHintWhenSharedWordIsAtTheSpecificityFloor(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nfunc Check() bool { return true }\n", relinkHintReqs, relinkHintReply)

	r.Write("f.go", "package x\n\nfunc Check() bool { return false }\n")
	r.Commit("change Check")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if o2 := reqByID(t, rep, "O-2"); o2.RelinkHint {
		t.Fatalf("\"check\" is at idf's own floor here, no more specific than any other word -- want no hint, got %+v", o2)
	}
}

func TestNoRelinkHintWhenNoSiblingFileChanges(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nfunc Check() bool { return true }\n", relinkHintReqs, relinkHintReply)

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if o2 := reqByID(t, rep, "O-2"); o2.RelinkHint {
		t.Fatalf("no file changed since linking; want no relink hint, got %+v", o2)
	}
}

// TestNoRelinkHintWhenUnrelatedFileChanges checks the hint is scoped
// to this doc's own linked files, not any change anywhere in the repo.
func TestNoRelinkHintWhenUnrelatedFileChanges(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nfunc Check() bool { return true }\n", relinkHintReqs, relinkHintReply)

	r.Write("unrelated.go", "package x\n\nfunc Unrelated() {}\n")
	r.Commit("add an unrelated file")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if o2 := reqByID(t, rep, "O-2"); o2.RelinkHint {
		t.Fatalf("an unrelated file changing should not set a relink hint, got %+v", o2)
	}
}

// TestNoRelinkHintWhenChangedSiblingSymbolSharesNoWords is G46's own
// over-firing fix: the old check fired on EVERY not_implemented
// requirement the moment ANY sibling's linked file changed, regardless
// of relevance -- 13 of 18 scenarios in a real field test, common
// enough that a person learns to ignore it. A sibling file changing is
// no longer enough on its own; the changed symbol's own name,
// signature and doc words must share a real word with the
// not_implemented requirement's own text.
func TestNoRelinkHintWhenChangedSiblingSymbolSharesNoWords(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A thing is validated.", Quote: "A thing is validated."},
		{ID: "O-2", Kind: "outcome", Text: "Rate limiting is enforced.", Quote: "Rate limiting is enforced."},
	}
	reply := `{"items":[
		{"req":"O-1","status":"implemented","how":"Validates it.","symbols":[{"id":"x.Validate","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing rate limits anything.","symbols":[]}
	]}`
	st, r, _ := setup(t, "package x\n\nfunc Validate() bool { return true }\n", reqs, reply)

	r.Write("f.go", "package x\n\nfunc Validate() bool { return false }\n")
	r.Commit("change Validate")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if o2 := reqByID(t, rep, "O-2"); o2.RelinkHint {
		t.Fatalf("Validate changing shares no real word with rate limiting -- want no hint, got %+v", o2)
	}
}

// TestRelinkHintFromOmittedSymbolMatchingNotImplementedText is G46's
// other half, the real under-firing miss: brand-new code that nothing
// links to AT ALL (not even a sibling) can still close a
// not_implemented requirement's gap -- the old check only ever looked
// at files a sibling requirement had already linked to, so this case
// got no hint at all.
func TestRelinkHintFromOmittedSymbolMatchingNotImplementedText(t *testing.T) {
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "A thing is validated.", Quote: "A thing is validated."},
		{ID: "O-2", Kind: "outcome", Text: "Rate limiting is enforced.", Quote: "Rate limiting is enforced."},
	}
	reply := `{"items":[
		{"req":"O-1","status":"implemented","how":"Validates it.","symbols":[{"id":"x.Validate","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing rate limits anything.","symbols":[]}
	]}`
	st, r, _ := setup(t, "package x\n\nfunc Validate() bool { return true }\n", reqs, reply)

	r.Write("limiter.go", "package x\n\nfunc RateLimit() bool {\n\tlimit := 10\n\treturn limit > 0\n}\n")
	r.Commit("add a rate limiter")

	rep, err := Verify(st, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if o2 := reqByID(t, rep, "O-2"); !o2.RelinkHint {
		t.Fatalf("a new, uncovered RateLimit should hint at O-2's own gap, got %+v", o2)
	}
}
