//go:build windows

package headroom

import (
	"os"
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
)

// spawnDetached starts cmd detached from this console, mirroring unix
// Setsid: closing the launching terminal or Ctrl+C there must not deliver
// CTRL_CLOSE_EVENT to the daemon. DETACHED_PROCESS gives it no console.
func spawnDetached(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNewProcessGroup | detachedProcess
	return cmd.Start()
}

// childExited reports whether a direct child this process spawned has exited.
func childExited(proc *os.Process) (bool, string) {
	return proc != nil && proc.Pid > 0 && processGone(proc), ""
}
