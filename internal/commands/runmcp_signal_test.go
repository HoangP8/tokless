package commands

import (
	"bufio"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestRunMcpExitsWithSignalCode(t *testing.T) {
	if util.IsWin {
		t.Skip("no POSIX signals on Windows")
	}
	if os.Getenv("TOKLESS_SIGNAL_CHILD") == "1" {
		os.Exit(RunMcp([]string{"sh", "-c", "echo ready; exec sleep 30"}))
	}
	for sig, want := range map[syscall.Signal]int{syscall.SIGINT: 130, syscall.SIGTERM: 143} {
		c := exec.Command(os.Args[0], "-test.run=^TestRunMcpExitsWithSignalCode$")
		home := t.TempDir()
		c.Env = append(os.Environ(), "TOKLESS_SIGNAL_CHILD=1", "TOKLESS_TEST=1", "HOME="+home, "USERPROFILE="+home)
		stdin, err := c.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		defer stdin.Close()
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if line, err := bufio.NewReader(out).ReadString('\n'); err != nil {
			_ = c.Process.Kill()
			t.Fatalf("server did not start: %q %v", line, err)
		}
		_ = c.Process.Signal(sig)
		_ = c.Wait()
		if got := c.ProcessState.ExitCode(); got != want {
			t.Errorf("%v exit = %d, want %d", sig, got, want)
		}
	}
}
