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

	// macOS and Windows temp paths have two spellings, so compare the directory itself.
	got := KiloProjectFile("plugin", "tokless-rtk.ts")
	want, err := os.Stat(filepath.Join(proj, ".kilo", "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	if dir, err := os.Stat(filepath.Dir(got)); err != nil || !os.SameFile(dir, want) || filepath.Base(got) != "tokless-rtk.ts" {
		t.Fatalf("KiloProjectFile = %q", got)
	}
}
