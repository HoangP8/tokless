package util

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileModePreservesExistingPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := WriteFileMode(path, "new", 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("not a regular file: %v", info.Mode())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("content = %q, err = %v; want new", got, err)
	}
	if runtime.GOOS == "windows" {
		return // Windows models only the read-only bit
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions changed: got %o, want 600", got)
	}
}

func TestWriteFileModeUsesRequestedModeForNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := WriteFileMode(path, "new", 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("not a regular file: %v", info.Mode())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("content = %q, err = %v; want new", got, err)
	}
	if runtime.GOOS == "windows" {
		return // Windows models only the read-only bit
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions incorrect: got %o, want 600", got)
	}
}

func TestWriteFileFollowsRegularFileSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "config")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(link, "new"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("target = %q, err = %v; want new", got, err)
	}
}

func TestWriteFileAtomicThroughSymlinkPreservesLinkAndMode(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real", "settings.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	// Caller asks 0o644; existing 0o600 must not widen, link must survive.
	if err := WriteFileAtomic(link, "new", 0o644); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link detached: %v %v", info, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("target = %q, err = %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode widened: %v %v", info, err)
		}
	}
}

func TestWriteFileThroughDanglingSymlinkCreatesTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "config")
	link := filepath.Join(dir, "config")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := WriteFile(link, "new"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("target = %q, err = %v", got, err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link detached: %v %v", info, err)
	}
}

func TestWriteFileAtomicNewFileUsesRequestedMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shim")
	if err := WriteFileAtomic(path, "#!/bin/sh\n", 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("mode = %v %v, want 755", info, err)
		}
	}
}

func TestWriteFileIgnoresSyncDirFailureAfterRename(t *testing.T) {
	orig := syncDir
	syncDir = func(string) error { return os.ErrInvalid }
	t.Cleanup(func() { syncDir = orig })
	path := filepath.Join(t.TempDir(), "config")
	if err := WriteFile(path, "new"); err != nil {
		t.Fatalf("write reported failed after rename landed: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("content = %q, err = %v", got, err)
	}
}
