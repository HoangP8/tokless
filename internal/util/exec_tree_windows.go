//go:build windows

package util

import (
	"os/exec"
	"strconv"
)

func prepareCommandForTreeKill(_ *exec.Cmd) {}

func killProcessTree(c *exec.Cmd) {
	if c.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/PID", strconv.Itoa(c.Process.Pid), "/T", "/F")
	HideWindow(kill)
	_ = kill.Run()
	_ = c.Process.Kill()
}
