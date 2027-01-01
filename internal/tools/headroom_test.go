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

func setupHeadroomHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+string(os.PathSeparator)+".config")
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
	// A fake OpenCode v1 keeps v1 detection hermetic on machines with only
	// v2 installed, where opencode wiring would otherwise no-op vacuously.
	if util.IsWin {
		if err := os.WriteFile(filepath.Join(fakeBin, "opencode.bat"), []byte("@echo off\r\necho 1.0.0\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(filepath.Join(fakeBin, "opencode"), []byte("#!/bin/sh\necho 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TOKLESS_TEST", "1")
	agents.SetIdeProjectRoot(home)
	ConfigureInstructionConflicts(true)
	plugin := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	if util.IsWin {
		plugin = filepath.Join(plugin, "Lib", "site-packages")
	} else {
		plugin = filepath.Join(plugin, "lib", "python3.13", "site-packages")
	}
	plugin = filepath.Join(plugin, "headroom", "providers", "opencode", "_dist", "entry.opencode.js")
	if err := util.WriteFile(plugin, "export default async () => ({})\n"); err != nil {
		t.Fatal(err)
	}
	// Hermetic agent state: existing config dirs make detectAgent's
	// TOKLESS_TEST config fallback fire under any HOME, so proxy wiring
	// runs for real instead of vacuously no-oping.
	for _, id := range []string{"claude", "codex", "opencode", "omp", "kilo", "pi", "droid", "antigravity"} {
		if a := core.GetAgent(id); a != nil && a.ConfigDir != nil {
			if err := util.EnsureDir(a.ConfigDir()); err != nil {
				t.Fatalf("setup headroom home %s: %v", id, err)
			}
		}
	}
	t.Cleanup(func() { util.SetHomeOverride(""); agents.SetIdeProjectRoot(""); ConfigureInstructionConflicts(false) })
	return home
}

func TestHeadroomMapsEveryRegisteredAgent(t *testing.T) {
	for _, agent := range core.AgentIDs() {
		if _, ok := headroom.WireFor[agent]; !ok {
			t.Errorf("missing WireFor mapping for registered agent %q", agent)
		}
		if _, ok := headroom.UnwireFor[agent]; !ok {
			t.Errorf("missing UnwireFor mapping for registered agent %q", agent)
		}
		if _, ok := headroom.VerifyFor[agent]; !ok {
			t.Errorf("missing VerifyFor mapping for registered agent %q", agent)
		}
	}
}

func TestHeadroomWiresEverySupportedAgentIdempotently(t *testing.T) {
	home := setupHeadroomHome(t)
	if err := util.WriteFile(util.OpenCodePathsResolved().Config, `{"$schema":"https://opencode.ai/config.json","theme":"dark","provider":{"prov-a":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"https://api.provider-a.test/v1","apiKey":"k"},"models":{"m-1":{}}}}}
`); err != nil {
		t.Fatal(err)
	}
	ompModels := filepath.Join(agents.OmpAgentDirResolved(), "models.yml")
	if ompModels != "" {
		if err := util.WriteFile(ompModels, "models:\n  claude-sonnet:\n    id: claude-sonnet\n"); err != nil {
			t.Fatal(err)
		}
		if err := util.WriteFile(filepath.Join(agents.OmpAgentDirResolved(), "config.yml"), ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := util.WriteFile(filepath.Join(util.ClinePathsResolved().DataDir, "settings", "providers.json"), `{"providers":{"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"k","model":"m"}}}}`); err != nil {
		t.Fatal(err)
	}
	grokConfig := filepath.Join(home, ".grok", "config.toml")
	if err := os.MkdirAll(filepath.Dir(grokConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(grokConfig, "[models]\n\n[model_providers.demo]\nbase_url = \"https://demo.example/v1\"\napi_key = \"sk-demo\"\n"); err != nil {
		t.Fatal(err)
	}
	// copilot/cline applicability and Detect are CLI-based; fake CLIs make
	// them hermetically applicable under any HOME.
	cliBin := t.TempDir()
	for _, cli := range []string{"copilot", "cline"} {
		if err := os.WriteFile(filepath.Join(cliBin, cli), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if util.IsWin {
			if err := os.WriteFile(filepath.Join(cliBin, cli+".bat"), []byte("@echo off\r\nexit /b 0\r\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("PATH", cliBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, agent := range []string{"claude", "codex", "opencode", "omp", "kilo", "pi", "droid", "antigravity", "copilot", "cline"} {
		t.Run(agent, func(t *testing.T) {
			for i := 0; i < 2; i++ {
				ok, err := headroom.WireFor[agent](core.RunOpts{})
				if err != nil || !ok || !headroomVerify(agent) {
					t.Fatalf("wire %d = %v, %v; verify=%v", i+1, ok, err, headroomVerify(agent))
				}
			}
			ok, err := headroom.UnwireFor[agent](core.RunOpts{})
			if err != nil || !ok || headroomVerify(agent) {
				t.Fatalf("unwire = %v, %v; verify=%v", ok, err, headroomVerify(agent))
			}
		})
	}
}

// Half-wired Copilot (CLI wired, VS Code applicable but unwired) must still
// be seen as present and unwired through the shared proxy helpers.
func TestHeadroomUnwireCopilotHalfWired(t *testing.T) {
	home := setupHeadroomHome(t)
	shimDir := filepath.Dir(util.ToklessPersistedAbs())
	if shimDir == "." || shimDir == "" {
		t.Fatal("unexpected tokless shim dir")
	}
	realBin := t.TempDir()
	copilot := "copilot"
	if util.IsWin {
		copilot = "copilot.cmd"
	}
	if err := os.WriteFile(filepath.Join(realBin, copilot), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if util.IsWin {
		if err := os.WriteFile(filepath.Join(realBin, "copilot.bat"), []byte("@echo off\r\nexit /b 0\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", realBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ext := filepath.Join(home, "extensions")
	if err := os.MkdirAll(filepath.Join(ext, "github.copilot-chat-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSCODE_EXTENSIONS", ext)
	if !agents.CopilotVSCodeProxyApplicable() {
		t.Fatal("VS Code surface should be applicable")
	}
	if changed, _ := agents.ConfigureCopilotCLIProxy(); !changed {
		t.Fatal("CLI proxy not wired")
	}
	if agents.CopilotProxyWired() {
		t.Fatal("CLI-only wiring must not verify while VS Code surface applies")
	}
	if !agents.CopilotProxyPresent() || !agents.ProxyAgentPresent("copilot") {
		t.Fatal("half-wired Copilot not reported present")
	}
	if got := headroom.WiredAnyFor["copilot"](); got == nil || !*got {
		t.Fatalf("headroom WiredAnyFor[copilot] = %v, want true", got)
	}
	ok, err := headroom.UnwireFor["copilot"](core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("unwire half-wired Copilot = %v, %v", ok, err)
	}
	if agents.CopilotProxyPresent() {
		t.Fatal("Copilot proxy wiring remains after unwire")
	}
}

// Cursor is a manual agent: no config tokless writes, wiring
// is a no-op, and verify always passes (nothing observable to check).
func TestHeadroomManualAgentsAreNoOps(t *testing.T) {
	setupHeadroomHome(t)
	for _, agent := range []string{"cursor"} {
		ok, err := headroom.WireFor[agent](core.RunOpts{})
		if err != nil || !ok {
			t.Fatalf("wire %s = %v, %v", agent, ok, err)
		}
		if !headroomVerify(agent) {
			t.Fatalf("verify %s = false", agent)
		}
		ok, err = headroom.UnwireFor[agent](core.RunOpts{})
		if err != nil || ok {
			t.Fatalf("manual unwire %s = %v, %v (want false,no-op)", agent, ok, err)
		}
	}
}

func TestHeadroomRefusesDirectUserServer(t *testing.T) {
	setupHeadroomHome(t)
	p := util.ClaudeCodePaths()
	original := `{"env":{"ANTHROPIC_BASE_URL":"http://user.example:9999"}}`
	if err := util.WriteFile(p.Settings, original); err != nil {
		t.Fatal(err)
	}
	ok, err := headroom.WireFor["claude"](core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("wire foreign BYOK endpoint = %v, %v (want takeover)", ok, err)
	}
	if !agents.ClaudeProxyWired() {
		t.Fatal("takeover should report wired")
	}
	raw, _ := util.ReadFileSafe(p.Settings)
	if !strings.Contains(raw, "x-headroom-base-url: http://user.example:9999") {
		t.Fatalf("user upstream not preserved via hop header: %s", raw)
	}
	if ok, err := headroom.UnwireFor["claude"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("unwire after takeover = %v, %v", ok, err)
	}
	raw, _ = util.ReadFileSafe(p.Settings)
	if raw != original {
		t.Fatalf("user file not restored byte-exactly: %s", raw)
	}
}

func TestHeadroomUnwireOmpPreexistingAndNoStateExactConfig(t *testing.T) {
	cases := []struct {
		name             string
		preexistingState bool
	}{
		{name: "preexisting ownership record", preexistingState: true},
		{name: "no ownership state", preexistingState: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupHeadroomHome(t)
			ompDir := agents.OmpAgentDirResolved()
			if err := util.EnsureDir(ompDir); err != nil {
				t.Fatal(err)
			}
			modelsPath := filepath.Join(ompDir, "models.yml")
			configPath := filepath.Join(ompDir, "config.yml")
			if err := util.WriteFile(modelsPath, "models:\n  x: y\n"); err != nil {
				t.Fatal(err)
			}
			if err := util.WriteFile(configPath, ""); err != nil {
				t.Fatal(err)
			}
			if changed, _ := agents.ConfigureOmpProxy(); !changed {
				t.Fatal("omp configure failed")
			}
			statePath := filepath.Join(util.ToklessDataDir(), "omp-role-prev")
			if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if tc.preexistingState {
				if changed, _ := agents.ConfigureOmpProxy(); changed {
					t.Fatal("preexisting exact configure should be a no-op")
				}
				if _, err := os.Stat(statePath); err != nil {
					t.Fatalf("preexisting ownership state not recorded: %v", err)
				}
			}
			modelsBefore, _ := util.ReadFileSafe(modelsPath)
			configBefore, _ := util.ReadFileSafe(configPath)
			ok, err := headroom.UnwireFor["omp"](core.RunOpts{})
			if err != nil {
				t.Fatalf("unwire error: %v", err)
			}
			if ok {
				t.Fatal("unwire should report no change when nothing is tokless-owned")
			}
			if got, _ := util.ReadFileSafe(modelsPath); got != modelsBefore {
				t.Fatalf("models.yml changed:\n%s", got)
			}
			if got, _ := util.ReadFileSafe(configPath); got != configBefore {
				t.Fatalf("config.yml changed:\n%s", got)
			}
		})
	}
}

func TestHeadroomWireRollsBackWhenPreferencePersistenceFails(t *testing.T) {
	setupHeadroomHome(t)
	oldSetPreference := setProxyRoutingEnabled
	setProxyRoutingEnabled = func(bool) error { return os.ErrPermission }
	t.Cleanup(func() { setProxyRoutingEnabled = oldSetPreference })

	ok, err := headroom.WireFor["claude"](core.RunOpts{})
	if ok || err == nil {
		t.Fatalf("wire = %v, %v; want preference failure", ok, err)
	}
	if agents.ClaudeProxyWired() {
		t.Fatal("agent remained wired after preference persistence failure")
	}
	if removed, err := headroom.UnwireFor["claude"](core.RunOpts{}); err != nil || removed {
		t.Fatalf("unwire after internal rollback = %v, %v; want ordinary unwired result", removed, err)
	}
}

func TestHeadroomWireRequiresProxyLifecycleLock(t *testing.T) {
	setupHeadroomHome(t)
	oldAcquire := acquireProxyLifecycleLock
	acquireProxyLifecycleLock = func() (func(), error) { return nil, os.ErrPermission }
	t.Cleanup(func() { acquireProxyLifecycleLock = oldAcquire })

	ok, err := headroom.WireFor["claude"](core.RunOpts{})
	if ok || err == nil || !strings.Contains(err.Error(), "proxy lifecycle lock") {
		t.Fatalf("wire = %v, %v; want lifecycle lock failure", ok, err)
	}
	if agents.ClaudeProxyWired() {
		t.Fatal("agent was wired after lifecycle lock failure")
	}
}

func TestHeadroomUnwireRequiresProxyLifecycleLock(t *testing.T) {
	setupHeadroomHome(t)
	if ok, err := headroom.WireFor["claude"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("wire = %v, %v", ok, err)
	}
	oldAcquire := acquireProxyLifecycleLock
	acquireProxyLifecycleLock = func() (func(), error) { return nil, os.ErrPermission }
	t.Cleanup(func() { acquireProxyLifecycleLock = oldAcquire })

	ok, err := headroom.UnwireFor["claude"](core.RunOpts{})
	if ok || err == nil || !strings.Contains(err.Error(), "proxy lifecycle lock") {
		t.Fatalf("unwire = %v, %v; want lifecycle lock failure", ok, err)
	}
	if !agents.ClaudeProxyWired() {
		t.Fatal("agent was unwired after lifecycle lock failure")
	}
}

func TestHeadroomWireRechecksDisabledPreferenceUnderLock(t *testing.T) {
	setupHeadroomHome(t)
	oldAcquire := acquireProxyLifecycleLock
	acquireProxyLifecycleLock = func() (func(), error) {
		if err := util.SetProxyRoutingEnabled(false); err != nil {
			t.Fatal(err)
		}
		return func() {}, nil
	}
	t.Cleanup(func() { acquireProxyLifecycleLock = oldAcquire })

	ok, err := headroom.WireFor["claude"](core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("wire = %v, %v; want disabled preference no-op", ok, err)
	}
	if agents.ClaudeProxyWired() {
		t.Fatal("wire changed agent after preference was disabled under lock")
	}
}

func TestHeadroomUnwireRechecksOwnershipUnderLock(t *testing.T) {
	setupHeadroomHome(t)
	if ok, err := headroom.WireFor["claude"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("wire = %v, %v", ok, err)
	}
	oldAcquire := acquireProxyLifecycleLock
	acquireProxyLifecycleLock = func() (func(), error) {
		path := util.ClaudeCodePaths().Settings
		if err := util.WriteFile(path, `{"env":{"ANTHROPIC_BASE_URL":"http://user.example:9999"}}`); err != nil {
			t.Fatal(err)
		}
		return func() {}, nil
	}
	t.Cleanup(func() { acquireProxyLifecycleLock = oldAcquire })

	ok, err := headroom.UnwireFor["claude"](core.RunOpts{})
	if err != nil || ok {
		t.Fatalf("unwire = %v, %v; want foreign endpoint preserved", ok, err)
	}
	raw, _ := util.ReadFileSafe(util.ClaudeCodePaths().Settings)
	if !strings.Contains(raw, "http://user.example:9999") {
		t.Fatalf("foreign endpoint was removed: %s", raw)
	}
}

func TestHeadroomVerifierRejectsForeignEndpoint(t *testing.T) {
	setupHeadroomHome(t)
	if ok, err := headroom.WireFor["claude"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("wire = %v, %v", ok, err)
	}
	p := util.ClaudeCodePaths()
	if err := util.WriteFile(p.Settings, `{"env":{"ANTHROPIC_BASE_URL":"http://user.example:9999"}}`); err != nil {
		t.Fatal(err)
	}
	if headroomVerify("claude") {
		t.Fatal("foreign endpoint must not verify as Tokless-managed")
	}
	if ok, err := headroom.UnwireFor["claude"](core.RunOpts{}); err != nil || ok {
		t.Fatalf("unwire foreign endpoint = %v, %v", ok, err)
	}
	raw, _ := util.ReadFileSafe(p.Settings)
	if !strings.Contains(raw, "http://user.example:9999") {
		t.Fatalf("unwire removed user value: %s", raw)
	}
}

func TestHeadroomWireRefusesOpenCodeBeforeWriting(t *testing.T) {
	setupHeadroomHome(t)
	config := util.OpenCodePathsResolved().Config
	if err := util.WriteFile(config, `{"provider":{}}`); err != nil {
		t.Fatal(err)
	}
	before, exists := util.ReadFileSafe(config)
	if !exists {
		t.Fatal("OpenCode config missing before wire")
	}
	plugin := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	if util.IsWin {
		plugin = filepath.Join(plugin, "Lib", "site-packages")
	} else {
		plugin = filepath.Join(plugin, "lib", "python3.13", "site-packages")
	}
	plugin = filepath.Join(plugin, "headroom", "providers", "opencode", "_dist", "entry.opencode.js")
	if err := os.Remove(plugin); err != nil {
		t.Fatal(err)
	}

	ok, err := headroom.WireFor["opencode"](core.RunOpts{})
	if ok || err == nil {
		t.Fatalf("wire = %v, %v; want pre-write plugin failure", ok, err)
	}
	if after, exists := util.ReadFileSafe(config); !exists || after != before {
		t.Fatalf("OpenCode config changed after failed wire: exists=%v, content=%q", exists, after)
	}
	if agents.OpenCodeProxyWired() {
		t.Fatal("OpenCode proxy became wired after pre-write failure")
	}
	if err := os.WriteFile(plugin, []byte("export default {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !agents.ConfigureProxyAgent("opencode") {
		t.Fatal("failed to create managed OpenCode wiring")
	}
	if ok, err := headroom.UnwireFor["opencode"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("unwire newly managed config = %v, %v; want removal", ok, err)
	}
	if agents.OpenCodeProxyWired() {
		t.Fatal("stale rollback state skipped removal")
	}
}

func TestHeadroomWireDryRunDoesNotLeaveRollbackState(t *testing.T) {
	setupHeadroomHome(t)
	if ok, err := headroom.WireFor["opencode"](core.RunOpts{DryRun: true}); err != nil || !ok {
		t.Fatalf("dry-run wire = %v, %v; want success", ok, err)
	}
	if ok, err := headroom.UnwireFor["opencode"](core.RunOpts{}); err != nil || ok {
		t.Fatalf("unwire after dry-run = %v, %v; want ordinary unwired result", ok, err)
	}
}

func TestHeadroomWireRefusesWhenBinMissing(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("TOKLESS_TEST", "") // real-mode install gate is active
	claudeBin := filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(claudeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { util.SetHomeOverride("") })

	if util.HeadroomInstalled() {
		t.Fatal("test precondition: headroom bin must be absent")
	}
	if !headroomWired("claude") {
		t.Fatal("test precondition: claude must be wire-applicable")
	}
	ok, err := headroom.WireFor["claude"](core.RunOpts{})
	if ok || err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("wire = %v, %v; want install-missing refusal", ok, err)
	}
	settings := util.ClaudeCodePaths().Settings
	if _, exists := util.ReadFileSafe(settings); exists {
		t.Fatal("config written despite missing headroom bin")
	}
}

// Deselect sees partial Kimi wiring; OAuth-only Kimi does not fail install.
func TestHeadroomKimiPartialAndNothingToWire(t *testing.T) {
	setupHeadroomHome(t)
	path := util.KimiPathsResolved().Config
	oauth := "[providers.\"managed:kimi-code\"]\ntype = \"kimi\"\napi_key = \"\"\nbase_url = \"https://api.kimi.com/coding/v1\"\n"
	if err := util.WriteFile(path, oauth); err != nil {
		t.Fatal(err)
	}
	WireHeadroomTools()
	if done, err := headroomWire("kimi")(core.RunOpts{}); !done || err != nil || !headroomVerify("kimi") {
		t.Fatalf("OAuth-only wire = %v, %v", done, err)
	}
	seed := "[providers.mine]\napi_key = \"k\"\nbase_url = \"https://api.mine.example/v1\"\n"
	if err := util.WriteFile(path, seed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := agents.ConfigureKimiProxy(); !changed {
		t.Fatal("not wired")
	}
	raw, _ := util.ReadFileSafe(path)
	// A second provider loses its wiring: Kimi is now partly routed.
	if err := util.WriteFile(path, strings.Replace(raw, "x-headroom-original-path", "x-removed", 1)); err != nil {
		t.Fatal(err)
	}
	verify := headroom.WiredAnyFor["kimi"]
	if agents.KimiProxyWired() || verify == nil || !*verify() {
		t.Fatal("partial wiring must count as wired for removal")
	}
	if done, err := headroomUnwire("kimi")(core.RunOpts{}); !done || err != nil {
		t.Fatalf("unwire = %v, %v", done, err)
	}
	raw, _ = util.ReadFileSafe(path)
	if strings.Contains(raw, "X-Tokless-Route") || !strings.Contains(raw, "https://api.mine.example/v1") {
		t.Fatalf("wiring left:\n%s", raw)
	}
}

// A provider that turns unsupported is released, not reported as failed.
func TestHeadroomKimiSkipsProviderTurnedUnsupported(t *testing.T) {
	setupHeadroomHome(t)
	path := util.KimiPathsResolved().Config
	if err := util.WriteFile(path, "[providers.mine]\napi_key = \"k\"\nbase_url = \"https://api.mine.example/v1\"\n"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := agents.ConfigureKimiProxy(); !changed {
		t.Fatal("not wired")
	}
	raw, _ := util.ReadFileSafe(path)
	if err := util.WriteFile(path, strings.Replace(raw, "api_key", "type = \"anthropic\"\napi_key", 1)); err != nil {
		t.Fatal(err)
	}
	if done, err := headroomWire("kimi")(core.RunOpts{}); !done || err != nil {
		t.Fatalf("wire = %v, %v", done, err)
	}
	raw, _ = util.ReadFileSafe(path)
	if agents.KimiProxyPresent() || !strings.Contains(raw, "https://api.mine.example/v1") {
		t.Fatalf("provider not released:\n%s", raw)
	}
}
