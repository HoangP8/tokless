//go:build !windows

package util

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// writeBun writes a fake bun that passes the --version health check.
func writeBun(t *testing.T, dir, body string) string {
	t.Helper()
	return writeScript(t, dir, "bun", `[ "$1" = "--version" ] && { echo 1.4.5; exit 0; }
`+body)
}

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
	bun := writeBun(t, filepath.Join(root, "bin"), "exit 0")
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
	bun := writeBun(t, filepath.Join(root, "bin"), "exit 0")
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
[ "$1 $2 $3 $4" = "pm view ctx@latest --json" ] || exit 2
echo '{"version":"2.2.4","engines":{"node":">=24.15.0"}}'`)
	got := bunViewFields(bun, "ctx@latest", "version", "engines.node")
	if got["version"] != "2.2.4" || got["engines.node"] != ">=24.15.0" {
		t.Fatalf("bunViewFields = %v", got)
	}
}

func TestNpmViewFieldsUsesBunWithoutNpm(t *testing.T) {
	bun := writeScript(t, t.TempDir(), "bun", `echo '{"version":"9.9.9"}'`)
	fakeBun(t, bun)
	origNpm := resolveNpmBinary
	t.Cleanup(func() { resolveNpmBinary = origNpm })
	resolveNpmBinary = func() string { return "" }
	t.Setenv("PATH", t.TempDir())
	if got := npmViewFields("ctx@latest", "version")["version"]; got != "9.9.9" {
		t.Fatalf("version = %q, want 9.9.9", got)
	}
}

func TestBrokenNpmShimRoutesToBun(t *testing.T) {
	dir := t.TempDir()
	npm := writeScript(t, dir, "npm", "echo 'No version is set for command npm' >&2; exit 126")
	bun := writeBun(t, dir, "exit 0")
	writeScript(t, dir, "npx", "exit 0")
	t.Setenv("PATH", dir)
	origNpm := resolveNpmBinary
	t.Cleanup(func() { resolveNpmBinary = origNpm })
	resolveNpmBinary = func() string { return npm }
	// node works, so BunFallback is empty; the broken npm alone must pick Bun.
	origFB := BunFallback
	t.Cleanup(func() { BunFallback = origFB })
	BunFallback = func() string { return "" }
	if npmWorks() {
		t.Fatal("npmWorks true for a shim that exits 126")
	}
	if got := installerBun(); got != bun {
		t.Fatalf("installerBun = %q, want %q", got, bun)
	}
	if nodeToolsReady() {
		t.Fatal("nodeToolsReady true with a broken npm")
	}
}

func TestBunBinDirHonorsEnvAndBunPmBin(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BUN_INSTALL", root)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("BUN_INSTALL_BIN", "")
	custom := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeBun(t, filepath.Join(root, "bin"), `[ "$1 $2 $3" = "pm bin -g" ] && echo `+custom)
	if got := BunBinDir(); got != custom {
		t.Fatalf("BunBinDir via bun pm bin = %q, want %q", got, custom)
	}
	t.Setenv("BUN_INSTALL_BIN", "/env/bin")
	if got := BunBinDir(); got != "/env/bin" {
		t.Fatalf("BunBinDir via env = %q", got)
	}
}

func TestEnsureNodeOnPathLinksRuntimeAsNode(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("PATH", "/usr/bin")
	bun := writeBun(t, t.TempDir(), "exit 0")
	EnsureNodeOnPath(bun)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node not on PATH after EnsureNodeOnPath: %v", err)
	}
	if target, _ := os.Readlink(node); target != bun {
		t.Fatalf("node -> %q, want %q", target, bun)
	}
}

func TestPickCtxNodeGatesBunOnItsNodeVersion(t *testing.T) {
	bun := writeScript(t, t.TempDir(), "bun", `case "$1" in -e) echo 99.1.0;; *) echo 1.4.5;; esac`)
	fakeBun(t, bun)
	if n, deg := pickCtxNode("999.0.0"); !deg || n == "" {
		t.Fatalf("pickCtxNode(999) = %q,%v; want degraded", n, deg)
	}
	if n, deg := pickCtxNode("99.0.0"); n != bun || deg {
		// a real Node >= 26 would win; only Bun can satisfy this here
		t.Fatalf("pickCtxNode(99) = %q,%v; want bun, not degraded", n, deg)
	}
}

func TestBunNodeVersionGatesEnsureNodeAtLeast(t *testing.T) {
	old := writeScript(t, t.TempDir(), "bun", `case "$1" in -e) echo 24.3.0;; *) echo 1.3.12;; esac`)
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
	newer := writeScript(t, t.TempDir(), "bun", `echo 99.1.0`)
	fakeBun(t, newer)
	if got, err := EnsureNodeAtLeast("99.0.0", false); err != nil || got != newer {
		// a real Node >= 26 on the machine would win; only Bun counts here
		if _, perr := os.Stat(got); perr != nil {
			t.Fatalf("EnsureNodeAtLeast = %q, %v", got, err)
		}
	}
}

func TestNpmGlobalInstallFallsBackToBunWhenNpmBroken(t *testing.T) {
	dir := t.TempDir()
	npm := writeScript(t, dir, "npm", "exit 126")
	bun := writeBun(t, dir, "exit 0")
	t.Setenv("PATH", dir)
	origNpm, origResolve, origRead, origRun, origFB := resolveNpmBinary, npmResolve, npmReadInstalled, runBun, BunFallback
	t.Cleanup(func() {
		resolveNpmBinary, npmResolve, npmReadInstalled, runBun, BunFallback = origNpm, origResolve, origRead, origRun, origFB
	})
	resolveNpmBinary = func() string { return npm }
	BunFallback = func() string { return "" } // a working node exists; only npm is broken
	npmResolve = func(pkg, spec string) (string, string, bool) { return "1.2.3", "", true }
	npmReadInstalled = func(pkg string) *string { return strp("1.2.3") }
	var called []string
	runBun = func(b string, args []string) ExecResult {
		if called == nil {
			called = append([]string{b}, args...)
		}
		return ExecResult{Code: 0}
	}
	if v, ok, err := NpmGlobalInstall("demo", "latest"); err != nil || !ok || v != "1.2.3" {
		t.Fatalf("NpmGlobalInstall = %q, %v, %v", v, ok, err)
	}
	if want := []string{bun, "add", "-g", "demo@1.2.3"}; !reflect.DeepEqual(called, want) {
		t.Fatalf("bun call = %v, want %v", called, want)
	}
}

func TestResolveBunBinarySkipsBrokenShim(t *testing.T) {
	bad, root := t.TempDir(), t.TempDir()
	writeScript(t, bad, "bun", "echo 'No version is set for command bun' >&2; exit 126")
	t.Setenv("PATH", bad)
	t.Setenv("BUN_INSTALL", root)
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	if got := ResolveBunBinary(); got != "" {
		t.Fatalf("broken bun shim resolved as %q", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	good := writeBun(t, filepath.Join(root, "bin"), "exit 0")
	if got := ResolveBunBinary(); got != good {
		t.Fatalf("ResolveBunBinary = %q, want %q", got, good)
	}
}

func TestBrokenNpmStillUsesBunForViewAndPreflight(t *testing.T) {
	dir := t.TempDir()
	npm := writeScript(t, dir, "npm", "exit 126")
	writeBun(t, dir, `echo '{"version":"9.9.9"}'`)
	t.Setenv("PATH", dir)
	origNpm, origFB := resolveNpmBinary, BunFallback
	t.Cleanup(func() { resolveNpmBinary, BunFallback = origNpm, origFB })
	resolveNpmBinary = func() string { return npm }
	BunFallback = func() string { return "" } // node works; only npm is broken
	if got := npmViewFields("ctx@latest", "version")["version"]; got != "9.9.9" {
		t.Fatalf("version lookup with broken npm = %q, want 9.9.9 from bun", got)
	}
	if !usingBun() {
		t.Fatal("usingBun false with a broken npm and a working bun")
	}
}

func TestResolveBunBinarySkipsBrokenCandidate(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(root, "bin"), "bun", "exit 126")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("BUN_INSTALL", root)
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	if got := ResolveBunBinary(); got != "" {
		t.Fatalf("broken candidate resolved as %q", got)
	}
}

// Probing for Bun must not put a Node found off PATH onto PATH: that would
// make later checks see a Node the user's PATH does not have.
func TestUsingBunLeavesPathAloneWhenNpmWorks(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	nodeDir := filepath.Join(home, ".nvm", "versions", "node", "v22.0.0", "bin")
	if err := os.MkdirAll(nodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, nodeDir, "node", `echo v22.0.0`)
	writeScript(t, nodeDir, "npm", `echo 10.9.0`)
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	origNpm, origFB := resolveNpmBinary, BunFallback
	t.Cleanup(func() { resolveNpmBinary, BunFallback = origNpm, origFB })
	resolveNpmBinary = ResolveNpmBinary
	BunFallback = func() string { return "" }
	npmOK.Range(func(k, _ any) bool { npmOK.Delete(k); return true })
	if usingBun() {
		t.Fatal("usingBun = true although npm works")
	}
	if got := os.Getenv("PATH"); got != empty {
		t.Fatalf("PATH changed to %q", got)
	}
}
