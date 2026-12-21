package agents

import (
	"encoding/json"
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
		if HasAntigravityRtkHookCanonical() {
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

// Mixed groups keep foreign hooks and events; unwire strips only the tokless
// handlers and leaves the rest of the group intact.
func TestAntigravityMixedHookGroupsSurgicalRemove(t *testing.T) {
	t.Run("rtk mixed events", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}],"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`
		path := writeAntigravityHooks(t, home, in)
		if InstallAntigravityRtkHook() {
			t.Fatal("install over mixed rtk group reported success")
		}
		if got := readFileString(t, path); got != in {
			t.Fatalf("install changed mixed rtk group:\n%s", got)
		}
		RemoveAntigravityRtkHook()
		got := readFileString(t, path)
		if strings.Contains(got, "rtk-hook agy") {
			t.Fatalf("managed rtk hook remains:\n%s", got)
		}
		if !strings.Contains(got, "my-own-hook") || !strings.Contains(got, `"PostToolUse"`) {
			t.Fatalf("foreign rtk hook/event removed:\n%s", got)
		}
		if HasAntigravityRtkHook() {
			t.Fatal("mixed rtk group must not verify as wired")
		}
	})

	t.Run("rtk mixed same entry", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"},{"type":"command","command":"my-own-hook"}]}]}}`
		path := writeAntigravityHooks(t, home, in)
		if InstallAntigravityRtkHook() {
			t.Fatal("install over mixed rtk entry reported success")
		}
		RemoveAntigravityRtkHook()
		got := readFileString(t, path)
		if strings.Contains(got, "rtk-hook agy") {
			t.Fatalf("managed rtk hook remains:\n%s", got)
		}
		if !strings.Contains(got, "my-own-hook") {
			t.Fatalf("foreign rtk hook in shared entry removed:\n%s", got)
		}
		if HasAntigravityRtkHook() {
			t.Fatal("mixed rtk entry must not verify as wired")
		}
	})

	t.Run("codegraph mixed", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120},{"type":"command","command":"my-own-hook"}]}],"PreInvocation":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}}`
		path := writeAntigravityHooks(t, home, in)
		InstallAntigravityCodegraphIndexHook()
		if got := readFileString(t, path); got != in {
			t.Fatalf("install changed mixed codegraph group:\n%s", got)
		}
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("mixed codegraph group must not verify as wired")
		}
		RemoveAntigravityCodegraphIndexHook()
		got := readFileString(t, path)
		if strings.Contains(got, "agy-hook codegraph-index") {
			t.Fatalf("managed codegraph hook remains:\n%s", got)
		}
		if !strings.Contains(got, "my-own-hook") || !strings.Contains(got, `"PostToolUse"`) {
			t.Fatalf("foreign codegraph hook removed:\n%s", got)
		}
		if strings.Contains(got, `"PreInvocation"`) {
			t.Fatalf("emptied managed event remains:\n%s", got)
		}
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("codegraph group must not verify after remove")
		}
	})

	t.Run("projectmem mixed", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"projectmem-context":{"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15},{"type":"command","command":"my-own-hook"}]}}`
		path := writeAntigravityHooks(t, home, in)
		if InstallAntigravityProjectmemHook() {
			t.Fatal("install over mixed projectmem group reported success")
		}
		RemoveAntigravityProjectmemHook()
		got := readFileString(t, path)
		if strings.Contains(got, "projectmem-hook agy") {
			t.Fatalf("managed projectmem hook remains:\n%s", got)
		}
		if !strings.Contains(got, "my-own-hook") {
			t.Fatalf("foreign projectmem hook removed:\n%s", got)
		}
		if HasAntigravityProjectmemHook() {
			t.Fatal("mixed projectmem group must not verify as wired")
		}
	})
}

// Install refusals name the foreign group and hooks.json path.
func TestAntigravityForeignInstallWarns(t *testing.T) {
	cases := []struct {
		name  string
		hooks string
		group string
		run   func()
	}{
		{
			name:  "rtk",
			hooks: `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			group: "rtk",
			run:   func() { InstallAntigravityRtkHook() },
		},
		{
			name:  "codegraph",
			hooks: `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			group: "tokless-codegraph-index",
			run:   InstallAntigravityCodegraphIndexHook,
		},
		{
			name:  "projectmem",
			hooks: `{"projectmem-context":{"SessionStart":[{"type":"command","command":"my-own-hook"}]}}`,
			group: "projectmem-context",
			run:   func() { InstallAntigravityProjectmemHook() },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := antigravityResidualHome(t)
			path := writeAntigravityHooks(t, home, tc.hooks)
			out, _ := util.CaptureLogs(func() error {
				tc.run()
				return nil
			})
			if !strings.Contains(out, tc.group) || !strings.Contains(out, path) {
				t.Fatalf("refusal warning must name group and hooks.json path, got:\n%s", out)
			}
		})
	}
}

