package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The full flow a developer runs, with a shell script standing in for
// Claude so the test needs no network and no account.
func TestCLIFlow(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first")

	wd, _ := os.Getwd()
	examples := filepath.Join(wd, "..", "..", "examples")
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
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
	ex, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if strings.Count(string(ex), "/.specpin/") != 1 {
		t.Fatalf("exclude file:\n%s", ex)
	}
	status, _ := exec.Command("git", "-C", repo, "status", "--porcelain").Output()
	if len(status) != 0 {
		t.Fatalf("init changed the work tree:\n%s", status)
	}

	// Point the agent at a script that ignores the prompt and prints a reply.
	reply := filepath.Join(t.TempDir(), "reply.json")
	os.WriteFile(reply, []byte(fakeReply), 0o644)
	cfgPath := filepath.Join(repo, ".specpin", "config.json")
	var cfg map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &cfg)
	cfg["agent"] = map[string]any{"name": "claude", "command": []string{"sh", "-c", "cat >/dev/null; cat " + reply}}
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

const fakeReply = "Here are the requirements:\n```json\n" + `{"requirements":[
 {"id":"O-1","kind":"outcome","text":"A customer signs in with a phone number and a 6-digit code.","quote":"A customer can sign in with only their phone number and a 6-digit code","section":"Outcomes"},
 {"id":"O-2","kind":"outcome","text":"Codes stop working 5 minutes after they are sent.","quote":"Codes stop working 5 minutes after they are sent","section":"Outcomes"},
 {"id":"NG-1","kind":"nongoal","text":"Email codes are out of scope.","quote":"Email codes","section":"Not in this release"}
]}` + "\n```\n"
