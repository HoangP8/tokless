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

	// The two paths can differ in form across platforms: macOS puts
	// t.TempDir() under /var, a symlink to /private/var, and Windows
	// hands out 8.3 short names (RUNNER~1) that EvalSymlinks expands
	// to the long form. Which side carries which form varies, so
	// canonicalise both before comparing. The leaf file need not
	// exist, so when the full path does not resolve, resolve its
	// parent directory instead; if that fails too, keep the raw path.
	canonical := func(p string) string {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return resolved
		}
		if resolved, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(resolved, filepath.Base(p))
		}
		return p
	}
	want := filepath.Join(proj, ".kilo", "plugin", "tokless-rtk.ts")
	if got := KiloProjectFile("plugin", "tokless-rtk.ts"); canonical(got) != canonical(want) {
		t.Fatalf("KiloProjectFile = %q, want %q", got, want)
	}
}
