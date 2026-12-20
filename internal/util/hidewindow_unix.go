//go:build !windows

package util

import "os/exec"

// HideWindow is a no-op off Windows: there is no console-window allocation
// to suppress. See hidewindow_windows.go.
func HideWindow(_ *exec.Cmd) {}
