package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKiloProjectFileRefusesSymlinkedKiloDir(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(proj, ".kilo")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	if got := KiloProjectFile("plugin", "tokless-rtk.ts"); got != "" {
		t.Fatalf("symlinked .kilo resolved: %s", got)
	}
}

func TestKiloProjectFileResolvesRealKiloDir(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".kilo", "plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	// KiloProjectFile returns the EvalSymlinks-canonical path; on macOS
	// t.TempDir() sits under /var, a symlink to /private/var, so the
	// expected path must be canonicalised the same way.
	canonicalProj, err := filepath.EvalSymlinks(proj)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(canonicalProj, ".kilo", "plugin", "tokless-rtk.ts")
	if got := KiloProjectFile("plugin", "tokless-rtk.ts"); got != want {
		t.Fatalf("KiloProjectFile = %q, want %q", got, want)
	}
}
