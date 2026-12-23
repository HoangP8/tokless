//go:build !windows

package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestCtxRuntimeDepNamesTheRuntime(t *testing.T) {
	cases := []struct {
		rt   util.CtxRuntime
		bun  string
		want string
	}{
		{util.CtxRuntime{Node: "/b/bun", MinNode: "24.15.0", Degraded: true}, "/b/bun", "context-mode running degraded: Bun's Node 24.3.0 < 24.15.0"},
		{util.CtxRuntime{Node: "/n/node", MinNode: "24.15.0", Degraded: true}, "/b/bun", "context-mode running degraded: Node 24.3.0 < 24.15.0"},
		{util.CtxRuntime{Node: "/b/bun", MinNode: "24.15.0"}, "/b/bun", "Bun OK (no Node.js)"},
		{util.CtxRuntime{Node: "/n/node", MinNode: "24.15.0"}, "", "Node.js OK (>= 24.15.0)"},
	}
	for _, c := range cases {
		if got := ctxRuntimeDep(c.rt, c.bun, "24.3.0"); got != c.want {
			t.Errorf("ctxRuntimeDep = %q, want %q", got, c.want)
		}
	}
}

func TestRunPurgeRemovesBunGlobalPackages(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	root := t.TempDir()
	t.Setenv("BUN_INSTALL", root)
	t.Setenv("PATH", home)
	pkg := filepath.Join(root, "install", "global", "node_modules", "context-mode")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	bun := "#!/bin/sh\n[ \"$1\" = --version ] && { echo 1.4.5; exit 0; }\n[ \"$1 $2\" = \"remove -g\" ] && /bin/rm -rf \"" + root + "/install/global/node_modules/$3\"\n"
	if err := os.WriteFile(filepath.Join(root, "bin", "bun"), []byte(bun), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := runPurgeWith(purgeOps{
		proxyRunning:                 func() bool { return false },
		proxyAutostartEnabled:        func() bool { return false },
		startProxy:                   func() error { return nil },
		enableAutostart:              func() error { return nil },
		copilotRunning:               func() bool { return false },
		startCopilotProxy:            func() error { return nil },
		acquireLifecycle:             func() (func(), error) { return func() {}, nil },
		stopProxyPreservingAutostart: func() error { return nil },
		stopCopilotProxy:             func() error { return nil },
		stopGateway:                  func() error { return nil },
		disableAutostart:             func() error { return nil },
		removeAll:                    func(string) error { return nil },
		removeFile:                   os.Remove,
	}); got != 0 {
		t.Fatalf("purge exit = %d, want 0", got)
	}
	if util.Exists(pkg) {
		t.Fatal("bun-installed context-mode still present after purge")
	}
}

func TestRunPurgeRemovesNodeShim(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("PATH", home)
	var removed []string
	_ = runPurgeWith(purgeOps{
		proxyRunning:                 func() bool { return false },
		proxyAutostartEnabled:        func() bool { return false },
		startProxy:                   func() error { return nil },
		enableAutostart:              func() error { return nil },
		copilotRunning:               func() bool { return false },
		startCopilotProxy:            func() error { return nil },
		acquireLifecycle:             func() (func(), error) { return func() {}, nil },
		stopProxyPreservingAutostart: func() error { return nil },
		stopCopilotProxy:             func() error { return nil },
		stopGateway:                  func() error { return nil },
		disableAutostart:             func() error { return nil },
		removeAll:                    func(p string) error { removed = append(removed, p); return nil },
		removeFile:                   os.Remove,
	})
	for _, p := range removed {
		if p == util.NodeShimDir() {
			return
		}
	}
	t.Fatalf("node-shim dir %s not removed; removed %v", util.NodeShimDir(), removed)
}
