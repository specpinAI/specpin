//go:build !windows

package agent

import (
	"os/exec"
	"syscall"
)

// setupProcGroup makes cmd the leader of its own process group, so the
// whole tree it spawns (an agent CLI that shells out further, say) can be
// killed together on timeout, not just the direct child.
func setupProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcGroup kills the process group set up by setupProcGroup. The
// negative pid is how the kill(2) syscall addresses a whole group.
func killProcGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
