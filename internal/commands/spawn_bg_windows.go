//go:build windows

package commands

import (
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
)

// backgroundSpawn starts cmd detached from this console, mirroring unix
// Setsid: closing the launching terminal or Ctrl+C there must not deliver
// CTRL_CLOSE_EVENT to the child. DETACHED_PROCESS gives it no console.
func backgroundSpawn(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNewProcessGroup | detachedProcess
	_ = cmd.Start()
}
