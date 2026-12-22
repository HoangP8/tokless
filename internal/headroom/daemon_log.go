package headroom

import "os"

// Daemon logs rotate by size at open: past daemonLogMaxBytes the current
// log becomes <path>.1 (replacing any older rotation) and a fresh log
// starts. Below the cap, runs append instead of truncating, so the
// previous run's tail survives for diagnosis.
const daemonLogMaxBytes = 5 << 20

var daemonLogLimit = int64(daemonLogMaxBytes)

func openDaemonLog(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() >= daemonLogLimit {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	// Older releases created this log world-readable.
	_ = f.Chmod(0o600)
	return f, nil
}
