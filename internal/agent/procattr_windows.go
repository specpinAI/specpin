//go:build windows

package agent

import "os/exec"

// setupProcGroup does nothing on Windows: a true group kill needs a job
// object, which is out of scope for now (see H10 in docs/plan/v0.1.md).
func setupProcGroup(cmd *exec.Cmd) {}

// killProcGroup falls back to killing just the direct process.
func killProcGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
