//go:build !windows

package agents

import (
	"os"
	"syscall"
)

func proxyProcessAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	return err == nil && proc.Signal(syscall.Signal(0)) == nil
}
