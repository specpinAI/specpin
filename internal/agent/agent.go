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

// outputCap bounds how much of the agent's stdout Run keeps, so a
// misbehaving agent cannot exhaust memory on a single call.
const outputCap = 5 << 20 // 5 MB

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
	out := &limitedWriter{limit: outputCap}
	var errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &errb
	// WaitDelay bounds how long Wait blocks on I/O after the process
	// exits or is killed, so a child that leaks a copy of its stdout/
	// stderr pipe to a grandchild can't hang Run forever. setupProcGroup
	// and the Cancel override kill the whole process group on timeout,
	// not just the direct child (platform-specific: see procattr_*.go).
	cmd.WaitDelay = 5 * time.Second
	setupProcGroup(cmd)
	cmd.Cancel = func() error { return killProcGroup(cmd) }
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("%s did not answer within %s", command[0], timeout)
	}
	if err != nil {
		return "", fmt.Errorf("%s failed: %v\n%s", command[0], err, tail(errb.String(), 20))
	}
	return out.buf.String(), nil
}

// limitedWriter keeps only the first limit bytes written to it, but
// always reports a full write: a real pipe write from the child process
// must never see a short write and treat it as a broken pipe error.
type limitedWriter struct {
	buf   bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := w.limit - w.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		w.buf.Write(p)
	}
	return n, nil
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
