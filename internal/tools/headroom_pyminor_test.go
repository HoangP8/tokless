package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func setupHeadroomPyMinorHome(t *testing.T, minor string) string {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OPENCODE_CONFIG_DIR_V2", "")
	t.Setenv("KILO_CONFIG_DIR", "")
	if util.IsWin {
		t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	}
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "tokless"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	shim := "#!/bin/sh\n"
	if util.IsWin {
		shim = "@echo off\r\nexit /b 0\r\n"
		if err := os.WriteFile(filepath.Join(fakeBin, "tokless.bat"), []byte(shim), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", fakeBin)
	t.Setenv("TOKLESS_TEST", "1")
	agents.SetIdeProjectRoot(home)
	ConfigureInstructionConflicts(true)
	env := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	plugin := filepath.Join(env, "lib", "python"+minor, "site-packages", "headroom", "providers", "opencode", "_dist", "entry.opencode.js")
	if err := util.WriteFile(plugin, "export default async () => ({})\n"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"claude", "codex", "opencode", "omp", "kilo", "pi", "droid", "antigravity"} {
		if a := core.GetAgent(id); a != nil && a.ConfigDir != nil {
			if err := util.EnsureDir(a.ConfigDir()); err != nil {
				t.Fatalf("setup headroom home %s: %v", id, err)
			}
		}
	}
	t.Cleanup(func() { util.SetHomeOverride(""); agents.SetIdeProjectRoot(""); ConfigureInstructionConflicts(false) })
	return env
}

func headroomPyMinorConfig(t *testing.T, agent, env, oldMinor string) string {
	t.Helper()
	oldURL := func(name string) string {
		return "file://" + filepath.ToSlash(filepath.Join(env, "lib", "python"+oldMinor, "site-packages", "headroom", "providers", "opencode", "_dist", name))
	}
	switch agent {
	case "opencode":
		proxyURL := strings.TrimSuffix(agents.ProxyEndpointFor("opencode"), "/v1")
		seed := fmt.Sprintf(`{"$schema":"https://opencode.ai/config.json","tools":{"headroom_retrieve":false},"plugin":["user-plugin",[%q,{"proxyUrl":%q}]]}`, oldURL("tokless-byok.js"), proxyURL)
		config := util.OpenCodePathsResolved().Config
		if err := util.WriteFile(config, seed); err != nil {
			t.Fatal(err)
		}
		return config
	case "kilo":
		seed := fmt.Sprintf(`{"plugin":["user-plugin",%q]}`, oldURL("tokless-byok.kilo.js"))
		config := util.KiloPathsResolved().Config
		if err := util.WriteFile(config, seed); err != nil {
			t.Fatal(err)
		}
		return config
	default:
		t.Fatalf("unsupported agent %q", agent)
		return ""
	}
}

func headroomPluginEntries(t *testing.T, config string) []any {
	t.Helper()
	raw, ok := util.ReadFileSafe(config)
	if !ok {
		t.Fatalf("read config %s", config)
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		t.Fatalf("invalid config: %s", raw)
	}
	value, ok := cfg.Get("plugin")
	if !ok {
		return nil
	}
	entries, ok := value.([]any)
	if !ok {
		t.Fatalf("plugin is not an array: %s", raw)
	}
	return entries
}

func TestHeadroomUnwireRemovesStalePythonMinorEntry(t *testing.T) {
	if util.IsWin {
		t.Skip("POSIX Python minor layout only")
	}
	for _, agent := range []string{"opencode", "kilo"} {
		t.Run(agent, func(t *testing.T) {
			env := setupHeadroomPyMinorHome(t, "3.12")
			config := headroomPyMinorConfig(t, agent, env, "3.13")
			ok, err := headroom.UnwireFor[agent](core.RunOpts{})
			if err != nil || !ok {
				t.Fatalf("unwire %s = %v, %v", agent, ok, err)
			}
			entries := headroomPluginEntries(t, config)
			if len(entries) != 1 || entries[0] != "user-plugin" {
				t.Fatalf("plugin entries = %#v, want only foreign plugin", entries)
			}
			raw, _ := util.ReadFileSafe(config)
			if strings.Contains(raw, "_dist/tokless-byok") {
				t.Fatalf("managed stale entry survived: %s", raw)
			}
		})
	}
}

// An upgrade can move Headroom to another Python minor. Update resync is gated
// by WiredAnyFor, so it must see the old entry and rewrite it to the current one.
func TestHeadroomRewiresStalePythonMinorEntry(t *testing.T) {
	if util.IsWin {
		t.Skip("POSIX Python minor layout only")
	}
	for _, agent := range []string{"opencode", "kilo"} {
		t.Run(agent, func(t *testing.T) {
			env := setupHeadroomPyMinorHome(t, "3.12")
			config := headroomPyMinorConfig(t, agent, env, "3.13")
			if got := headroom.VerifyFor[agent](); got == nil || *got {
				t.Fatalf("VerifyFor[%q] = %v, want false for stale entry", agent, got)
			}
			if got := headroom.WiredAnyFor[agent](); got == nil || !*got {
				t.Fatalf("WiredAnyFor[%q] = %v, want true so resync rewrites it", agent, got)
			}
			if ok, err := headroom.WireFor[agent](core.RunOpts{Upgrade: true}); err != nil || !ok {
				t.Fatalf("wire %s = %v, %v", agent, ok, err)
			}
			if got := headroom.VerifyFor[agent](); got == nil || !*got {
				t.Fatalf("VerifyFor[%q] = %v, want true after rewire", agent, got)
			}
			if raw, _ := util.ReadFileSafe(config); strings.Contains(raw, "python3.13") {
				t.Fatalf("stale entry survived rewire: %s", raw)
			}
		})
	}
}