// Optional boolean enabled keys are accepted and preserved on install.
func TestAntigravityEnabledGroupKey(t *testing.T) {
	t.Run("rtk enabled false", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"rtk":{"enabled":false,"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}]}}`
		path := writeAntigravityHooks(t, home, in)
		if !HasAntigravityRtkHook() {
			t.Fatal("enabled:false rtk group must verify as wired")
		}
		if !InstallAntigravityRtkHook() {
			t.Fatal("install failed on enabled:false rtk group")
		}
		got := readFileString(t, path)
		if !strings.Contains(got, `"enabled":false`) || !strings.Contains(got, "rtk-hook agy") {
			t.Fatalf("install did not preserve enabled:false:\n%s", got)
		}
		RemoveAntigravityRtkHook()
		if HasAntigravityRtkHook() {
			t.Fatal("rtk hook still verifies after remove")
		}
		if got := readFileString(t, path); strings.Contains(got, `"rtk"`) {
			t.Fatalf("rtk group remains after remove:\n%s", got)
		}
	})

	t.Run("codegraph enabled false", func(t *testing.T) {
		home := antigravityResidualHome(t)
		cmd := toklessCommand("agy-hook", "codegraph-index")
		in := `{"tokless-codegraph-index":{"enabled":false,"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"` + cmd + `","timeout":120}]}],"PreInvocation":[{"type":"command","command":"` + cmd + `","timeout":120}]}}`
		path := writeAntigravityHooks(t, home, in)
		if !HasAntigravityCodegraphIndexHook() {
			t.Fatal("enabled:false codegraph group must verify as wired")
		}
		InstallAntigravityCodegraphIndexHook()
		got := readFileString(t, path)
		if !strings.Contains(got, `"enabled":false`) {
			t.Fatalf("install did not preserve enabled:false:\n%s", got)
		}
		RemoveAntigravityCodegraphIndexHook()
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("codegraph hook still verifies after remove")
		}
		if got := readFileString(t, path); strings.Contains(got, `"tokless-codegraph-index"`) {
			t.Fatalf("codegraph group remains after remove:\n%s", got)
		}
	})

	t.Run("projectmem enabled false", func(t *testing.T) {
		home := antigravityResidualHome(t)
		cmd := toklessCommand("projectmem-hook", "agy")
		in := `{"projectmem-context":{"enabled":false,"SessionStart":[{"type":"command","command":"` + cmd + `","timeout":15}]}}`
		path := writeAntigravityHooks(t, home, in)
		if !HasAntigravityProjectmemHook() {
			t.Fatal("enabled:false projectmem group must verify as wired")
		}
		if !InstallAntigravityProjectmemHook() {
			t.Fatal("install failed on enabled:false projectmem group")
		}
		got := readFileString(t, path)
		if !strings.Contains(got, `"enabled":false`) {
			t.Fatalf("install did not preserve enabled:false:\n%s", got)
		}
		RemoveAntigravityProjectmemHook()
		if HasAntigravityProjectmemHook() {
			t.Fatal("projectmem hook still verifies after remove")
		}
		if got := readFileString(t, path); strings.Contains(got, `"projectmem-context"`) {
			t.Fatalf("projectmem group remains after remove:\n%s", got)
		}
	})

	t.Run("non-boolean enabled is foreign", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"rtk":{"enabled":"no","PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}]}}`
		path := writeAntigravityHooks(t, home, in)
		if HasAntigravityRtkHookCanonical() {
			t.Fatal("non-boolean enabled must not verify")
		}
		if InstallAntigravityRtkHook() {
			t.Fatal("install overwrote non-boolean enabled group")
		}
		RemoveAntigravityRtkHook()
		got := readFileString(t, path)
		if strings.Contains(got, "rtk-hook agy") {
			t.Fatalf("managed rtk hook remains:\n%s", got)
		}
		if !strings.Contains(got, `"enabled":"no"`) {
			t.Fatalf("foreign enabled value removed:\n%s", got)
		}
		if HasAntigravityRtkHook() {
			t.Fatal("non-boolean enabled group verified after remove")
		}
	})
}

