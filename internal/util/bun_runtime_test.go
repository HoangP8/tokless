//go:build !windows

package util

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBunHomePrecedence(t *testing.T) {
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("BUN_INSTALL", "")
	if got := BunHome(); got != "/h/.bun" {
		t.Fatalf("default BunHome = %q", got)
	}
	t.Setenv("XDG_CACHE_HOME", "/x")
	if got := BunHome(); got != "/x/.bun" {
		t.Fatalf("XDG BunHome = %q", got)
	}
	t.Setenv("BUN_INSTALL", "/b")
	if got := BunHome(); got != "/b" {
		t.Fatalf("BUN_INSTALL BunHome = %q", got)
	}
}

func TestBunLookupsHonorBunInstall(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BUN_INSTALL", root)
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	bun := writeScript(t, filepath.Join(root, "bin"), "bun", "exit 0")
	if got := ResolveBunBinary(); got != bun {
		t.Fatalf("ResolveBunBinary = %q, want %q", got, bun)
	}
	pkgDir := filepath.Join(root, "install", "global", "node_modules", "demo-pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"version":"3.4.5"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := bunInstalledVersion("demo-pkg"); v == nil || *v != "3.4.5" {
		t.Fatalf("bunInstalledVersion = %v, want 3.4.5", v)
	}
	if !BunGlobalInstalled("demo-pkg") || BunGlobalInstalled("other") {
		t.Fatal("BunGlobalInstalled mismatch")
	}
}

func TestBunGlobalRemoveRunsBunRemove(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BUN_INSTALL", root)
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	bun := writeScript(t, filepath.Join(root, "bin"), "bun", "exit 0")
	orig := runBun
	t.Cleanup(func() { runBun = orig })
	var got []string
	runBun = func(b string, args []string) ExecResult {
		got = append([]string{b}, args...)
		return ExecResult{Code: 0}
	}
	if !BunGlobalRemove("demo-pkg") {
		t.Fatal("BunGlobalRemove = false")
	}
	if want := []string{bun, "remove", "-g", "demo-pkg"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bun call = %v, want %v", got, want)
	}
}

func TestBunViewFieldsReadsBunPmView(t *testing.T) {
	bun := writeScript(t, t.TempDir(), "bun", `[ -f package.json ] || exit 1
case "$4" in version) echo '"2.2.4"';; engines.node) echo '">=24.15.0"';; esac
[ "$1 $2 $3 $5" = "pm view ctx@latest --json" ] || exit 2`)
	got := bunViewFields(bun, "ctx@latest", "version", "engines.node")
	if got["version"] != "2.2.4" || got["engines.node"] != ">=24.15.0" {
		t.Fatalf("bunViewFields = %v", got)
	}
}

func TestNpmViewFieldsUsesBunWithoutNpm(t *testing.T) {
	bun := writeScript(t, t.TempDir(), "bun", `echo '"9.9.9"'`)
	fakeBun(t, bun)
	origNpm := resolveNpmBinary
	t.Cleanup(func() { resolveNpmBinary = origNpm })
	resolveNpmBinary = func() string { return "" }
	t.Setenv("PATH", t.TempDir())
	if got := npmViewFields("ctx@latest", "version")["version"]; got != "9.9.9" {
		t.Fatalf("version = %q, want 9.9.9", got)
	}
}

func TestBunNodeVersionGatesEnsureNodeAtLeast(t *testing.T) {
	old := writeScript(t, t.TempDir(), "bun", `echo 24.3.0`)
	fakeBun(t, old)
	if bunNodeAtLeast(old, "24.15.0") {
		t.Fatal("Bun reporting Node 24.3.0 must not satisfy >=24.15.0")
	}
	if got := NodeFullVersion(old); got != "24.3.0" {
		t.Fatalf("NodeFullVersion(bun) = %q, want its reported Node version", got)
	}
	if _, err := EnsureNodeAtLeast("999.0.0", false); err == nil {
		t.Fatal("old Bun accepted for min 999.0.0")
	}
	newer := writeScript(t, t.TempDir(), "bun", `echo 26.3.0`)
	fakeBun(t, newer)
	if got, err := EnsureNodeAtLeast("26.0.0", false); err != nil || got != newer {
		// a real Node >= 26 on the machine would win; only Bun counts here
		if _, perr := os.Stat(got); perr != nil {
			t.Fatalf("EnsureNodeAtLeast = %q, %v", got, err)
		}
	}
}
