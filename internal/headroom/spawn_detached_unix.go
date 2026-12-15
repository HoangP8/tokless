//go:build unix

package headroom

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// spawnDetached starts cmd in a new session so the parent can exit without
// tearing the daemon down.
func spawnDetached(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// childExited reports whether a direct child this process spawned has exited,
// reaping it with WNOHANG; only valid for children spawned by this process.
func childExited(proc *os.Process) (bool, string) {
	if proc == nil || proc.Pid <= 0 {
		return false, ""
	}
	var ws syscall.WaitStatus
	pid, err := syscall.Wait4(proc.Pid, &ws, syscall.WNOHANG, nil)
	if err != nil || pid != proc.Pid {
		return false, ""
	}
	if ws.Exited() {
		return true, fmt.Sprintf("exit status %d", ws.ExitStatus())
	}
	if ws.Signaled() {
		return true, "signal: " + ws.Signal().String()
	}
	return true, ""
}