// Real legacy shapes (null event placeholders, --script/--sync tails) are
// recognized and cleaned/migrated.
func TestAntigravityRealLegacyShapes(t *testing.T) {
	t.Run("rtk null events migrate", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"rtk":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless rtk-hook agy","timeout":10}]}],"PostToolUse":null,"PreInvocation":null,"PostInvocation":null,"Stop":null}}`
		path := writeAntigravityHooks(t, home, in)
		if HasAntigravityRtkHookCanonical() {
			t.Fatal("legacy rtk shape must not verify")
		}
		if !InstallAntigravityRtkHook() || !HasAntigravityRtkHook() {
			t.Fatal("legacy rtk null-event shape was not migrated")
		}
		got := readFileString(t, path)
		if strings.Contains(got, "null") || strings.Contains(got, `"timeout"`) {
			t.Fatalf("legacy null/timeout residue remains:\n%s", got)
		}
		RemoveAntigravityRtkHook()
		if HasAntigravityRtkHook() {
			t.Fatal("migrated rtk hook still verifies after remove")
		}
	})

	t.Run("rtk rewrite script migrates", func(t *testing.T) {
		home := antigravityResidualHome(t)
		script := filepath.Join(home, ".gemini", "config", "tokless", "rtk-rewrite.sh")
		if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		command, err := json.Marshal(script)
		if err != nil {
			t.Fatal(err)
		}
		in := `{"rtk":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":` + string(command) + `,"timeout":10}]}]}}`
		writeAntigravityHooks(t, home, in)
		if !InstallAntigravityRtkHook() || !HasAntigravityRtkHook() {
			t.Fatal("legacy rewrite-script rtk hook was not migrated")
		}
		if _, err := os.Stat(script); !os.IsNotExist(err) {
			t.Fatalf("legacy rewrite script remains: %v", err)
		}
	})

	t.Run("codegraph sync migrates", func(t *testing.T) {
		home := antigravityResidualHome(t)
		in := `{"tokless-codegraph-index":{"PreInvocation":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index --sync","timeout":120}]}]}}`
		path := writeAntigravityHooks(t, home, in)
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("legacy --sync codegraph shape must not verify")
		}
		InstallAntigravityCodegraphIndexHook()
		if !HasAntigravityCodegraphIndexHook() {
			t.Fatalf("legacy --sync codegraph shape was not migrated:\n%s", readFileString(t, path))
		}
		got := readFileString(t, path)
		if strings.Contains(got, "--sync") {
			t.Fatalf("legacy --sync tail remains:\n%s", got)
		}
		RemoveAntigravityCodegraphIndexHook()
		if HasAntigravityCodegraphIndexHook() {
			t.Fatal("codegraph hook still verifies after remove")
		}
	})

	t.Run("legacy context-mode null events and script tail", func(t *testing.T) {
		home := antigravityResidualHome(t)
		hooks := `{
			"mine":{"SessionStart":[{"type":"command","command":"my-own-hook"}]},
			"tokless-context-mode":{
				"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless context-mode-hook agy pretooluse --script /x/y.mjs","timeout":10}]}],
				"PostToolUse":null,"PreInvocation":null,"PostInvocation":null,"Stop":null
			}
		}`
		path := writeAntigravityHooks(t, home, hooks)
		CleanupLegacyAntigravityContextMode()
		got := readFileString(t, path)
		if strings.Contains(got, "tokless-context-mode") || strings.Contains(got, "--script") {
			t.Fatalf("legacy null-event/script shape remains:\n%s", got)
		}
		if !strings.Contains(got, "my-own-hook") {
			t.Fatalf("foreign hook removed:\n%s", got)
		}
	})
}

