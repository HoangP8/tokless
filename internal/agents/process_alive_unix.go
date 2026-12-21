//go:build !windows

package agents

import (
	"os"
	"syscall"
)

func proxyProcessAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	// Signal 0 performs error checking without delivering a signal.
	// (Signal(nil) is rejected as an unsupported signal type, which made
	// every owner look dead on Unix; cf. internal/commands' alive check.)
	return err == nil && proc.Signal(syscall.Signal(0)) == nil
}
