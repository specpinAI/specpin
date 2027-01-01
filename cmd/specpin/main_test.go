package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"specpin.dev/specpin/internal/agent/agenttest"
	"specpin.dev/specpin/internal/testrepo"
)

// TestFakeAgentHelper lets this package's test binary act as a fake agent;
// see internal/agent/agenttest. It does nothing in an ordinary test run.
func TestFakeAgentHelper(t *testing.T) { agenttest.Helper(t) }

// The full flow a developer runs, with a fake agent standing in for
// Claude so the test needs no network, no account, and no shell.
func TestCLIFlow(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	repo.Commit("first")

	wd, _ := os.Getwd()
	examples := filepath.Join(wd, "..", "..", "examples")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	sh := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := run(args, &out, &errb); err != nil {
			t.Fatalf("specpin %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	expect := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("output is missing %q:\n%s", w, got)
			}
		}
	}

	expect(sh("init"), "Set up", "never committed")
	expect(sh("init"), "already set up")
	ex, _ := os.ReadFile(filepath.Join(repo.Dir, ".git", "info", "exclude"))
	if strings.Count(string(ex), "\n.specpin/*\n") != 1 {
		t.Fatalf("exclude file:\n%s", ex)
	}
	status := repo.Status()
	if status != "" {
		t.Fatalf("init changed the work tree:\n%s", status)
	}

	// Point the agent at the fake-agent harness instead of a real CLI.
	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, fakeReply)}
	b, _ = json.Marshal(cfg)
	os.WriteFile(cfgPath, b, 0o644)

	expect(sh("import", filepath.Join(examples, "passwordless-login.md")), `Imported "Passwordless login" as passwordless-login, v1`)
	expect(sh("docs"), "passwordless-login", "none yet", "v1 imported")
	expect(sh("tag", "passwordless-login", "--print-prompt"), "<<<SOURCE", "6-digit code")
	expect(sh("tag", "passwordless-login"), "Claude found 3 requirements", "O-2", "specpin approve")
	expect(sh("show", "passwordless-login", "--quotes"), "waiting for approval", `from the doc: "Codes stop working 5 minutes after they are sent"`)
	expect(sh("approve", "passwordless-login"), "v1 is now the baseline", "The code was at commit")
	expect(sh("show", "passwordless-login"), "approved", "at commit")
	expect(sh("import", filepath.Join(examples, "passwordless-login.md")), "unchanged since v1")
	expect(sh("import", filepath.Join(examples, "passwordless-login-v2.md"), "--doc", "passwordless-login"), "v2", "baseline stays v1")
	expect(sh("docs"), "v1", "v2 imported")

	var out bytes.Buffer
	if err := run([]string{"tag", "nope"}, &out, &out); err == nil {
		t.Fatal("tag of a missing doc should fail")
	}
	if err := run([]string{"frobnicate"}, &out, &out); err == nil {
		t.Fatal("unknown command should fail")
	}
}

// TestImportMatchesByTitle covers the Notion re-export case H2 exists
// for: a page exported twice lands in different files with unrelated
// names, but the same title, and should still be one doc. v1 must be
// approved first, or the second import would just replace its unapproved
// draft instead of adding a version.
func TestImportMatchesByTitle(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	sh := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := run(args, &out, &errb); err != nil {
			t.Fatalf("specpin %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	sh("init")

	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	reply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code","section":"Outcomes"}]}`
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, reply)}
	b, _ = json.Marshal(cfg)
	os.WriteFile(cfgPath, b, 0o644)

	dir := t.TempDir()
	v1 := filepath.Join(dir, "Passwordless login.md")
	v2 := filepath.Join(dir, "export-2026-12-09-passwordless.md")
	os.WriteFile(v1, []byte("# Passwordless login\n\n## Outcomes\n\n- A customer can sign in with a 6-digit code.\n"), 0o644)
	os.WriteFile(v2, []byte("# Passwordless login\n\n## Outcomes\n\n- A customer can sign in with a 6-digit code.\n- A code expires after 5 minutes.\n"), 0o644)

	checkGolden(t, "import_matches_by_title_v1", sh("import", v1))
	sh("tag", "passwordless-login")
	checkGolden(t, "import_matches_by_title_approve", sh("approve", "passwordless-login"))
	checkGolden(t, "import_matches_by_title_v2", sh("import", v2))
	checkGolden(t, "import_matches_by_title_docs", sh("docs"))
}

