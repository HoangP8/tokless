//go:build windows

package util

// SyncDir is a no-op on Windows: directory handles cannot be fsynced, and
// ReplaceFile already uses MOVEFILE_WRITE_THROUGH for rename durability.
func SyncDir(dir string) error { return nil }
