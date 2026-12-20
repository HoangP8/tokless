package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRemoveOldBinariesCleansCrashLeftovers(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tokless")
	for _, name := range []string{"tokless", "tokless.old", "tokless.download-123", "tokless.download-456", "tokless-other"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	removeOldBinaries(exe, filepath.Join(dir, "tokless.download-456"))
	kept := []string{"tokless", "tokless-other", "tokless.download-456"}
	gone := []string{"tokless.download-123"}
	// .old is a Windows-only backup; on Unix it may be the user's own file.
	if runtime.GOOS == "windows" {
		gone = append(gone, "tokless.old")
	} else {
		kept = append(kept, "tokless.old")
	}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s removed: %v", name, err)
		}
	}
	for _, name := range gone {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s not removed: %v", name, err)
		}
	}
}

func TestSwapBinaryReplacesAndCleansBackup(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tokless")
	download := filepath.Join(dir, "tokless.download-123")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(download, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapBinary(exe, download); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != "new" {
		t.Fatalf("exe = %q, err = %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "tokless" {
			// Windows keeps .old while the old image may be mapped;
			// it is cleaned on the next update. Unix renames straight
			// over the exe and must leave no backup behind.
			if runtime.GOOS == "windows" && len(e.Name()) > 11 && e.Name()[:11] == "tokless.old" {
				continue
			}
			t.Fatalf("leftover file %s", e.Name())
		}
	}
}
