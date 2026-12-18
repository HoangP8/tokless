//go:build windows

package headroom

import (
	"os"
	"os/exec"
	"syscall"
)

// createNoWindow is not in package syscall, so it stays local to this file.
const createNoWindow = 0x08000000

// spawnDetached starts cmd detached from this console, mirroring unix
// Setsid: CREATE_NO_WINDOW gives a console child its own hidden console, so no
// popup appears and closing the launching terminal does not deliver
// CTRL_CLOSE_EVENT to the daemon.
func spawnDetached(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow
	return cmd.Start()
}

// childExited reports whether a direct child this process spawned has exited.
func childExited(proc *os.Process) (bool, string) {
	return proc != nil && proc.Pid > 0 && processGone(proc), ""
}
