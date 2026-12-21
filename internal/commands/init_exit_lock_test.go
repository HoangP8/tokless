package commands

import (
	"errors"
	"os"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
)

// A tool whose install fails must turn the whole init run into a failure,
// even when there is nothing (else) to wire.
func TestRunInitToolInstallFailureExitsNonZero(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	t.Setenv("TOKLESS_W7_FAIL", "1")
	if core.GetTool("fakefail-w7") == nil {
		// The registry is process-global, so the fake tool exists for
		// every other test in this binary too: it must install
		// successfully unless TOKLESS_W7_FAIL arms the failure.
		core.RegisterTool(&core.ToolManifest{
			ID:    "fakefail-w7",
			Label: "FakeFail",
			Install: func(opts core.RunOpts) (bool, error) {
				if os.Getenv("TOKLESS_W7_FAIL") == "1" {
					return false, errors.New("simulated install failure")
				}
				return true, nil
			},
		})
	}
	code := RunInit(InitOptions{Tools: []string{"fakefail-w7"}})
	if code == 0 {
		t.Fatal("RunInit returned 0 despite a tool install failure")
	}
}

// A config lifecycle lock failure must fail init, update and disable
// before any of them mutates config.
func TestConfigLockFailureFailsCommands(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	orig := acquireConfigLock
	acquireConfigLock = func() (func(), error) { return nil, errors.New("lock held") }
	t.Cleanup(func() { acquireConfigLock = orig })

	if code := RunInit(InitOptions{Tools: []string{"principles"}}); code != 1 {
		t.Fatalf("RunInit with failing lock = %d, want 1", code)
	}
	if code := RunUpdate(InitOptions{Tools: []string{"principles"}}); code != 1 {
		t.Fatalf("RunUpdate with failing lock = %d, want 1", code)
	}
	if code := disableImpl(InitOptions{}, false, "Disabled"); code != 1 {
		t.Fatalf("disableImpl with failing lock = %d, want 1", code)
	}
}

// The real lock acquires and releases cleanly, and a second acquire
// after release succeeds (no stale state).
func TestConfigLockAcquireReleaseCycle(t *testing.T) {
	withSelHome(t)
	release, err := acquireConfigLock()
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	release()
	release2, err := acquireConfigLock()
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	release2()
}
