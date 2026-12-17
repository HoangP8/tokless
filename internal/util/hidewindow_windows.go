//go:build windows

package util

import (
	"os/exec"
	"syscall"
)

// HideWindow marks cmd to start without allocating a console window:
// CREATE_NO_WINDOW (the flag Node's windowsHide sets) plus HideWindow
// (STARTF_USESHOWWINDOW/SW_HIDE) for children that allocate one anyway.
// Use for background, probe, and piped spawns - notably
// cmd /c .cmd/.bat shims, which flash a console when the parent has none
// (agent GUI) - never for interactive foreground commands the user drives.
// Stdio handles are unaffected; only console allocation is suppressed.
// Merges with any existing SysProcAttr so callers can combine flags.
func HideWindow(c *exec.Cmd) {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.HideWindow = true
	c.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}
