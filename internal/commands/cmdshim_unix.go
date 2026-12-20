//go:build !windows

package commands

import "os/exec"

func prepareCmdShim(cmd *exec.Cmd) {}
