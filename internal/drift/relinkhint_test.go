package drift

import (
	"testing"

	"specpin.dev/specpin/internal/store"
)

var relinkHintReqs = []store.Requirement{
	{ID: "O-1", Kind: "outcome", Text: "A thing is checked.", Quote: "A thing is checked."},
	{ID: "O-2", Kind: "outcome", Text: "Another thing is checked.", Quote: "Another thing is checked."},
}

const relinkHintReply = `{"items":[
	{"req":"O-1","status":"implemented","how":"Checks it.","symbols":[{"id":"x.Check","role":"implements"}]},
	{"req":"O-2","status":"not_implemented","how":"Nothing checks this yet.","symbols":[]}
]}`

// TestRelinkHintWhenSiblingFileChanges is the real field-testing ask:
// a not_implemented requirement has no symbols of its own to notice
// drift with, so when its gap actually gets closed, nothing flags it
// on its own -- RelinkHint is the closest available signal (a
// sibling requirement's linked file changed since this doc's link set
// was approved).
func TestRelinkHintWhenSiblingFileChanges(t *testing.T) {
	st, r, _ := setup(t, "package x\n\nfunc Check() bool { return true }\n", relinkHintReqs, relinkHintReply)

	r.Write("f.go", "package x\n\nfunc Check() bool { return false }\n")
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
