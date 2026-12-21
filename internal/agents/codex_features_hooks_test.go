package agents

import (
	"os"
	"path/filepath"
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

func TestCodexUserFeaturesHooksPreserved(t *testing.T) {
	tests := []struct {
		name    string
		install func() bool
		remove  func()
	}{
		{"projectmem", InstallCodexProjectmemHook, RemoveCodexProjectmemHook},
		{"rtk", InstallCodexRtkHook, RemoveCodexRtkHook},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setTestHome(t)
			p := util.CodexPathsResolved()
			if err := util.EnsureDir(filepath.Dir(p.Config)); err != nil {
				t.Fatal(err)
			}
			if err := util.WriteFile(p.Config, "[features]\nhooks = true\n"); err != nil {
				t.Fatal(err)
			}
			if !tt.install() {
				t.Fatal("install failed")
			}
			cfg := codexConfigText(t)
			if !strings.Contains(cfg, "hooks = true") || strings.Contains(cfg, codexFeaturesHookMarker) {
				t.Fatalf("user-owned features hooks changed by install:\n%s", cfg)
			}
			tt.remove()
			cfg = codexConfigText(t)
			if !strings.Contains(cfg, "hooks = true") {
				t.Fatalf("user-owned features hooks removed:\n%s", cfg)
			}
		})
	}
}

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
	RemoveCodexProjectmemHook()
	cfg = codexConfigText(t)
	if strings.Contains(cfg, "hooks = true") {
		t.Fatalf("features hooks orphaned after final remove:\n%s", cfg)
	}
}
