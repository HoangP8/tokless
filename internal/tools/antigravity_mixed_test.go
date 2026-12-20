package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func antigravityToolTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	chdirTemp(t)
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("TOKLESS_TEST", "1")
	agents.SetIdeProjectRoot(home)
	t.Cleanup(func() {
		util.SetHomeOverride("")
		agents.SetIdeProjectRoot("")
	})
	return home
}

func writeAntigravityToolHooks(t *testing.T, home, content string) string {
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

// Tool-level WireFor/UnwireFor on mixed and foreign hook groups: wire refuses
// without clobbering user hooks, unwire removes only tokless handlers.
func TestAntigravityToolWireUnwireMixedAndForeign(t *testing.T) {
	cases := []struct {
		name    string
		hooks   string
		managed string
		tool    *core.ToolManifest
		has     func() bool
	}{
		{
			name:    "rtk mixed",
			hooks:   `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"tokless rtk-hook agy"}]}],"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			managed: "rtk-hook agy",
			tool:    rtk,
			has:     agents.HasAntigravityRtkHook,
		},
		{
			name:    "rtk foreign",
			hooks:   `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			managed: "rtk-hook agy",
			tool:    rtk,
			has:     agents.HasAntigravityRtkHook,
		},
		{
			name:    "codegraph mixed",
			hooks:   `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120},{"type":"command","command":"my-own-hook"}]}],"PreInvocation":[{"type":"command","command":"tokless agy-hook codegraph-index","timeout":120}]}}`,
			managed: "agy-hook codegraph-index",
			tool:    codegraph,
			has:     agents.HasAntigravityCodegraphIndexHook,
		},
		{
			name:    "codegraph foreign",
			hooks:   `{"tokless-codegraph-index":{"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`,
			managed: "agy-hook codegraph-index",
			tool:    codegraph,
			has:     agents.HasAntigravityCodegraphIndexHook,
		},
		{
			name:    "projectmem mixed",
			hooks:   `{"projectmem-context":{"SessionStart":[{"type":"command","command":"tokless projectmem-hook agy","timeout":15},{"type":"command","command":"my-own-hook"}]}}`,
			managed: "projectmem-hook agy",
			tool:    projectmem,
			has:     agents.HasAntigravityProjectmemHook,
		},
		{
			name:    "projectmem foreign",
			hooks:   `{"projectmem-context":{"SessionStart":[{"type":"command","command":"my-own-hook"}]}}`,
			managed: "projectmem-hook agy",
			tool:    projectmem,
			has:     agents.HasAntigravityProjectmemHook,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := antigravityToolTestHome(t)
			path := writeAntigravityToolHooks(t, home, tc.hooks)
			wire, ok := tc.tool.WireFor["antigravity"]
			if !ok {
				t.Fatal("missing antigravity WireFor")
			}
			wired, err := wire(core.RunOpts{})
			if err != nil {
				t.Fatalf("wire error: %v", err)
			}
			if wired {
				t.Fatal("wire reported success over mixed/foreign group")
			}
			if verify, ok := tc.tool.VerifyFor["antigravity"]; ok {
				if r := verify(); r == nil || *r {
					t.Fatalf("verify reported wired after refused wire: %v", r)
				}
			}
			unwire, ok := tc.tool.UnwireFor["antigravity"]
			if !ok {
				t.Fatal("missing antigravity UnwireFor")
			}
			unwired, err := unwire(core.RunOpts{})
			if err != nil {
				t.Fatalf("unwire error: %v", err)
			}
			if !unwired {
				t.Fatal("unwire did not report success")
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read hooks: %v", err)
			}
			got := string(raw)
			if strings.Contains(got, tc.managed) {
				t.Fatalf("tokless hook remains after unwire:\n%s", got)
			}
			if !strings.Contains(got, "my-own-hook") {
				t.Fatalf("foreign hook removed:\n%s", got)
			}
			if tc.has() {
				t.Fatal("hook still verifies after unwire")
			}
			if verify, ok := tc.tool.VerifyFor["antigravity"]; ok {
				if r := verify(); r == nil || *r {
					t.Fatalf("verify reported wired after unwire: %v", r)
				}
			}
		})
	}
}

// A mixed rtk group counts as present/owned so init and unwire see it, but
// canonical verify rejects it. Unwire strips the working handler and both
// rtk permission entries without touching user hooks or permissions.
func TestAntigravityRtkMixedGroupWiredOwnedAndUnwirePermissions(t *testing.T) {
	home := antigravityToolTestHome(t)
	cmd := util.PersistedToklessCommand(util.ToklessPersistedAbs(), "rtk-hook", "agy")
	hooks := `{"rtk":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"` + cmd + `"}]}],"PostToolUse":[{"matcher":"","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`
	hooksPath := writeAntigravityToolHooks(t, home, hooks)

	settingsPaths := []string{
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(home, ".gemini", "settings.json"),
	}
	const settings = `{"permissions":{"allow":["command(rtk)","command(rtk )","Read(./**)"]}}`
	for _, p := range settingsPaths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	wiredAny := rtk.WiredAnyFor["antigravity"]()
	if wiredAny == nil || !*wiredAny {
		t.Fatalf("WiredAny false for mixed rtk group: %v", wiredAny)
	}
	if !rtk.OwnedFor("antigravity") {
		t.Fatal("Owned false for mixed rtk group")
	}
	verify := rtk.VerifyFor["antigravity"]()
	if verify == nil || *verify {
		t.Fatalf("Verify true for mixed rtk group: %v", verify)
	}
	if !agents.HasAntigravityRtkHook() {
		t.Fatal("loose Has false for mixed rtk group")
	}
	if agents.HasAntigravityRtkHookCanonical() {
		t.Fatal("canonical Has true for mixed rtk group")
	}

	unwire, ok := rtk.UnwireFor["antigravity"]
	if !ok {
		t.Fatal("missing antigravity UnwireFor")
	}
	unwired, err := unwire(core.RunOpts{})
	if err != nil {
		t.Fatalf("unwire error: %v", err)
	}
	if !unwired {
		t.Fatal("unwire did not report success")
	}

	raw, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatalf("read hooks: %v", err)
	}
	got := string(raw)
	if strings.Contains(got, cmd) || strings.Contains(got, "rtk-hook agy") {
		t.Fatalf("rtk handler remains after unwire:\n%s", got)
	}
	if !strings.Contains(got, "my-own-hook") {
		t.Fatalf("foreign hook removed:\n%s", got)
	}
	for _, p := range settingsPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read settings %s: %v", p, err)
		}
		body := string(data)
		for _, gone := range []string{`"command(rtk)"`, `"command(rtk )"`} {
			if strings.Contains(body, gone) {
				t.Fatalf("%s still contains %s:\n%s", p, gone, body)
			}
		}
		if !strings.Contains(body, `"Read(./**)"`) {
			t.Fatalf("%s lost user permission:\n%s", p, body)
		}
	}
	if r := rtk.WiredAnyFor["antigravity"](); r == nil || *r {
		t.Fatalf("WiredAny true after unwire: %v", r)
	}
	if rtk.OwnedFor("antigravity") {
		t.Fatal("Owned true after unwire")
	}
}
