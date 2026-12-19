//go:build !windows

package util

import "os"

// ReplaceFile moves tmpPath over path.
func ReplaceFile(tmpPath, path string) error {
	return os.Rename(tmpPath, path)
}

// IsFileBusy is Windows-only: rename and create on Unix do not fail on open files.
func IsFileBusy(error) bool { return false }