// TestImportNewFlag checks that --new opts out of title matching.
func TestImportNewFlag(t *testing.T) {
	repo := testrepo.New(t)
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	v1 := filepath.Join(dir, "Passwordless login.md")
	v2 := filepath.Join(dir, "export-2026-12-09-passwordless.md")
	os.WriteFile(v1, []byte("# Passwordless login\n\nA customer signs in with a code.\n"), 0o644)
	os.WriteFile(v2, []byte("# Passwordless login\n\nA different document, same title.\n"), 0o644)

	var out bytes.Buffer
	if err := run([]string{"import", v1}, &out, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"import", v2, "--new"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Matched the existing doc") {
		t.Fatalf("--new should not match by title:\n%s", out.String())
	}
	out.Reset()
	if err := run([]string{"docs"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "Passwordless login"); n != 2 {
		t.Fatalf("want 2 separate docs titled Passwordless login, got:\n%s", out.String())
	}
}

func TestApproveRefusesDirty(t *testing.T) {
	repo := testrepo.New(t)
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	sh := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := run(args, &out, &errb); err != nil {
			t.Fatalf("specpin %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	sh("init")

	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	reply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code"}]}`
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, reply)}
	b, _ = json.Marshal(cfg)
	os.WriteFile(cfgPath, b, 0o644)

	doc := filepath.Join(t.TempDir(), "doc.md")
	os.WriteFile(doc, []byte("# Doc\n\n- A customer can sign in with a 6-digit code.\n"), 0o644)
	sh("import", doc)
	sh("tag", "doc")

	// Dirty a tracked file without committing it.
	repo.Write("main.go", "package main\n// uncommitted\n")

	var out bytes.Buffer
	err := run([]string{"approve", "doc"}, &out, &out)
	if err == nil {
		t.Fatal("approve should refuse on a dirty tree")
	}
	checkGolden(t, "approve_refuses_dirty", err.Error())
}

func TestApproveDirtyFlagRecords(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	sh := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := run(args, &out, &errb); err != nil {
			t.Fatalf("specpin %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	sh("init")

	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	reply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code"}]}`
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, reply)}
	b, _ = json.Marshal(cfg)
	os.WriteFile(cfgPath, b, 0o644)

	doc := filepath.Join(t.TempDir(), "doc.md")
	os.WriteFile(doc, []byte("# Doc\n\n- A customer can sign in with a 6-digit code.\n"), 0o644)
	sh("import", doc)
	sh("tag", "doc")
	repo.Write("main.go", "package main\n// uncommitted\n")

	checkGolden(t, "approve_dirty_flag", sh("approve", "doc", "--dirty"))

	docJSON, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "doc", "doc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docJSON), `"dirty": true`) {
		t.Fatalf("doc.json should record dirty: true:\n%s", docJSON)
	}
	checkGolden(t, "approve_dirty_flag_show", sh("show", "doc"))
}

func setupTaggedDoc(t *testing.T, repo *testrepo.Repo) func(args ...string) string {
	t.Helper()
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	sh := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := run(args, &out, &errb); err != nil {
			t.Fatalf("specpin %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	sh("init")

	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	reply := `{"requirements":[{"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code"}]}`
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, reply)}
	b, _ = json.Marshal(cfg)
	os.WriteFile(cfgPath, b, 0o644)

	doc := filepath.Join(t.TempDir(), "doc.md")
	os.WriteFile(doc, []byte("# Doc\n\n- A customer can sign in with a 6-digit code.\n"), 0o644)
	sh("import", doc)
	sh("tag", "doc")
	return sh
}

