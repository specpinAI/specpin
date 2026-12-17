package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/testrepo"
)

// TestRelinkHintSuggestsRelinkNotOnlyChanged is the real bug a second
// gin field-test round found: the relink hint used to suggest
// `specpin link <doc> --only changed`, but a not_implemented
// requirement's own text never changed -- that command links nothing.
// The hint must suggest `specpin relink <doc> <ID>` instead, which
// actually works.
func TestRelinkHintSuggestsRelinkNotOnlyChanged(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	// Padded with several unrelated symbols (G57): "check" needs an idf
	// above the specificity floor (codeindex's own
	// symbolRelevanceMinWordIDF) to still count as a real shared word --
	// in a bare one-symbol repo it trivially sits AT that floor (it
	// appears in every symbol there is), the exact unspecific match
	// G57 stopped counting.
	repo.Write("f.go", "package x\n\nfunc Check() bool { return true }\n\n"+
		"func Pad1() bool { return true }\nfunc Pad2() bool { return true }\n"+
		"func Pad3() bool { return true }\nfunc Pad4() bool { return true }\n"+
		"func Pad5() bool { return true }\nfunc Pad6() bool { return true }\n"+
		"func Pad7() bool { return true }\nfunc Pad8() bool { return true }\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	setAgentReply(t, repo, `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"Check returns the correct result.","quote":"Check returns the correct result."},
		{"id":"O-2","kind":"outcome","text":"Check should also run in another case.","quote":"Check should also run in another case."}
	]}`)
	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Doc\n\n- Check returns the correct result.\n- Check should also run in another case.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc")
	mustRun(t, "approve", "doc")

	setAgentReply(t, repo, `{"items":[
		{"req":"O-1","status":"implemented","how":"Checks it.","symbols":[{"id":"x.Check","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing checks this yet.","symbols":[]}
	]}`)
	mustRun(t, "link", "doc")
	mustRun(t, "approve", "doc", "--links")

	repo.Write("f.go", "package x\n\nfunc Check() bool { return false }\n\n"+
		"func Pad1() bool { return true }\nfunc Pad2() bool { return true }\n"+
		"func Pad3() bool { return true }\nfunc Pad4() bool { return true }\n"+
		"func Pad5() bool { return true }\nfunc Pad6() bool { return true }\n"+
		"func Pad7() bool { return true }\nfunc Pad8() bool { return true }\n")
	repo.Commit("change Check")

	out, _ := runVerify(t)
	if !strings.Contains(out, "specpin relink doc O-2") {
		t.Fatalf("want the working relink command suggested, got:\n%s", out)
	}
	if strings.Contains(out, "O-2") && strings.Contains(out, "--only changed") {
		t.Fatalf("must not suggest the dead --only changed command for O-2, got:\n%s", out)
	}
}
