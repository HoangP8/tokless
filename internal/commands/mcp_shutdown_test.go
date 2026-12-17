package commands

import (
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

// A server ignoring stdin EOF must be force-killed after the grace period,
// not hang session teardown forever.
func TestWaitExitGraceKillsHungServer(t *testing.T) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "ping -n 30 127.0.0.1 >nul")
	} else {
		cmd = exec.Command("sh", "-c", "sleep 30")
	}
	util.PrepareCommandForTreeKill(cmd)
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	prev := mcpShutdownGrace
	mcpShutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { mcpShutdownGrace = prev })
	start := time.Now()
	_ = waitExitGrace(cmd)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("shutdown took %v; grace kill did not bound it", elapsed)
	}
}