func TestApproveWarnsOnUntrackedFiles(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	sh := setupTaggedDoc(t, repo)

	if err := os.WriteFile(filepath.Join(repo.Dir, "scratch.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := sh("approve", "doc")
	if !strings.Contains(out, "scratch.go") || !strings.Contains(out, "untracked") {
		t.Fatalf("expected an untracked-file warning naming scratch.go:\n%s", out)
	}
	if !strings.Contains(out, "doc v1 is now the baseline") {
		t.Fatalf("an untracked file should warn, not block, approval:\n%s", out)
	}
}

func TestApproveLinksRejectsCommitFlags(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("go.mod", "module x\n\ngo 1.22\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := run([]string{"approve", "doc", "--links", "--commit", "abc123"}, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "already pinned") {
		t.Fatalf("want a usage error explaining --commit doesn't apply to --links, got %v", err)
	}
}

func TestApproveCommitFlagPinsToChosenCommit(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	older := repo.Commit("first")
	sh := setupTaggedDoc(t, repo)
	repo.Write("main.go", "package main\n// v2\n")
	repo.Commit("second")

	sh("approve", "doc", "--commit", older)

	docJSON, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "doc", "doc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docJSON), older) {
		t.Fatalf("baseline should be pinned to %s, got:\n%s", older, docJSON)
	}
}

func TestApprovePickCommitChoosesFromList(t *testing.T) {
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	older := repo.Commit("first")
	sh := setupTaggedDoc(t, repo)
	repo.Write("main.go", "package main\n// v2\n")
	newer := repo.Commit("second")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = oldStdin }()
	go func() {
		// commits are listed most-recent-first, so "2" is the older commit.
		w.Write([]byte("2\n"))
		w.Close()
	}()

	out := sh("approve", "doc", "--pick-commit")
	if !strings.Contains(out, newer[:7]) {
		t.Fatalf("expected the list to show the newer commit %s:\n%s", newer, out)
	}

	docJSON, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "doc", "doc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docJSON), older) {
		t.Fatalf("picking \"2\" should pin to the older commit %s, got:\n%s", older, docJSON)
	}
}

// setupThreeVersionDoc builds a doc with v1 and v2 approved and v3 a
// tagged (unapproved) draft, for history and diff to exercise:
//
//	v1: O-1
//	v2: O-1, O-2 added
//	v3 (draft): O-1, O-2 removed, O-3 added
func setupThreeVersionDoc(t *testing.T) *testrepo.Repo {
	t.Helper()
	repo := testrepo.New(t)
	repo.SetConfig("user.name", "Aashish")
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	if err := run([]string{"init"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	reply1 := `{"requirements":[{"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code"}]}`
	reply2 := `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code"},
 {"id":"O-2","kind":"outcome","text":"A code expires after 5 minutes.","quote":"A code expires after 5 minutes"}
]}`
	reply3 := `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer can sign in with a 6-digit code.","quote":"A customer can sign in with a 6-digit code"},
 {"id":"O-3","kind":"outcome","text":"A locked customer gets an SMS.","quote":"A locked customer gets an SMS"}
]}`
	cfgPath := filepath.Join(repo.Dir, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	cfg["agent"] = map[string]any{"name": "claude", "command": agenttest.Command(t, reply1, reply2, reply3)}
	b, _ = json.Marshal(cfg)
	os.WriteFile(cfgPath, b, 0o644)

	doc := filepath.Join(t.TempDir(), "doc.md")
	run2 := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, &out, &out); err != nil {
			t.Fatalf("specpin %v: %v\n%s", args, err, out.String())
		}
	}
	os.WriteFile(doc, []byte("# Doc\n\n## Outcomes\n\n- A customer can sign in with a 6-digit code.\n"), 0o644)
	run2("import", doc)
	run2("tag", "doc")
	run2("approve", "doc")

	os.WriteFile(doc, []byte("# Doc\n\n## Outcomes\n\n- A customer can sign in with a 6-digit code.\n- A code expires after 5 minutes.\n"), 0o644)
	run2("import", doc)
	run2("tag", "doc")
	now = func() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) }
	run2("approve", "doc")

	os.WriteFile(doc, []byte("# Doc\n\n## Outcomes\n\n- A customer can sign in with a 6-digit code.\n- A locked customer gets an SMS.\n"), 0o644)
	run2("import", doc)
	now = func() time.Time { return time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC) }
	run2("tag", "doc") // left as an unapproved draft

	return repo
}

