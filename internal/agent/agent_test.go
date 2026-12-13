package agent

import (
	"context"
	"testing"
	"time"

	"specpin.dev/specpin/internal/agent/agenttest"
)

// TestFakeAgentHelper lets this package's test binary act as a fake agent;
// see internal/agent/agenttest. It does nothing in an ordinary test run.
func TestFakeAgentHelper(t *testing.T) { agenttest.Helper(t) }

// TestRunUsesFakeAgent is a smoke test for the fake-agent harness itself:
// Run should return exactly the configured reply.
func TestRunUsesFakeAgent(t *testing.T) {
	cmd := agenttest.Command(t, "hello from the fake agent")
	got, err := Run(context.Background(), cmd, "a prompt", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello from the fake agent" {
		t.Fatalf("got %q", got)
	}
}

// TestPresetsAreNonInteractive checks that no preset command contains a flag
// known to require a TTY or otherwise block waiting for interactive input.
// See docs/decisions/0002-agent-commands.md.
func TestPresetsAreNonInteractive(t *testing.T) {
	badFlags := map[string]bool{
		"-i": true, "--interactive": true,
		"-c": true, "--continue": true,
		"-r": true, "--resume": true,
		"--ide": true, "--teleport": true,
		"--worktree": true, "-w": true,
		"--tmux": true,
		"--bg":   true, "--background": true,
		"--remote-control": true,
	}
	for name, cmd := range Presets {
		if len(cmd) == 0 {
			t.Errorf("preset %q has no command", name)
			continue
		}
		for _, arg := range cmd {
			if badFlags[arg] {
				t.Errorf("preset %q contains interactive flag %q", name, arg)
			}
		}
	}
}

// TestClaudePresetHasNoTools checks the specific rule that the agent is
// never given tool access (CLAUDE.md: "the agent never gets tools").
func TestClaudePresetHasNoTools(t *testing.T) {
	cmd := Presets["claude"]
	for i, arg := range cmd {
		if arg == "--tools" {
			if i+1 >= len(cmd) || cmd[i+1] != "" {
				t.Fatalf("claude preset's --tools must be followed by an empty string, got %v", cmd)
			}
			return
		}
	}
	t.Fatal("claude preset does not pass --tools \"\"")
}
