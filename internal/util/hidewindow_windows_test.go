//go:build windows

package util

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestHideWindowSetsFlagAndMerges(t *testing.T) {
	c := exec.Command("cmd", "/c", "echo", "hi")
	HideWindow(c)
	if c.SysProcAttr == nil || !c.SysProcAttr.HideWindow {
		t.Fatal("HideWindow did not set SysProcAttr.HideWindow")
	}
	if c.SysProcAttr.CreationFlags&0x08000000 == 0 {
		t.Fatal("HideWindow did not set CREATE_NO_WINDOW")
	}
	// Existing attributes (e.g. creation flags from daemon spawn) survive.
	c2 := exec.Command("cmd", "/c", "echo", "hi")
	c2.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x200 | 0x8} // CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS (daemon spawn)
	HideWindow(c2)
	if !c2.SysProcAttr.HideWindow || c2.SysProcAttr.CreationFlags != 0x200|0x8|0x08000000 {
		t.Fatalf("HideWindow clobbered SysProcAttr: %+v", c2.SysProcAttr)
	}
}