func TestHistoryGolden(t *testing.T) {
	setupThreeVersionDoc(t)
	var out bytes.Buffer
	if err := run([]string{"history", "doc"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "history_three_versions", out.String())
}

func TestHistoryJSONSchema(t *testing.T) {
	setupThreeVersionDoc(t)
	var out bytes.Buffer
	if err := run([]string{"history", "doc", "--json"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	var ho historyOutput
	if err := json.Unmarshal(out.Bytes(), &ho); err != nil {
		t.Fatalf("decoding: %v\n%s", err, out.String())
	}
	if ho.Doc != "doc" || len(ho.Versions) != 3 {
		t.Fatalf("got %+v", ho)
	}
	want := []historyEntry{
		{V: 1, Status: "approved", Added: 1},
		{V: 2, Status: "approved", Added: 1},
		{V: 3, Status: "tagged", Added: 1, Removed: 1},
	}
	for i, w := range want {
		got := ho.Versions[i]
		if got.V != w.V || got.Status != w.Status || got.Added != w.Added || got.Removed != w.Removed || got.Changed != w.Changed {
			t.Errorf("version %d: got %+v, want %+v", w.V, got, w)
		}
	}
}

func TestDiffDefaults(t *testing.T) {
	setupThreeVersionDoc(t)
	var out bytes.Buffer
	if err := run([]string{"diff", "doc"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	// Defaults to the last two versions, v2 against v3 (the draft): O-3
	// added, O-2 removed. v2 also happens to be the baseline here, so
	// this alone doesn't distinguish "last two" from the old "baseline
	// vs latest" default -- see TestDiffDefaultsAfterEverythingApproved
	// for the case where they actually differ.
	checkGolden(t, "diff_defaults", out.String())
}

// TestDiffDefaultsAfterEverythingApproved is a regression test for a
// real usability problem found in use: once every version of a doc is
// approved, baseline == latest, so a "baseline vs latest" default
// diff is always empty and useless. The default must instead compare
// the last two versions, which stays meaningful regardless of
// approval state.
func TestDiffDefaultsAfterEverythingApproved(t *testing.T) {
	setupThreeVersionDoc(t)
	sh := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, &out, &out); err != nil {
			t.Fatalf("specpin %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	// Approve the v3 draft too, so baseline and latest are now the same
	// version (v3) and a "baseline vs latest" diff would be empty.
	sh("approve", "doc")

	var out bytes.Buffer
	if err := run([]string{"diff", "doc"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "0 changed, 0 added, 0 removed") {
		t.Fatalf("default diff went stale after approving everything: %s", out.String())
	}
	checkGolden(t, "diff_defaults_after_approve", out.String())
}

func TestDiffExplicitVersions(t *testing.T) {
	setupThreeVersionDoc(t)
	var out bytes.Buffer
	if err := run([]string{"diff", "doc", "1", "2"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "diff_v1_v2", out.String())
}

func TestDiffUnknownVersion(t *testing.T) {
	setupThreeVersionDoc(t)
	var out bytes.Buffer
	err := run([]string{"diff", "doc", "1", "99"}, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "no v99") {
		t.Fatalf("got %v", err)
	}
}

func TestImportParentAndSetParent(t *testing.T) {
	repo := testrepo.New(t)
	repo.Write("main.go", "package main\n")
	repo.Commit("first")
	repo.Chdir(t)
	now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }

	sh := func(args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if err := run(args, &out, &errb); err != nil {
			t.Fatalf("specpin %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	sh("init")

	roadmap := filepath.Join(t.TempDir(), "roadmap.md")
	spec := filepath.Join(t.TempDir(), "spec.md")
	os.WriteFile(roadmap, []byte("# Roadmap\n\n- Something.\n"), 0o644)
	os.WriteFile(spec, []byte("# Spec\n\n- Something else.\n"), 0o644)
	sh("import", roadmap)
	sh("import", spec, "--parent", "roadmap")

	docJSON, err := os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "spec", "doc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docJSON), `"parent": "roadmap"`) {
		t.Fatalf("doc.json should record the parent set at import:\n%s", docJSON)
	}

	sh("doc", "set-parent", "spec", "none")
	docJSON, _ = os.ReadFile(filepath.Join(repo.Dir, ".specpin", "docs", "spec", "doc.json"))
	if strings.Contains(string(docJSON), `"parent"`) {
		t.Fatalf("parent should be cleared:\n%s", docJSON)
	}

	var out bytes.Buffer
	if err := run([]string{"doc", "set-parent", "spec", "spec"}, &out, &out); err == nil {
		t.Fatal("setting a doc as its own parent should be refused")
	}
}

const fakeReply = "Here are the requirements:\n```json\n" + `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code","section":"Outcomes"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent","section":"Outcomes"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes","section":"Not in this release"}
]}` + "\n```\n"
