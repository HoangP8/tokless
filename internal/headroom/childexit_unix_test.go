//go:build unix

package headroom

import (
	"os/exec"
	"testing"
	"time"
)

func TestChildExitedReapsRealChild(t *testing.T) {
	exiting := exec.Command("sh", "-c", "exit 3")
	if err := spawnDetached(exiting); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	exited := false
	status := ""
	for time.Now().Before(deadline) {
		exited, status = childExited(exiting.Process)
		if exited {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !exited {
		t.Fatal("exited child was not detected")
	}
	if status != "exit status 3" {
		t.Fatalf("exited status = %q, want exit status 3", status)
	}

	running := exec.Command("sleep", "5")
	if err := spawnDetached(running); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = running.Process.Kill()
		_ = running.Wait()
	})
	if exited, status := childExited(running.Process); exited {
		t.Fatalf("running child reported exited (%q)", status)
	}
}
