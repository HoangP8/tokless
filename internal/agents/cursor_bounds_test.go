package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

// A foreign `agent` binary that hangs must not hang Cursor detection: the
// probe is bounded and reports no match.
func TestCursorProbeHasCursorBounded(t *testing.T) {
	skipOnWindows(t)
	prev := cursorProbeTimeout
	cursorProbeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { cursorProbeTimeout = prev })
	bin := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if cursorProbeHasCursor(bin, "--version") {
		t.Fatal("hanging binary must not match")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("probe took %v; timeout did not bound it", elapsed)
	}
}

// Remove must drop stale tokless-owned RTK hook entries (old tokless path),
// not only the exact current command, matching what install cleans up.
func TestCursorRtkHookRemoveDropsStaleOwnedEntries(t *testing.T) {
	withoutWSL(t)
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	seed := `{"version":1,"hooks":{"preToolUse":[{"command":"/old/tokless rtk hook cursor","matcher":"Shell"},{"command":"foreign","matcher":"Shell"}]}}`
	if err := util.WriteFile(cursorHooksFile(), seed); err != nil {
		t.Fatal(err)
	}
	if !RemoveCursorRtkHook() {
		t.Fatal("remove failed")
	}
	raw, _ := util.ReadFileSafe(cursorHooksFile())
	if strings.Contains(raw, "/old/tokless") {
		t.Fatalf("stale owned entry survived removal: %s", raw)
	}
	if !strings.Contains(raw, "foreign") {
		t.Fatalf("foreign entry dropped: %s", raw)
	}
}
