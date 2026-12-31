// Package agenttest provides a fake agent for tests, so that tests never
// need a shell, Claude or Codex, and still run on Windows.
//
// It uses the re-exec pattern: the compiled test binary of whichever
// package is testing (os.Args[0]) is re-run with a flag that selects only
// the TestFakeAgentHelper test. That test, present in every package that
// needs a fake agent, reads the next reply from a file and prints it.
package agenttest

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// EnvVar names the environment variable that points at the replies file.
// TestFakeAgentHelper checks it; without it set, the helper returns at
// once, so it is harmless when `go test` runs it as an ordinary test.
const EnvVar = "SPECPIN_FAKE_AGENT"

// Command returns an argv that re-execs the current test binary as a fake
// agent. Replies are used in order, one per invocation of the returned
// command; a counter file (next to the replies file) tracks which is next.
//
// A reply can be literal text, or one of:
//
//	!exit <code>     exit with that code, after writing "boom" to stderr
//	!sleep <dur>      sleep for the given duration (for example "10s"), then exit 0
//	!echo-prompt      print stdin back unchanged, to assert on prompt content
func Command(t *testing.T, replies ...string) []string {
	t.Helper()
	dir := t.TempDir()
	repliesPath := filepath.Join(dir, "replies.json")
	data, err := json.Marshal(replies)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repliesPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(counterPath(repliesPath), []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvVar, repliesPath)
	return []string{os.Args[0], "-test.run=^TestFakeAgentHelper$"}
}

// Prompts returns every prompt the fake agent was sent so far, joined.
func Prompts(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	for i := 0; ; i++ {
		b, err := os.ReadFile(fmt.Sprintf("%s.prompt%d", os.Getenv(EnvVar), i))
		if err != nil {
			return all.String()
		}
		all.Write(b)
	}
}

func counterPath(repliesPath string) string { return repliesPath + ".counter" }

// Helper implements the fake agent. Call it from a test named
// TestFakeAgentHelper in any package that needs a fake agent:
//
//	func TestFakeAgentHelper(t *testing.T) { agenttest.Helper(t) }
func Helper(t *testing.T) {
	t.Helper()
	repliesPath := os.Getenv(EnvVar)
	if repliesPath == "" {
		return // an ordinary `go test` run, not a re-exec'd fake agent.
	}

	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: reading stdin:", err)
		os.Exit(1)
	}

	data, err := os.ReadFile(repliesPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: reading replies:", err)
		os.Exit(1)
	}
	var replies []string
	if err := json.Unmarshal(data, &replies); err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: decoding replies:", err)
		os.Exit(1)
	}

	cp := counterPath(repliesPath)
	raw, err := os.ReadFile(cp)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: reading counter:", err)
		os.Exit(1)
	}
	idx, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: bad counter:", err)
		os.Exit(1)
	}
	if idx >= len(replies) {
		fmt.Fprintln(os.Stderr, "agenttest: no more replies configured")
		os.Exit(1)
	}
	if err := os.WriteFile(cp, []byte(strconv.Itoa(idx+1)), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: writing counter:", err)
		os.Exit(1)
	}

	if err := os.WriteFile(fmt.Sprintf("%s.prompt%d", repliesPath, idx), in, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "agenttest: keeping the prompt:", err)
		os.Exit(1)
	}

	reply := replies[idx]
	switch {
	case reply == "!echo-prompt":
		fmt.Print(string(in))
	case strings.HasPrefix(reply, "!exit "):
		code, _ := strconv.Atoi(strings.TrimPrefix(reply, "!exit "))
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(code)
	case strings.HasPrefix(reply, "!sleep "):
		d, err := time.ParseDuration(strings.TrimPrefix(reply, "!sleep "))
		if err != nil {
			fmt.Fprintln(os.Stderr, "agenttest: bad sleep duration:", err)
			os.Exit(1)
		}
		time.Sleep(d)
	default:
		fmt.Print(reply)
	}
	// Exit explicitly so `go test`'s own PASS/ok summary never reaches
	// stdout, which the caller treats as the whole of the agent's reply.
	os.Exit(0)
}
