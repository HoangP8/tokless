package tools

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func copilotTestHome(t *testing.T) string {
	t.Setenv("TOKLESS_TEST", "1")
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("COPILOT_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("LOCALAPPDATA", filepath.Join(tmp, "AppData", "Local"))
	t.Setenv("APPDATA", filepath.Join(tmp, "AppData", "Roaming"))
	util.SetHomeOverride(tmp)
	agents.SetIdeProjectRoot(tmp)
	return tmp
}

func TestCopilotPathsResolvedDefaults(t *testing.T) {
	tmp := copilotTestHome(t)
	p := util.CopilotPathsResolved()
	if p.Dir != filepath.Join(tmp, ".copilot") {
		t.Fatalf("Dir: want %s, got %s", filepath.Join(tmp, ".copilot"), p.Dir)
	}
	if p.McpConfig != filepath.Join(tmp, ".copilot", "mcp-config.json") {
		t.Fatalf("McpConfig mismatch")
	}
	if p.Instructions != filepath.Join(tmp, ".copilot", "copilot-instructions.md") {
		t.Fatalf("Instructions mismatch")
	}
	if p.HooksDir != filepath.Join(tmp, ".copilot", "hooks") {
		t.Fatalf("HooksDir mismatch")
	}
}

func TestCopilotPathsResolvedEnv(t *testing.T) {
	copilotTestHome(t)
	tmp := t.TempDir()
	t.Setenv("COPILOT_HOME", tmp)
	p := util.CopilotPathsResolved()
	if p.Dir != tmp {
		t.Fatalf("COPILOT_HOME not honored: got %s", p.Dir)
	}
}

func TestCopilotPathsResolvedXDG(t *testing.T) {
	copilotTestHome(t)
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("COPILOT_HOME", "")
	p := util.CopilotPathsResolved()
	if p.Dir != filepath.Join(tmp, "copilot") {
		t.Fatalf("XDG_CONFIG_HOME not honored: got %s", p.Dir)
	}
}

func TestConfigureCopilotMcp_Codegraph(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	changed, f := agents.ConfigureCopilotMcp("codegraph")
	if !changed {
		t.Fatal("first call should change")
	}
	if f != util.CopilotPathsResolved().McpConfig {
		t.Fatalf("wrong file: %s", f)
	}

	raw, ok := util.ReadFileSafe(f)
	if !ok {
		t.Fatal("MCP config not written")
	}
	if !strings.Contains(raw, "mcpServers") {
		t.Fatal("missing mcpServers key")
	}
	if !strings.Contains(raw, "codegraph") {
		t.Fatal("missing codegraph entry")
	}
	if !strings.Contains(raw, `"local"`) {
		t.Fatal("missing type:local in raw JSON")
	}
	if !strings.Contains(raw, `"tools"`) {
		t.Fatal("missing tools key")
	}
	if !strings.Contains(raw, `"*"`) {
		t.Fatal("missing wildcard tool")
	}
	if !strings.Contains(raw, "run-mcp") {
		t.Fatal("codegraph must use Tokless readiness proxy")
	}

	// Idempotent re-run
	changed2, _ := agents.ConfigureCopilotMcp("codegraph")
	if changed2 {
		t.Fatal("re-run should not change")
	}
}

func TestConfigureCopilotMcp_ContextMode(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	changed, f := agents.ConfigureCopilotMcp("context-mode")
	if !changed {
		t.Fatal("first call should change")
	}

	raw, _ := util.ReadFileSafe(f)
	if !strings.Contains(raw, "context-mode") {
		t.Fatal("missing context-mode entry")
	}
	if !strings.Contains(raw, "run-mcp") || !strings.Contains(raw, "--context-mode") {
		t.Fatal("context-mode should use bounded tokless MCP proxy")
	}
	if !strings.Contains(raw, "CONTEXT_MODE_PLATFORM") || !strings.Contains(raw, "copilot-cli") {
		t.Fatalf("missing CONTEXT_MODE_PLATFORM=copilot-cli env: %s", raw)
	}
	if !strings.Contains(raw, "CONTEXT_MODE_COPILOT_PLUGIN") {
		t.Fatalf("missing CONTEXT_MODE_COPILOT_PLUGIN env: %s", raw)
	}
	changed2, _ := agents.ConfigureCopilotMcp("context-mode")
	if changed2 {
		t.Fatal("second call should be no-op when env already set")
	}
}

func TestCopilotMcpHas(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	if agents.CopilotMcpHas("codegraph") {
		t.Fatal("should not have before install")
	}
	agents.ConfigureCopilotMcp("codegraph")
	if !agents.CopilotMcpHas("codegraph") {
		t.Fatal("should have after install")
	}
}

func TestRemoveCopilotMcp(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	agents.ConfigureCopilotMcp("codegraph")
	if !agents.CopilotMcpHas("codegraph") {
		t.Fatal("precondition: should have codegraph")
	}
	removed := agents.RemoveCopilotMcp("codegraph")
	if !removed {
		t.Fatal("should remove")
	}
	if agents.CopilotMcpHas("codegraph") {
		t.Fatal("should not have after remove")
	}
	removed2 := agents.RemoveCopilotMcp("codegraph")
	if removed2 {
		t.Fatal("re-remove should be no-op")
	}
}

func TestCopilotMcpRefusesForeignEntries(t *testing.T) {
	copilotTestHome(t)
	p := util.CopilotPathsResolved()
	_ = util.EnsureDir(p.Dir)
	original := `{"mcpServers":{"context-mode":{"type":"local","command":"user-tool","args":["context-mode"],"description":"tokless context-mode"}}}`
	if err := os.WriteFile(p.McpConfig, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.ConfigureCopilotMcpSafe("context-mode"); err == nil {
		t.Fatal("foreign entry should not be overwritten")
	}
	raw, _ := util.ReadFileSafe(p.McpConfig)
	if raw != original {
		t.Fatalf("foreign entry changed:\n%s", raw)
	}
	if removed, err := agents.RemoveCopilotMcpSafe("context-mode"); err == nil || removed {
		t.Fatalf("foreign entry should not be removed: removed=%v err=%v", removed, err)
	}
}

func TestConfigureCopilotMcpRepairsStaleToklessSpawn(t *testing.T) {
	copilotTestHome(t)
	p := util.CopilotPathsResolved()
	_ = util.EnsureDir(p.Dir)
	cli := `{"mcpServers":{"codegraph":{"type":"local","command":"tokless","args":["run-mcp","--agent","copilot","/old/npx","--no-install","@colbymchenry/codegraph","serve","--mcp"],"tools":["*"]}}}`
	if err := os.WriteFile(p.McpConfig, []byte(cli), 0o644); err != nil {
		t.Fatal(err)
	}
	ideDir := filepath.Join(util.Home(), ".vscode")
	if err := os.MkdirAll(ideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ide := `{"servers":{"codegraph":{"type":"stdio","command":"tokless","args":["run-mcp","--agent","copilot","/old/npx","--no-install","@colbymchenry/codegraph","serve","--mcp"]}}}`
	if err := os.WriteFile(filepath.Join(ideDir, "mcp.json"), []byte(ide), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, _, err := agents.ConfigureCopilotMcpSafe("codegraph"); err != nil || !changed {
		t.Fatalf("CLI repair: changed=%v err=%v", changed, err)
	}
	if changed, _, err := agents.ConfigureCopilotIdeMcpSafe("codegraph"); err != nil || !changed {
		t.Fatalf("IDE repair: changed=%v err=%v", changed, err)
	}
	if !agents.CopilotMcpBounded("codegraph", false) || !agents.CopilotMcpBounded("codegraph", true) {
		t.Fatal("stale tokless Copilot spawn was not repaired")
	}
}

func TestCopilotMcpRejectsWrongShapedContainers(t *testing.T) {
	copilotTestHome(t)
	p := util.CopilotPathsResolved()
	_ = util.EnsureDir(p.Dir)
	if err := os.WriteFile(p.McpConfig, []byte(`{"mcpServers":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.ConfigureCopilotMcpSafe("codegraph"); err == nil {
		t.Fatal("wrong-shaped CLI container should fail")
	}

	ide := filepath.Join(t.TempDir(), ".vscode")
	project := filepath.Dir(ide)
	agents.SetIdeProjectRoot(project)
	t.Cleanup(func() { agents.SetIdeProjectRoot("") })
	if err := os.MkdirAll(ide, 0o755); err != nil {
		t.Fatal(err)
	}
	ideFile := filepath.Join(ide, "mcp.json")
	if err := os.WriteFile(ideFile, []byte(`{"servers":"user-value"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.ConfigureCopilotIdeMcpSafe("codegraph"); err == nil {
		t.Fatal("wrong-shaped IDE container should fail")
	}
}

func TestCopilotRtkHook(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	if agents.HasCopilotRtkHook() {
		t.Fatal("should not have before install")
	}
	agents.InstallCopilotRtkHook()

	hookFile := filepath.Join(util.CopilotPathsResolved().HooksDir, "tokless-rtk.json")
	raw, ok := util.ReadFileSafe(hookFile)
	if !ok {
		t.Fatal("hook file not written")
	}
	if !strings.Contains(raw, "rtk-hook copilot") {
		t.Fatal("missing rtk-hook copilot command")
	}
	if !strings.Contains(raw, "preToolUse") {
		t.Fatal("missing preToolUse event (CLI)")
	}
	if !strings.Contains(raw, "PreToolUse") {
		t.Fatal("missing PreToolUse event (VS Code)")
	}
	if !strings.Contains(raw, "postToolUse") {
		t.Fatal("missing postToolUse event (CLI result stamp)")
	}
	if !strings.Contains(raw, "PostToolUse") {
		t.Fatal("missing PostToolUse event (VS Code result stamp)")
	}
	if !agents.HasCopilotRtkHook() {
		t.Fatal("should have after install")
	}

	// Wire path
	opts := core.RunOpts{Agent: "copilot"}
	if wire, ok := rtk.WireFor["copilot"]; ok {
		ran, err := wire(opts)
		if err != nil || !ran {
			t.Fatalf("rtk wire copilot: ran=%v err=%v", ran, err)
		}
	} else {
		t.Fatal("rtk.WireFor[copilot] missing")
	}
	if verify, ok := rtk.VerifyFor["copilot"]; ok {
		if v := verify(); v == nil || !*v {
			t.Fatal("rtk verify copilot failed")
		}
	}

	agents.RemoveCopilotRtkHook()
	if agents.HasCopilotRtkHook() {
		t.Fatal("should not have after remove")
	}
}

func TestCopilotRtkVerifyRequiresBothScopes(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	agents.InstallCopilotRtkHook()
	if !agents.HasCopilotRtkHook() {
		t.Fatal("CLI hook fixture not installed")
	}
	if verify, ok := rtk.VerifyFor["copilot"]; !ok || verify() == nil || *verify() {
		t.Fatal("RTK must not verify when IDE scope is missing")
	}
	agents.InstallCopilotIdeRtkHook()
	if verify, ok := rtk.VerifyFor["copilot"]; !ok || verify() == nil || !*verify() {
		t.Fatal("RTK must verify when both scopes are wired")
	}
}

// Legacy hook fixtures.
const legacyCopilotCLIHook = `{"version":1,"hooks":{"preToolUse":[{"type":"command","command":"context-mode hook copilot-cli pretooluse"}],"postToolUse":[{"type":"command","command":"context-mode hook copilot-cli posttooluse"}],"sessionStart":[{"type":"command","command":"context-mode hook copilot-cli sessionstart"}],"userPromptSubmitted":[{"type":"command","command":"context-mode hook copilot-cli userpromptsubmit"}],"agentStop":[{"type":"command","command":"context-mode hook copilot-cli stop"}],"preCompact":[{"type":"command","command":"context-mode hook copilot-cli precompact"}]}}`

const legacyCopilotIDEHook = `{"version":1,"hooks":{"PreToolUse":[{"type":"command","command":"context-mode hook copilot-vscode pretooluse","timeout":10}],"PostToolUse":[{"type":"command","command":"context-mode hook copilot-vscode posttooluse","timeout":10}],"SessionStart":[{"type":"command","command":"context-mode hook copilot-vscode sessionstart","timeout":10}],"Stop":[{"type":"command","command":"context-mode hook copilot-vscode stop","timeout":10}]}}`

func TestCopilotContextModeWireMigratesLegacyHooks(t *testing.T) {
	tmp := copilotTestHome(t)
	cliHook := filepath.Join(util.CopilotPathsResolved().HooksDir, "context-mode.json")
	ideHook := filepath.Join(tmp, ".github", "hooks", "context-mode.json")
	for path, body := range map[string]string{cliHook: legacyCopilotCLIHook, ideHook: legacyCopilotIDEHook} {
		if err := util.EnsureDir(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !agents.HasCopilotContextModeHook() || !agents.HasCopilotIdeContextModeHook() {
		t.Fatal("fixtures must be recognised as tokless context-mode hooks")
	}
	if ctxVerifyCopilot() {
		t.Fatal("leftover hook files must fail verify")
	}
	ok, err := ctxWireCopilot(core.RunOpts{Agent: "copilot"})
	if err != nil || !ok {
		t.Fatalf("wire: ok=%v err=%v", ok, err)
	}
	if util.Exists(cliHook) || util.Exists(ideHook) {
		t.Fatal("wire must delete legacy context-mode hook files")
	}
}

func TestCtxInstallMigratesLegacyCopilotHooks(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	tmp := copilotTestHome(t)
	cliHook := filepath.Join(util.CopilotPathsResolved().HooksDir, "context-mode.json")
	ideHook := filepath.Join(tmp, ".github", "hooks", "context-mode.json")
	for path, body := range map[string]string{cliHook: legacyCopilotCLIHook, ideHook: legacyCopilotIDEHook} {
		if err := util.EnsureDir(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := ctxEnsureInstalled(core.RunOpts{}); err != nil || !ok {
		t.Fatalf("install: ok=%v err=%v", ok, err)
	}
	if util.Exists(cliHook) || util.Exists(ideHook) {
		t.Fatal("install must delete legacy hooks even when the CLI wire is gated")
	}
}

func TestCopilotContextModeMigrationKeepsForeignHooks(t *testing.T) {
	tmp := copilotTestHome(t)
	cliHook := filepath.Join(util.CopilotPathsResolved().HooksDir, "context-mode.json")
	ideHook := filepath.Join(tmp, ".github", "hooks", "context-mode.json")
	foreign := `{"version":1,"hooks":{"preToolUse":[{"type":"command","command":"my-own-hook"}]}}`
	for _, path := range []string{cliHook, ideHook} {
		if err := util.EnsureDir(filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(foreign), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	agents.MigrateCopilotContextModeHooks()
	if !util.Exists(cliHook) || !util.Exists(ideHook) {
		t.Fatal("user-owned hook files must survive migration")
	}
}

func TestCopilotCodegraphHooksBootstrapOnSessionStart(t *testing.T) {
	tmp := copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	agents.InstallCopilotCodegraphIndexHook()
	agents.InstallCopilotIdeCodegraphIndexHook()

	cliRaw, ok := util.ReadFileSafe(filepath.Join(util.CopilotPathsResolved().HooksDir, "tokless-codegraph-index.json"))
	if !ok || !strings.Contains(cliRaw, "sessionStart") || !strings.Contains(cliRaw, "copilot-hook codegraph-index") {
		t.Fatalf("CLI CodeGraph hook is not SessionStart: %s", cliRaw)
	}
	ideRaw, ok := util.ReadFileSafe(filepath.Join(tmp, ".github", "hooks", "tokless-codegraph-index.json"))
	if !ok || !strings.Contains(ideRaw, "SessionStart") || strings.Contains(ideRaw, "PostToolUse") || !strings.Contains(ideRaw, "copilot-hook codegraph-index --vscode") {
		t.Fatalf("VS Code CodeGraph hook is not SessionStart: %s", ideRaw)
	}
}

func TestCopilotInstructionBlock(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	_ = WriteOwner("copilot", "caveman")
	_ = WriteOwner("copilot", "codegraph")

	instr := util.CopilotPathsResolved().Instructions
	raw, ok := util.ReadFileSafe(instr)
	if !ok {
		t.Fatal("instructions not written")
	}
	if !strings.Contains(raw, "caveman") || !strings.Contains(raw, "codegraph") {
		t.Fatal("instructions missing sections")
	}

	RemoveOwner("copilot", "caveman")
	RemoveOwner("copilot", "codegraph")
	if util.Exists(instr) {
		t.Fatal("instructions should be removed when empty")
	}
}

func TestCopilotInstructionToolsSyncIdeInstructions(t *testing.T) {
	tmp := copilotTestHome(t)
	t.Cleanup(func() { agents.SetIdeProjectRoot("") })
	t.Setenv("TOKLESS_TEST", "1")

	for _, tool := range []*core.ToolManifest{caveman, ponytail} {
		ok, err := tool.WireFor["copilot"](core.RunOpts{})
		if err != nil || !ok {
			t.Fatalf("wire %s: ok=%v err=%v", tool.ID, ok, err)
		}
	}

	cli, ok := util.ReadFileSafe(util.CopilotPathsResolved().Instructions)
	if !ok {
		t.Fatal("CLI instructions not written")
	}
	ide, ok := util.ReadFileSafe(filepath.Join(tmp, ".github", "copilot-instructions.md"))
	if !ok {
		t.Fatal("IDE instructions not written")
	}
	if !strings.Contains(ide, cli) {
		t.Fatalf("IDE instructions missing CLI body\nIDE:\n%s\nCLI:\n%s", ide, cli)
	}
}

func TestCopilotContextModeWireUnwire(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	opts := core.RunOpts{Agent: "copilot"}
	ran, err := ctxWireCopilot(opts)
	if err != nil {
		t.Fatalf("ctxWireCopilot failed: %v", err)
	}
	if !ran {
		t.Fatal("ctxWireCopilot returned false")
	}
	if !agents.CopilotMcpHas("context-mode") {
		t.Fatal("context-mode MCP not wired")
	}
	if agents.HasCopilotContextModeHook() || agents.HasCopilotIdeContextModeHook() {
		t.Fatal("context-mode 2.x must not install Copilot hooks")
	}

	ran, err = ctxUnwireCopilot(opts)
	if err != nil {
		t.Fatalf("ctxUnwireCopilot failed: %v", err)
	}
	if !ran {
		t.Fatal("ctxUnwireCopilot returned false")
	}
	if agents.CopilotMcpHas("context-mode") {
		t.Fatal("context-mode MCP not removed")
	}
	if agents.HasCopilotContextModeHook() {
		t.Fatal("context-mode hook not removed")
	}
}

func TestCopilotContextModeWireRollsBackOnLaterFailure(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	project := agents.IdeProjectRoot()
	ideInstr := filepath.Join(project, ".github", "copilot-instructions.md")
	ideMcp := filepath.Join(project, ".vscode", "mcp.json")
	util.SetWriteFileOverride(func(path, content string) error {
		if path == ideMcp {
			return os.ErrPermission
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(content), 0o644)
	})
	t.Cleanup(func() { util.SetWriteFileOverride(nil) })

	if ok, err := ctxWireCopilot(core.RunOpts{Agent: "copilot"}); err == nil || ok {
		t.Fatalf("wire should fail and rollback: ok=%v err=%v", ok, err)
	}
	if agents.CopilotMcpHas("context-mode") || HasOwner("copilot", "context-mode") {
		t.Fatalf("left behind mcp=%v owner=%v", agents.CopilotMcpHas("context-mode"), HasOwner("copilot", "context-mode"))
	}
	if util.Exists(ideInstr) || util.Exists(ideMcp) {
		t.Fatal("failed IDE write left file behind")
	}
}

func TestCopilotTransactionPreservesForeignReplacement(t *testing.T) {
	tmp := copilotTestHome(t)
	_ = tmp
	path := filepath.Join(agents.IdeProjectRoot(), ".vscode", "mcp.json")
	foreign := "{\"foreign\":true}\n"
	triggered := false
	util.SetWriteFileOverride(func(writePath, content string) error {
		if writePath == path && !triggered {
			triggered = true
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(foreign), 0o644); err != nil {
				return err
			}
			return os.ErrPermission
		}
		if err := os.MkdirAll(filepath.Dir(writePath), 0o755); err != nil {
			return err
		}
		return os.WriteFile(writePath, []byte(content), 0o644)
	})
	t.Cleanup(func() { util.SetWriteFileOverride(nil) })

	if ok, err := ctxWireCopilot(core.RunOpts{Agent: "copilot"}); err == nil || ok {
		t.Fatalf("wire should fail: ok=%v err=%v", ok, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != foreign {
		t.Fatalf("foreign replacement changed: %q err=%v", got, err)
	}
}

func TestCopilotDoctorWireUnwire(t *testing.T) {
	copilotTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")

	opts := core.RunOpts{Agent: "copilot"}

	// Wire codegraph
	if verify, ok := codegraph.VerifyFor["copilot"]; ok {
		r := verify()
		if r != nil && *r {
			t.Fatal("codegraph should not be wired yet")
		}
	}
	if wire, ok := codegraph.WireFor["copilot"]; ok {
		ran, err := wire(opts)
		if err != nil {
			t.Fatalf("codegraph wire failed: %v", err)
		}
		if !ran {
			t.Fatal("codegraph wire returned false")
		}
	}
	if !agents.CopilotMcpHas("codegraph") {
		t.Fatal("codegraph MCP not wired")
	}

	// Unwire codegraph
	if unwire, ok := codegraph.UnwireFor["copilot"]; ok {
		ran, err := unwire(opts)
		if err != nil {
			t.Fatalf("codegraph unwire failed: %v", err)
		}
		if !ran {
			t.Fatal("codegraph unwire returned false")
		}
	}
	if agents.CopilotMcpHas("codegraph") {
		t.Fatal("codegraph MCP not removed")
	}
}

func TestEnsureCopilotRtkCommandApproval(t *testing.T) {
	tmp := copilotTestHome(t)
	perm := filepath.Join(tmp, ".copilot", "permissions-config.json")
	_ = util.EnsureDir(filepath.Dir(perm))
	_ = util.WriteFile(perm, `{
  "locations": {
    "/proj": {
      "tool_approvals": [
        {"kind": "mcp", "serverName": "codegraph", "toolName": null}
      ]
    }
  }
}`)
	agents.EnsureCopilotRtkCommandApproval()
	raw, ok := util.ReadFileSafe(perm)
	if !ok {
		t.Fatal("permissions missing after ensure")
	}
	if !strings.Contains(raw, `"kind": "commands"`) && !strings.Contains(raw, `"kind":"commands"`) {
		t.Fatalf("expected commands approval, got: %s", raw)
	}
	if !strings.Contains(raw, `"rtk"`) {
		t.Fatalf("expected rtk identifier, got: %s", raw)
	}
	agents.EnsureCopilotRtkCommandApproval()
	raw2, _ := util.ReadFileSafe(perm)
	if strings.Count(raw2, `"rtk"`) != strings.Count(raw, `"rtk"`) {
		t.Fatalf("idempotent fail: before=%s after=%s", raw, raw2)
	}
}

func TestCopilotTransactionRollbackRestoresMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	copilotTestHome(t)
	path := util.CopilotPathsResolved().McpConfig
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	err := withCopilotTransaction(func() error {
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
		return errors.New("later step failed")
	})
	if err == nil {
		t.Fatal("transaction should fail")
	}
	if info, statErr := os.Stat(path); statErr != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v %v, want 644 restored", info, statErr)
	}
}
