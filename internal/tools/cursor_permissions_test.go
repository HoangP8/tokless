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

func cursorPermissionsTestHome(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, ".cursor"))
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WSL_INTEROP", "")
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("TOKLESS_CURSOR_WINDOWS_BRIDGE", "")
	dir := util.CursorPathsResolved().Dir
	return filepath.Join(dir, "permissions.json"), filepath.Join(dir, "cli-config.json")
}

func TestCursorRtkUnwireKeepsPreExistingGrants(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	ide := `{"version":1,"terminalAllowlist":["rtk","foreign"]}`
	cli := `{"permissions":{"allow":["Shell(rtk)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := rtk.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("rtk cursor wire: ok=%v err=%v", ok, err)
	}
	if ok, err := rtk.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("rtk cursor unwire: ok=%v err=%v", ok, err)
	}
	if !agents.HasCursorRtkPermissions() {
		t.Fatal("pre-existing RTK grants deleted by tools unwire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if gotIDE != ide || gotCLI != cli {
		t.Fatalf("pre-existing RTK permission configs changed:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorMcpAdapterRemoveKeepsPreExistingGrants(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	adapter := agents.McpAdapterFor("cursor")
	if adapter == nil {
		t.Fatal("no cursor MCP adapter")
	}
	cmd := agents.McpCommand("cursor", "codegraph")
	if reply := adapter.ConfigureMcp("codegraph", core.WithCommand(cmd)); reply.Err != nil {
		t.Fatalf("cursor MCP configure: %v", reply.Err)
	}
	if reply := adapter.RemoveMcp("codegraph", core.WithCommand(cmd)); reply.Err != nil {
		t.Fatalf("cursor MCP remove: %v", reply.Err)
	}
	if !agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("pre-existing MCP grants deleted by cursor MCP adapter remove")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if gotIDE != ide || gotCLI != cli {
		t.Fatalf("pre-existing MCP permission configs changed:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorRtkWireLegacyAdoptionRemovesGrants(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	if !agents.InstallCursorRtkHook() {
		t.Fatal("failed to seed pre-existing RTK hook")
	}
	ide := `{"version":1,"terminalAllowlist":["rtk","foreign"]}`
	cli := `{"permissions":{"allow":["Shell(rtk)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := rtk.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("rtk cursor wire: ok=%v err=%v", ok, err)
	}
	if ok, err := rtk.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("rtk cursor unwire: ok=%v err=%v", ok, err)
	}
	if agents.HasCursorRtkPermissions() {
		t.Fatal("legacy-adopted RTK grants survived tools unwire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if strings.Contains(gotIDE, `"rtk"`) || strings.Contains(gotCLI, "Shell(rtk)") {
		t.Fatalf("legacy RTK grants survived unwire:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
	if !strings.Contains(gotIDE, "foreign") || !strings.Contains(gotCLI, "Shell(foreign)") {
		t.Fatalf("foreign RTK entries lost:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorCodegraphWireLegacyAdoptionRemovesGrants(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	if changed, _ := agents.ConfigureCursorMcp("codegraph"); !changed {
		t.Fatal("failed to seed pre-existing CodeGraph MCP entry")
	}
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := codegraph.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor wire: ok=%v err=%v", ok, err)
	}
	if ok, err := codegraph.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor unwire: ok=%v err=%v", ok, err)
	}
	if agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("legacy-adopted CodeGraph grants survived tools unwire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if strings.Contains(gotIDE, `"codegraph:*"`) || strings.Contains(gotCLI, "Mcp(codegraph:*)") {
		t.Fatalf("legacy CodeGraph grants survived unwire:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
	if !strings.Contains(gotIDE, "foreign:*") || !strings.Contains(gotCLI, "Shell(foreign)") {
		t.Fatalf("foreign CodeGraph entries lost:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorRtkUnwireLegacyInstallWithoutWire(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	if !agents.InstallCursorRtkHook() {
		t.Fatal("failed to seed pre-existing RTK hook")
	}
	ide := `{"version":1,"terminalAllowlist":["rtk","foreign"]}`
	cli := `{"permissions":{"allow":["Shell(rtk)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := rtk.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("rtk cursor unwire: ok=%v err=%v", ok, err)
	}
	if agents.HasCursorRtkPermissions() {
		t.Fatal("legacy RTK grants survived unwire without prior wire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if !strings.Contains(gotIDE, "foreign") || strings.Contains(gotIDE, `"rtk"`) {
		t.Fatalf("IDE RTK legacy unwire wrong: %s", gotIDE)
	}
	if !strings.Contains(gotCLI, "Shell(foreign)") || strings.Contains(gotCLI, "Shell(rtk)") {
		t.Fatalf("CLI RTK legacy unwire wrong: %s", gotCLI)
	}
}

func TestCursorCodegraphUnwireLegacyInstallWithoutWire(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	if changed, _ := agents.ConfigureCursorMcp("codegraph"); !changed {
		t.Fatal("failed to seed pre-existing CodeGraph MCP entry")
	}
	if !agents.InstallCursorCodegraphIndexHook() {
		t.Fatal("failed to seed pre-existing CodeGraph hook")
	}
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := codegraph.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor unwire: ok=%v err=%v", ok, err)
	}
	if agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("legacy CodeGraph grants survived unwire without prior wire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if !strings.Contains(gotIDE, "foreign:*") || strings.Contains(gotIDE, `"codegraph:*"`) {
		t.Fatalf("IDE CodeGraph legacy unwire wrong: %s", gotIDE)
	}
	if !strings.Contains(gotCLI, "Shell(foreign)") || strings.Contains(gotCLI, "Mcp(codegraph:*)") {
		t.Fatalf("CLI CodeGraph legacy unwire wrong: %s", gotCLI)
	}
}

func TestCursorCodegraphWireFreshInstallPreservesPreExistingGrants(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := codegraph.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor wire: ok=%v err=%v", ok, err)
	}
	if ok, err := codegraph.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor unwire: ok=%v err=%v", ok, err)
	}
	if !agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("fresh-install pre-existing CodeGraph grants deleted on unwire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if gotIDE != ide || gotCLI != cli {
		t.Fatalf("fresh-install pre-existing CodeGraph configs changed:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorCodegraphWireLegacyDirectEntryPreservesUserGrant(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	mcpPath := filepath.Join(util.CursorPathsResolved().Dir, "mcp.json")
	legacy := `{"mcpServers":{"codegraph":{"type":"stdio","command":"codegraph","args":["serve","--mcp"]}}}`
	if err := util.WriteFile(mcpPath, legacy); err != nil {
		t.Fatal(err)
	}
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := codegraph.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor wire: ok=%v err=%v", ok, err)
	}
	if ok, err := codegraph.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor unwire: ok=%v err=%v", ok, err)
	}
	if !agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("user grant on legacy direct CodeGraph entry deleted on unwire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if gotIDE != ide || gotCLI != cli {
		t.Fatalf("legacy direct CodeGraph user configs changed:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorMcpAdapterConfigureLegacyAdoption(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	if changed, _ := agents.ConfigureCursorMcp("codegraph"); !changed {
		t.Fatal("failed to seed pre-existing CodeGraph MCP entry")
	}
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	adapter := agents.McpAdapterFor("cursor")
	if adapter == nil {
		t.Fatal("no cursor MCP adapter")
	}
	cmd := agents.McpCommand("cursor", "codegraph")
	if reply := adapter.ConfigureMcp("codegraph", core.WithCommand(cmd)); reply.Err != nil {
		t.Fatalf("cursor MCP configure: %v", reply.Err)
	}
	if reply := adapter.RemoveMcp("codegraph", core.WithCommand(cmd)); reply.Err != nil {
		t.Fatalf("cursor MCP remove: %v", reply.Err)
	}
	if agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("adopted CodeGraph grants survived MCP adapter remove")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if strings.Contains(gotIDE, `"codegraph:*"`) || strings.Contains(gotCLI, "Mcp(codegraph:*)") {
		t.Fatalf("adopted CodeGraph grants survived remove:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
	if !strings.Contains(gotIDE, "foreign:*") || !strings.Contains(gotCLI, "Shell(foreign)") {
		t.Fatalf("foreign MCP entries lost:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

func TestCursorCodegraphWireHookOnlyAdoption(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	if !agents.InstallCursorCodegraphIndexHook() {
		t.Fatal("failed to seed pre-existing CodeGraph hook")
	}
	ide := `{"version":1,"mcpAllowlist":["codegraph:*","foreign:*"]}`
	cli := `{"permissions":{"allow":["Mcp(codegraph:*)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	if ok, err := codegraph.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor wire: ok=%v err=%v", ok, err)
	}
	if ok, err := codegraph.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("codegraph cursor unwire: ok=%v err=%v", ok, err)
	}
	if agents.HasCursorMcpPermissions("codegraph") {
		t.Fatal("hook-only adopted CodeGraph grants survived unwire")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if strings.Contains(gotIDE, `"codegraph:*"`) || strings.Contains(gotCLI, "Mcp(codegraph:*)") {
		t.Fatalf("hook-only adopted CodeGraph grants survived unwire:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
	if !strings.Contains(gotIDE, "foreign:*") || !strings.Contains(gotCLI, "Shell(foreign)") {
		t.Fatalf("foreign CodeGraph entries lost:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
}

// Wired natively; bridge enabled later; permission step fails on rewire.
// The pre-existing native MCP entry must survive the failed rewire.
func TestCursorCodegraphBridgePartialMcpRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX executable fixture")
	}
	root := t.TempDir()
	linuxHome := filepath.Join(root, "linux-home")
	windowsHome := filepath.Join(root, "windows-home")
	util.SetHomeOverride(linuxHome)
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("HOME", linuxHome)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("CURSOR_CONFIG_DIR", "")
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	t.Setenv("WSL_INTEROP", "1")
	t.Setenv("TOKLESS_CURSOR_WINDOWS_BRIDGE", "")
	t.Setenv("PATH", filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"cmd.exe": "printf '%s\\n' 'C:\\\\Users\\\\CursorUser'",
		"wslpath": "printf '%s\\n' '" + windowsHome + "'",
	} {
		if err := os.WriteFile(filepath.Join(root, "bin", name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(windowsHome, "AppData", "Local", "Programs", "cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(windowsHome, "AppData", "Local", "Programs", "cursor", "Cursor.exe"), []byte("cursor"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := codegraph.WireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("initial wire ok=%v err=%v", ok, err)
	}
	nativeMcp := filepath.Join(linuxHome, ".cursor", "mcp.json")
	if raw, _ := util.ReadFileSafe(nativeMcp); !strings.Contains(raw, "codegraph") {
		t.Fatalf("native entry missing after wire: %s", raw)
	}
	t.Setenv("TOKLESS_CURSOR_WINDOWS_BRIDGE", "1")
	cli := filepath.Join(linuxHome, ".cursor", "cli-config.json")
	if err := util.WriteFile(cli, `{"permissions":5}`); err != nil {
		t.Fatal(err)
	}
	if ok, _ := codegraph.WireFor["cursor"](core.RunOpts{}); ok {
		t.Fatal("rewire unexpectedly ok")
	}
	if raw, _ := util.ReadFileSafe(nativeMcp); !strings.Contains(raw, "codegraph") {
		t.Errorf("pre-existing native CodeGraph MCP entry removed by failed rewire: %s", raw)
	}
}

func TestCursorRtkWireFailureRollbackRemovesNewHookAndKeepsUserGrants(t *testing.T) {
	permPath, cliPath := cursorPermissionsTestHome(t)
	ide := `{"version":1,"terminalAllowlist":["rtk","foreign"]}`
	cli := `{"permissions":{"allow":["Shell(rtk)","Shell(foreign)"]}}`
	if err := util.WriteFile(permPath, ide); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cliPath, cli); err != nil {
		t.Fatal(err)
	}
	stashPath := filepath.Join(util.ToklessDataDir(), "cursor.permissions.stash.json")
	util.SetWriteFileOverride(func(p, content string) error {
		if p == stashPath {
			return errors.New("stash write blocked")
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(content), 0o644)
	})
	t.Cleanup(func() { util.SetWriteFileOverride(nil) })
	if ok, err := rtk.WireFor["cursor"](core.RunOpts{}); err != nil || ok {
		t.Fatalf("rtk cursor wire should fail: ok=%v err=%v", ok, err)
	}
	if agents.HasCursorRtkHook() || agents.HasCursorRtkHookOwned() {
		t.Fatal("failed wire left newly installed RTK hook behind")
	}
	util.SetWriteFileOverride(nil)
	if ok, err := rtk.UnwireFor["cursor"](core.RunOpts{}); err != nil || !ok {
		t.Fatalf("rtk cursor unwire: ok=%v err=%v", ok, err)
	}
	if !agents.HasCursorRtkPermissions() {
		t.Fatal("rollback unwire deleted pre-existing RTK grants")
	}
	gotIDE, _ := util.ReadFileSafe(permPath)
	gotCLI, _ := util.ReadFileSafe(cliPath)
	if gotIDE != ide || gotCLI != cli {
		t.Fatalf("pre-existing RTK permission configs changed:\nIDE=%s\nCLI=%s", gotIDE, gotCLI)
	}
	if util.Exists(stashPath) {
		t.Fatal("stash left behind after failed wire")
	}
}
