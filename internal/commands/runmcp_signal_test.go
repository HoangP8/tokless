package commands

import (
	"os"
	"syscall"
	"testing"
)

func TestProjectmemSignalExitCodes(t *testing.T) {
	if got := projectmemSignalExit(os.Interrupt, nil); got != 130 {
		t.Fatalf("SIGINT exit = %d, want 130", got)
	}
	if got := projectmemSignalExit(syscall.SIGTERM, nil); got != 143 {
		t.Fatalf("SIGTERM exit = %d, want 143", got)
	}
}

func TestProjectmemSignalExitRefreshesRuleFiles(t *testing.T) {
	refreshed := 0
	code := projectmemSignalExit(syscall.SIGTERM, func() { refreshed++ })
	if refreshed != 1 {
		t.Fatalf("refresh called %d times, want 1", refreshed)
	}
	if code == 0 {
		t.Fatal("signal termination must not report exit 0")
	}
}
