package agent

import "testing"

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
