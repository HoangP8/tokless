package headroom

import (
	"os"

	"github.com/HoangP8/tokless/internal/util"
)

// Daemon logs rotate by size at open: past daemonLogMaxBytes the current
// log becomes <path>.1 (replacing any older rotation) and a fresh log
// starts. Below the cap, runs append instead of truncating, so the
// previous run's tail survives for diagnosis.
const daemonLogMaxBytes = 5 << 20

var daemonLogLimit = int64(daemonLogMaxBytes)

// openDaemonLog opens a daemon log file with owner-only permissions.
// Daemon logs can contain credential-proxy traffic details, so they
// must not be world-readable (os.Create defaults to 0644); an existing
// log from an older release is tightened to 0600 as well.
func openDaemonLog(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() >= daemonLogLimit {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	if !util.IsWin {
		_ = f.Chmod(0o600)
	}
	return f, nil
}
