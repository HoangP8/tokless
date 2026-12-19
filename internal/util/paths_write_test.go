package util

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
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
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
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

// The parent dir is a symlink, so "..", resolved by the kernel from real/sub,
// lands in real/other. A lexical join would write dir/other instead.
func TestWriteFileDanglingLinkResolvesThroughSymlinkedParent(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "real", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "real", "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real", "sub"), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	link := filepath.Join(dir, "link", "cfg")
	if err := os.Symlink(filepath.Join("..", "other", "cfg"), link); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(link, "new"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "real", "other", "cfg")); err != nil || string(got) != "new" {
		t.Fatalf("kernel target = %q, err = %v; want new", got, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "other")); !os.IsNotExist(err) {
		t.Fatalf("lexical wrong target created: %v", err)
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

func TestWriteFileRefusesNonRegularTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no FIFOs on Windows")
	}
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skip("mkfifo unavailable")
	}
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if out, err := exec.Command("mkfifo", fifo).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	link := filepath.Join(dir, "config")
	if err := os.Symlink(fifo, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := WriteFile(link, "new"); err == nil {
		t.Fatal("wrote through symlink to a FIFO")
	}
	if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO replaced: %v %v", info, err)
	}
}

// Rename onto a bind-mounted file fails with EXDEV or EBUSY; the write must
// fall back to in-place. Any other rename error must still fail the write.
func TestWriteFileAtomicFallsBackOnlyForBindMountErrors(t *testing.T) {
	orig := replaceFileFn
	t.Cleanup(func() { replaceFileFn = orig })
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, errno := range []syscall.Errno{syscall.EXDEV, syscall.EBUSY} {
		replaceFileFn = func(string, string) error { return &os.LinkError{Op: "rename", Err: errno} }
		if err := WriteFileAtomic(path, "new", 0o644); err != nil {
			t.Fatalf("%v: write failed: %v", errno, err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
			t.Fatalf("%v: content = %q, err = %v; want new", errno, got, err)
		}
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	replaceFileFn = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EACCES} }
	if err := WriteFileAtomic(path, "new", 0o644); err == nil {
		t.Fatal("EACCES rename error did not fail the write")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "old" {
		t.Fatalf("content = %q, err = %v; want old", got, err)
	}
}

func TestWriteFileAtomicExistingMode(t *testing.T) {
	for _, tc := range []struct{ existing, req, want os.FileMode }{
		{0o755, 0o644, 0o755}, // group/other requested: keep existing
		{0o644, 0o600, 0o600}, // secret request: clear existing group/other
		{0o644, 0o755, 0o755}, // exec requested: add exec bits (shims)
		{0o600, 0o755, 0o700}, // exec only where the existing mode can read
	} {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte("old"), tc.existing); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, tc.existing); err != nil {
			t.Fatal(err)
		}
		if err := WriteFileAtomic(path, "new", tc.req); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "windows" {
			continue // Windows models only the read-only bit
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != tc.want {
			t.Fatalf("existing %o req %o: mode = %v %v, want %o", tc.existing, tc.req, info, err, tc.want)
		}
	}
}

// A directory that refuses new files (EACCES) still allows an in-place write
// of an existing file, as before atomic writes.
func TestWriteFileAtomicInPlaceWhenDirNotWritable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a non-root POSIX user to make a directory read-only")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := WriteFileAtomic(path, "new", 0o600); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("content = %q, err = %v; want new", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v %v, want 600", info, err)
	}
}
