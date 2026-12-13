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
	if strings.Count(string(ex), "/.specpin/") != 1 {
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

const fakeReply = "Here are the requirements:\n```json\n" + `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code","section":"Outcomes"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent","section":"Outcomes"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes","section":"Not in this release"}
]}` + "\n```\n"
