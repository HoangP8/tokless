package util

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fakeBun(t *testing.T, bun string) {
	t.Helper()
	orig := BunFallback
	BunFallback = func() string { return bun }
	t.Cleanup(func() { BunFallback = orig })
}

func TestNpmGlobalInstallUsesBunWithoutNpm(t *testing.T) {
	fakeBun(t, "/fake/bun")
	origNpm, origResolve, origRead, origRun := resolveNpmBinary, npmResolve, npmReadInstalled, runBun
	t.Cleanup(func() {
		resolveNpmBinary, npmResolve, npmReadInstalled, runBun = origNpm, origResolve, origRead, origRun
	})
	resolveNpmBinary = func() string { return "" }
	npmResolve = func(pkg, spec string) (string, string, bool) { return "1.2.3", "", true }
	npmReadInstalled = func(pkg string) *string { return strp("1.2.3") }
	var calls [][]string
	runBun = func(bun string, args []string) ExecResult {
		calls = append(calls, append([]string{bun}, args...))
		return ExecResult{Code: 0}
	}

	v, ok, err := NpmGlobalInstall("context-mode", "latest")
	if err != nil || !ok || v != "1.2.3" {
		t.Fatalf("NpmGlobalInstall = %q, %v, %v; want 1.2.3, true, nil", v, ok, err)
	}
	if want := []string{"/fake/bun", "add", "-g", "context-mode@1.2.3"}; len(calls) == 0 || !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("first bun call = %v, want %v", calls, want)
	}
}

func TestCodegraphProbeRunsNodeScriptThroughBun(t *testing.T) {
	script := filepath.Join(t.TempDir(), "codegraph")
	if err := os.WriteFile(script, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeBun(t, "/fake/bun")
	if cmd, args := codegraphProbeCommand(script); cmd != "/fake/bun" || !reflect.DeepEqual(args, []string{script}) {
		t.Fatalf("probe = %q %v, want /fake/bun [%s]", cmd, args, script)
	}
	fakeBun(t, "")
	if cmd, args := codegraphProbeCommand(script); cmd != script || len(args) != 0 {
		t.Fatalf("probe with Node = %q %v, want the script itself", cmd, args)
	}
}

func TestEnsureDepsAcceptsBunWithoutNode(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	// npm is also found off PATH (nvm dirs); it must look missing here.
	origNpm := resolveNpmBinary
	t.Cleanup(func() { resolveNpmBinary = origNpm })
	resolveNpmBinary = func() string { return "" }
	fakeBun(t, "/fake/bun")
	if nodeOK, _ := EnsureDeps(true, false, 0); !nodeOK {
		t.Fatal("EnsureDeps nodeOK = false, want true when Bun stands in for Node")
	}
}
