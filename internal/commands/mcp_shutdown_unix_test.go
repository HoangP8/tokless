//go:build !windows

package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A signal to tokless run-mcp must kill the MCP server process tree instead of
// leaving it running after the client exits.
func TestRunMcpSignalKillsChild(t *testing.T) {
	if os.Getenv("TOKLESS_TEST_RUNMCP_HELPER") == "1" {
		script := `sleep 30 & echo $! > "$TOKLESS_TEST_CHILD_PID"; echo $$ > "$TOKLESS_TEST_SHELL_PID"; wait`
		os.Exit(RunMcp([]string{"--agent", "test", "sh", "-c", script}))
	}
	dir := t.TempDir()
	shellPIDFile := filepath.Join(dir, "shell.pid")
	childPIDFile := filepath.Join(dir, "child.pid")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestRunMcpSignalKillsChild$")
	cmd.Env = append(os.Environ(),
		"TOKLESS_TEST_RUNMCP_HELPER=1",
		"TOKLESS_TEST_SHELL_PID="+shellPIDFile,
		"TOKLESS_TEST_CHILD_PID="+childPIDFile,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	waitPIDFile := func(path string) int {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if raw, err := os.ReadFile(path); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 0 {
					return pid
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", filepath.Base(path))
		return 0
	}
	shellPID := waitPIDFile(shellPIDFile)
	childPID := waitPIDFile(childPIDFile)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("run-mcp did not exit after SIGTERM")
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, pid := range []int{shellPID, childPID} {
		for syscall.Kill(pid, 0) != syscall.ESRCH {
			if time.Now().After(deadline) {
				t.Fatalf("child pid %d still alive after SIGTERM", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
