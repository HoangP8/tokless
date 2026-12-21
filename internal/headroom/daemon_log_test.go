package headroom

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// Daemon logs must be owner-only, including a pre-existing log created
// world-readable by an older release.
func TestOpenDaemonLogTightensPermissions(t *testing.T) {
	if util.IsWin {
		t.Skip("POSIX file modes")
	}
	path := filepath.Join(t.TempDir(), "proxy.log")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openDaemonLog(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("daemon log perm = %o, want 600", perm)
	}
}
