package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func antigravityResidualHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("HOME", home)
	t.Setenv("TOKLESS_TEST", "1")
	return home
}

func writeAntigravityHooks(t *testing.T, home, content string) string {
	t.Helper()
	path := filepath.Join(home, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A foreign group that merely shares a managed group's name must survive
// both install (no overwrite) and remove (no delete), byte for byte.
func TestAntigravityForeignHookGroupsPreserved(t *testing.T) {
	cases := []struct {
		name    string
		hooks   string
		install func() bool
		remove  func()
		// refuse is set when install reports failure for a foreign group.
		refuse bool
	}{
		{
			name:    "context-mode",
			hooks:   `{"context-mode":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			install: func() bool { InstallAntigravityContextModeHook(); return true },
			remove:  RemoveAntigravityContextModeHook,
		},
		{
			name:    "rtk",
			hooks:   `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			install: InstallAntigravityRtkHook,
			remove:  RemoveAntigravityRtkHook,
			refuse:  true,
		},
		{
			name:    "rtk mixed managed and foreign",
			hooks:   `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}],"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			install: InstallAntigravityRtkHook,
			remove:  RemoveAntigravityRtkHook,
			refuse:  true,
		},
		{
			name:    "codegraph",
			hooks:   `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"echo agy-hook codegraph-index"}]}]}}`,
			install: func() bool { InstallAntigravityCodegraphIndexHook(); return true },
			remove:  RemoveAntigravityCodegraphIndexHook,
		},
		{
			name:    "projectmem",
			hooks:   `{"projectmem-context":{"SessionStart":[{"type":"command","command":"echo projectmem-hook agy"}]}}`,
			install: InstallAntigravityProjectmemHook,
			remove:  RemoveAntigravityProjectmemHook,
			refuse:  true,
		},
		{
			name:    "projectmem legacy name",
			hooks:   `{"tokless-projectmem":{"SessionStart":[{"type":"command","command":"my-own-hook"}]}}`,
			install: InstallAntigravityProjectmemHook,
			remove:  RemoveAntigravityProjectmemHook,
			refuse:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := antigravityResidualHome(t)
			path := writeAntigravityHooks(t, home, tc.hooks)
			if tc.install() && tc.refuse {
				t.Fatal("install over foreign group reported success")
			}
			if got := readFileString(t, path); got != tc.hooks {
				t.Fatalf("install overwrote foreign group:\nbefore: %s\nafter:  %s", tc.hooks, got)
			}
			tc.remove()
			if got := readFileString(t, path); got != tc.hooks {
				t.Fatalf("remove deleted foreign group:\nbefore: %s\nafter:  %s", tc.hooks, got)
			}
		})
	}
}

// Managed legacy shapes still migrate and remove.
func TestAntigravityManagedLegacyHookGroupsMigrate(t *testing.T) {
	t.Run("rtk empty matcher with timeout", func(t *testing.T) {
		home := antigravityResidualHome(t)
		writeAntigravityHooks(t, home, `{"rtk":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless rtk-hook agy","timeout":10}]}]}}`)
		if HasAntigravityRtkHook() {
			t.Fatal("legacy rtk shape must not verify as current")
		}
		if !InstallAntigravityRtkHook() || !HasAntigravityRtkHook() {
			t.Fatal("legacy rtk shape was not migrated")
		}
		RemoveAntigravityRtkHook()
		if HasAntigravityRtkHook() {
			t.Fatal("managed rtk group not removed")
		}
	})

	t.Run("projectmem legacy name", func(t *testing.T) {
		home := antigravityResidualHome(t)
		path := writeAntigravityHooks(t, home, `{"tokless-projectmem":{"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15}]}}`)
		if !InstallAntigravityProjectmemHook() || !HasAntigravityProjectmemHook() {
			t.Fatal("legacy projectmem group was not migrated")
		}
		if got := readFileString(t, path); strings.Contains(got, "tokless-projectmem") {
			t.Fatalf("legacy group remains: %s", got)
		}
		RemoveAntigravityProjectmemHook()
		if HasAntigravityProjectmemHook() {
			t.Fatal("managed projectmem group not removed")
		}
	})

	t.Run("codegraph partial legacy verifies false then migrates", func(t *testing.T) {
		home := antigravityResidualHome(t)
		writeAntigravityHooks(t, home, `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}]}}`)
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("one of two codegraph events must not verify")
		}
		InstallAntigravityCodegraphIndexHook()
		if !HasAntigravityCodegraphIndexHook() {
			t.Fatal("partial codegraph group was not migrated")
		}
		RemoveAntigravityCodegraphIndexHook()
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("managed codegraph group not removed")
		}
	})
}