// CleanupDeadIdeHooks leaves Gemini CLI's shared settings hooks alone.
func TestCleanupDeadIdeHooksPreservesGeminiCliSettings(t *testing.T) {
	home := antigravityResidualHome(t)
	settings := filepath.Join(home, ".gemini", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"hooks":{"BeforeTool":[{"matcher":"","hooks":[{"type":"command","command":"context-mode hook gemini-cli beforetool"}]}],"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"context-mode hook gemini-cli sessionstart"}]}],"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index"}]}]}}`
	if err := os.WriteFile(settings, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	CleanupDeadIdeHooks()
	got := readFileString(t, settings)
	if strings.Contains(got, "agy-hook codegraph-index") {
		t.Fatalf("stale codegraph hook remains:\n%s", got)
	}
	for _, kept := range []string{"context-mode hook gemini-cli beforetool", "context-mode hook gemini-cli sessionstart"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("Gemini CLI hook %q removed:\n%s", kept, got)
		}
	}
}

// Has and Remove agree across managed, legacy, mixed, and foreign fixtures:
// after Remove, Has is always false.
func TestAntigravityHasRemoveSymmetry(t *testing.T) {
	type fixture struct {
		name   string
		hooks  string
		has    func() bool
		remove func()
	}
	fixtures := []fixture{
		{
			name:   "rtk current",
			hooks:  `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}]}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "rtk legacy empty matcher",
			hooks:  `{"rtk":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless rtk-hook agy","timeout":10}]}]}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "rtk legacy null events",
			hooks:  `{"rtk":{"PreToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless rtk-hook agy","timeout":10}]}],"PostToolUse":null,"Stop":null}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "rtk enabled false",
			hooks:  `{"rtk":{"enabled":false,"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}]}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "rtk mixed events",
			hooks:  `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}],"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "rtk mixed entry",
			hooks:  `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"},{"type":"command","command":"my-own-hook"}]}]}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "rtk foreign",
			hooks:  `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			has:    HasAntigravityRtkHook,
			remove: RemoveAntigravityRtkHook,
		},
		{
			name:   "codegraph current",
			hooks:  `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}],"PreInvocation":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}}`,
			has:    HasAntigravityCodegraphIndexHook,
			remove: RemoveAntigravityCodegraphIndexHook,
		},
		{
			name:   "codegraph legacy sync",
			hooks:  `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index --sync","timeout":120}]}],"PreInvocation":[{"type":"command","command":"tokless agy-hook codegraph-index --sync","timeout":120}]}}`,
			has:    HasAntigravityCodegraphIndexHook,
			remove: RemoveAntigravityCodegraphIndexHook,
		},
		{
			name:   "codegraph enabled false",
			hooks:  `{"tokless-codegraph-index":{"enabled":false,"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}],"PreInvocation":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}}`,
			has:    HasAntigravityCodegraphIndexHook,
			remove: RemoveAntigravityCodegraphIndexHook,
		},
		{
			name:   "codegraph mixed",
			hooks:  `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120},{"type":"command","command":"my-own-hook"}]}]}}`,
			has:    HasAntigravityCodegraphIndexHook,
			remove: RemoveAntigravityCodegraphIndexHook,
		},
		{
			name:   "codegraph foreign",
			hooks:  `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			has:    HasAntigravityCodegraphIndexHook,
			remove: RemoveAntigravityCodegraphIndexHook,
		},
		{
			name:   "projectmem current",
			hooks:  `{"projectmem-context":{"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15}]}}`,
			has:    HasAntigravityProjectmemHook,
			remove: RemoveAntigravityProjectmemHook,
		},
		{
			name:   "projectmem legacy name",
			hooks:  `{"tokless-projectmem":{"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15}]}}`,
			has:    HasAntigravityProjectmemHook,
			remove: RemoveAntigravityProjectmemHook,
		},
		{
			name:   "projectmem enabled false",
			hooks:  `{"projectmem-context":{"enabled":false,"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15}]}}`,
			has:    HasAntigravityProjectmemHook,
			remove: RemoveAntigravityProjectmemHook,
		},
		{
			name:   "projectmem mixed",
			hooks:  `{"projectmem-context":{"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15},{"type":"command","command":"my-own-hook"}]}}`,
			has:    HasAntigravityProjectmemHook,
			remove: RemoveAntigravityProjectmemHook,
		},
		{
			name:   "projectmem foreign",
			hooks:  `{"projectmem-context":{"SessionStart":[{"type":"command","command":"my-own-hook"}]}}`,
			has:    HasAntigravityProjectmemHook,
			remove: RemoveAntigravityProjectmemHook,
		},
	}
	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			home := antigravityResidualHome(t)
			writeAntigravityHooks(t, home, tc.hooks)
			tc.remove()
			if tc.has() {
				t.Fatalf("Has true after Remove for %s", tc.name)
			}
		})
	}
}

// A context-mode group emptied by legacy cleanup is deleted even when only
// enabled or null-event placeholders would remain.
func TestCleanupLegacyContextModeEmptiedGroupsWithEnabledOrNull(t *testing.T) {
	home := antigravityResidualHome(t)
	hooks := `{
		"mine":{"SessionStart":[{"type":"command","command":"my-own-hook"}]},
		"context-mode":{"enabled":false,"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"context-mode hook antigravity-cli pretooluse"}]}]},
		"other":{"Stop":null,"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless context-mode-hook agy pretooluse"}]}]}
	}`
	path := writeAntigravityHooks(t, home, hooks)
	CleanupLegacyAntigravityContextMode()
	got := readFileString(t, path)
	for _, gone := range []string{`"context-mode":`, `"other":`} {
		if strings.Contains(got, gone) {
			t.Fatalf("emptied group %q remains:\n%s", gone, got)
		}
	}
	if !strings.Contains(got, "my-own-hook") {
		t.Fatalf("foreign group removed:\n%s", got)
	}
}
