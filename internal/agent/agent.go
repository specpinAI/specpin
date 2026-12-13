// Package agent runs the developer's own coding agent (Claude Code, Codex,
// or anything else with a non-interactive mode) as a child process.
//
// SpecPin holds no API keys and pays for no model: it borrows the agent the
// developer is already signed in to. The prompt goes in on stdin, the reply
// comes back on stdout, so any command that works that way can be plugged in
// through .specpin/config.json.
package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Presets are the commands `specpin init --agent` knows by name.
// Check them against your installed CLI: flags change between versions.
//
// Each preset is checked against docs/decisions/0002-agent-commands.md.
var Presets = map[string][]string{
	// -p/--print: non-interactive, reads the prompt on stdin, prints the
	// reply and exits; no TTY is required. --tools "": the agent gets no
	// tools at all (tagging and linking only need text in, JSON out).
	"claude": {"claude", "-p", "--tools", ""},
	"codex":  {"codex", "exec", "-"},
}

// Run sends prompt to command on stdin and returns stdout.
func Run(ctx context.Context, command []string, prompt string, timeout time.Duration) (string, error) {
	if len(command) == 0 {
		return "", errors.New("no agent command set in .specpin/config.json")
	}
	if _, err := exec.LookPath(command[0]); err != nil {
		return "", fmt.Errorf("could not find %q on your PATH; install it or change agent.command in .specpin/config.json", command[0])
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Stdin = strings.NewReader(prompt)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("%s did not answer within %s", command[0], timeout)
	}
	if err != nil {
		return "", fmt.Errorf("%s failed: %v\n%s", command[0], err, tail(errb.String(), 20))
	}
	return out.String(), nil
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
