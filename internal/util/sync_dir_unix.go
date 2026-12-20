//go:build !windows

package util

import "os"

// SyncDir fsyncs a directory so a rename inside it survives a crash.
func SyncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
