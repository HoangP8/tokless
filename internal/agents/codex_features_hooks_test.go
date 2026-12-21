package agents

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func codexConfigText(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(util.CodexPathsResolved().Config)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Repro A: projectmem-only install then remove must not leave the
// [features] hooks = true tokless put there.
func TestCodexProjectmemOnlyInstallRemoveCleansFeaturesHooks(t *testing.T) {
	setTestHome(t)
	if !InstallCodexProjectmemHook() {
		t.Fatal("projectmem install failed")
	}
	cfg := codexConfigText(t)
	if !strings.Contains(cfg, "hooks = true") || !strings.Contains(cfg, codexFeaturesHookMarker) {
		t.Fatalf("features hooks/marker missing after install:\n%s", cfg)
	}
	RemoveCodexProjectmemHook()
	if HasCodexProjectmemHook() {
		t.Fatal("projectmem hook still reported after remove")
	}
	cfg = codexConfigText(t)
	if strings.Contains(cfg, "hooks = true") || strings.Contains(cfg, codexFeaturesHookMarker) {
		t.Fatalf("orphaned features hooks after projectmem remove:\n%s", cfg)
	}
}

// Repro B: removing only the RTK hook must not strip [features]
// hooks = true while the projectmem hook is still installed.
func TestCodexRtkRemoveKeepsFeaturesHooksWhileProjectmemPresent(t *testing.T) {
	setTestHome(t)
	InstallCodexRtkHook()
	if !InstallCodexProjectmemHook() {
		t.Fatal("projectmem install failed")
	}
	RemoveCodexRtkHook()
	if !HasCodexProjectmemHook() {
		t.Fatal("projectmem hook lost after RTK remove")
	}
	cfg := codexConfigText(t)
	if !strings.Contains(cfg, "hooks = true") || !strings.Contains(cfg, codexFeaturesHookMarker) {
		t.Fatalf("features hooks stripped while projectmem hook present:\n%s", cfg)
	}
	// Removing projectmem afterwards still cleans up.
	RemoveCodexProjectmemHook()
	cfg = codexConfigText(t)
	if strings.Contains(cfg, "hooks = true") {
		t.Fatalf("features hooks orphaned after final remove:\n%s", cfg)
	}
}