// Legacy cleanup removes only exact legacy invocations, surgically.
func TestCleanupLegacyAntigravityContextModePreservesForeign(t *testing.T) {
	home := antigravityResidualHome(t)
	hooks := `{
		"ctx":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]},
		"tokless-context-mode":{"PreToolUse":[{"matcher":"","hooks":[]}]},
		"mine":{"PreToolUse":[
			{"matcher":"run_command","hooks":[
				{"type":"command","command":"context-mode hook antigravity-cli pretooluse","timeout":10},
				{"type":"command","command":"echo context-mode"},
				{"type":"command","command":"context-mode hook otherplatform pretooluse"},
				{"type":"command","command":"grep -r context-mode ."}
			]},
			{"matcher":"view_file","hooks":[{"type":"command","command":"tokless context-mode-hook agy pretooluse"}]}
		]}
	}`
	path := writeAntigravityHooks(t, home, hooks)

	CleanupLegacyAntigravityContextMode()

	got := readFileString(t, path)
	for _, gone := range []string{"tokless-context-mode", "context-mode hook antigravity-cli", "tokless context-mode-hook", "view_file"} {
		if strings.Contains(got, gone) {
			t.Fatalf("legacy artifact %q remains:\n%s", gone, got)
		}
	}
	for _, kept := range []string{`"ctx"`, "my-own-hook", "echo context-mode", "context-mode hook otherplatform", "grep -r context-mode"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("foreign hook %q was removed:\n%s", kept, got)
		}
	}
}

func TestCleanupLegacyAntigravityPluginDir(t *testing.T) {
	t.Run("foreign plugin preserved", func(t *testing.T) {
		home := antigravityResidualHome(t)
		dir := filepath.Join(home, ".gemini", "config", "plugins", "context-mode")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte(`{"PreToolUse":[{"hooks":[{"command":"context-mode hook gemini-cli beforetool"}]}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		CleanupLegacyAntigravityContextMode()
		if _, err := os.Stat(filepath.Join(dir, "mine.txt")); err != nil {
			t.Fatalf("foreign plugin dir removed: %v", err)
		}
	})

	t.Run("legacy-only plugin removed", func(t *testing.T) {
		home := antigravityResidualHome(t)
		dir := filepath.Join(home, ".gemini", "config", "plugins", "context-mode")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte(`{"PreToolUse":[{"hooks":[{"command":"context-mode hook gemini-cli beforetool"}]}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		CleanupLegacyAntigravityContextMode()
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("legacy plugin dir remains: %v", err)
		}
	})
}

// Dead IDE hook cleanup is exact-match and surgical, not substring.
func TestCleanupDeadIdeHooksPreservesForeign(t *testing.T) {
	home := antigravityResidualHome(t)
	settings := filepath.Join(home, ".gemini", "antigravity-ide", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"hooks":{"PostToolUse":[
		{"matcher":"","hooks":[
			{"type":"command","command":"tokless agy-hook codegraph-index"},
			{"type":"command","command":"echo agy-hook codegraph-index"},
			{"type":"command","command":"echo context-mode hook gemini-cli"}
		]},
		{"type":"command","command":"context-mode hook gemini-cli beforetool"}
	]},"keep":true}`
	if err := os.WriteFile(settings, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	CleanupDeadIdeHooks()

	got := readFileString(t, settings)
	if strings.Contains(got, `"tokless agy-hook codegraph-index"`) || strings.Contains(got, "beforetool") {
		t.Fatalf("stale hooks remain:\n%s", got)
	}
	for _, kept := range []string{"echo agy-hook codegraph-index", "echo context-mode hook gemini-cli", `"keep"`} {
		if !strings.Contains(got, kept) {
			t.Fatalf("foreign content %q removed:\n%s", kept, got)
		}
	}
}

func TestCleanAntigravityDeadHookGroupsRequiresManagedCommand(t *testing.T) {
	home := antigravityResidualHome(t)
	hooks := `{
		"mine":{"hook_event_name":"PreToolUse","command":"my-own-hook"},
		"dead":{"hook_event_name":"PreToolUse","command":"tokless rtk-hook agy"}
	}`
	path := writeAntigravityHooks(t, home, hooks)

	cleanAntigravityDeadHookGroups()

	got := readFileString(t, path)
	if !strings.Contains(got, "my-own-hook") {
		t.Fatalf("foreign dead-shaped group removed:\n%s", got)
	}
	if strings.Contains(got, `"dead"`) {
		t.Fatalf("managed dead group remains:\n%s", got)
	}
}
