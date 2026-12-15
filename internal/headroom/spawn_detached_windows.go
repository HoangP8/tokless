//go:build windows

package headroom

import (
	"os"
	"os/exec"
)

// spawnDetached starts cmd independently.
func spawnDetached(cmd *exec.Cmd) error {
	return cmd.Start()
}

// childExited reports whether a direct child this process spawned has exited.
func childExited(proc *os.Process) (bool, string) {
	return proc != nil && proc.Pid > 0 && processGone(proc), ""
}
