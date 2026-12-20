package commands

import (
	"strconv"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

func TestUpdateToolFlowSelectionAndInstallation(t *testing.T) {
	for _, id := range []string{"projectmem", "headroom"} {
		needsInstall, _, _ := updateToolFlow(id, util.VersionInfo{}, nil)
		if !needsInstall {
			t.Errorf("%s missing install despite unknown latest version", id)
		}

		called := false
		_, verified, err := updateToolFlow(id, util.VersionInfo{}, func() (bool, bool, error) {
			called = true
			return true, false, nil
		})
		if !called || err != nil || verified {
			t.Errorf("%s accepted installer success without package presence", id)
		}

		_, verified, err = updateToolFlow(id, util.VersionInfo{}, func() (bool, bool, error) {
			return true, true, nil
		})
		if err != nil || !verified {
			t.Errorf("%s rejected installer success with package presence", id)
		}
	}
}

func legacyCtxMcpConfig(t *testing.T) string {
	t.Helper()
	tools.WriteOwner("opencode", "context-mode")
	cfgPath := util.OpenCodePathsResolved().Config
	spawn := util.PickMcpSpawn("context-mode")
	body := `{"mcp":{"context-mode":{"type":"local","command":[` + strconv.Quote(spawn.Command) + `,"run-mcp","--context-mode"],"enabled":true}}}`
	if err := util.WriteFile(cfgPath, body); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func TestRunUpdateToolsFlagScopesDryRun(t *testing.T) {
	openCodeUpdateEnv(t)
	legacyCtxMcpConfig(t)
	all := []string{"rtk", "codegraph", "context-mode", "headroom", "projectmem"}
	for _, tc := range []struct {
		name  string
		tools []string
		rows  []string
	}{
		{"context-mode only", []string{"context-mode"}, []string{"context-mode"}},
		{"codegraph only", []string{"codegraph"}, []string{"codegraph"}},
		{"two tools", []string{"context-mode", "headroom"}, []string{"context-mode", "headroom"}},
		{"no flag lists every tool", nil, all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := captureStdout(t, func() { RunUpdate(InitOptions{DryRun: true, Tools: tc.tools}) })
			for _, id := range all {
				// Version rows pad the ID to 14 columns; the upgrade summary does not.
				want := contains(tc.rows, id)
				if got := strings.Contains(out, padEnd(id, 14)); got != want {
					t.Errorf("row %s listed = %v, want %v:\n%s", id, got, want, out)
				}
			}
		})
	}
	out := captureStdout(t, func() { RunUpdate(InitOptions{DryRun: true, Tools: []string{"context-mode"}}) })
	if !strings.Contains(out, "Would upgrade: context-mode") || strings.Contains(out, "codegraph") {
		t.Fatalf("scoped dry run must only upgrade context-mode:\n%s", out)
	}
}

func TestRunUpdateToolsFlagUnknownID(t *testing.T) {
	openCodeUpdateEnv(t)
	for _, ids := range [][]string{{"nope"}, {"context-mode", "nope"}} {
		var code int
		out := captureStdout(t, func() { code = RunUpdate(InitOptions{DryRun: true, Tools: ids}) })
		if code == 0 || strings.Contains(out, "Versions") {
			t.Fatalf("%v: code = %d, want non-zero before any probe:\n%s", ids, code, out)
		}
	}
}

func TestRunUpdateToolsFlagLeavesOtherToolsUntouched(t *testing.T) {
	openCodeUpdateEnv(t)
	cfgPath := legacyCtxMcpConfig(t)
	captureStdout(t, func() { RunUpdate(InitOptions{Yes: true, Tools: []string{"context-mode"}}) })

	if raw, _ := util.ReadFileSafe(cfgPath); strings.Contains(raw, "run-mcp") || !strings.Contains(raw, "context-mode@") {
		t.Fatalf("context-mode MCP entry not migrated to plugin:\n%s", raw)
	}
}

func TestResyncInstructionWiringRepairsStaleCursorProjectRulesHook(t *testing.T) {
	openCodeUpdateEnv(t)
	path := agents.CursorRtkHooksFile()
	stale := `{"version":1,"hooks":{` +
		`"sessionStart":[{"command":"tokless cursor-hook project-rules"},{"command":"'/tmp/tokless-new' cursor-hook project-rules"}],` +
		`"workspaceOpen":[{"command":"tokless cursor-hook project-rules"}]}}`
	if err := util.WriteFile(path, stale); err != nil {
		t.Fatal(err)
	}
	if agents.HasCursorProjectRulesHook() {
		t.Fatal("stale hooks reported canonical")
	}
	resyncInstructionWiring()
	if !agents.HasCursorProjectRulesHook() {
		t.Fatal("resyncInstructionWiring did not repair stale Cursor project-rules hook")
	}
	if raw, _ := util.ReadFileSafe(path); strings.Contains(raw, "tokless-new") {
		t.Fatalf("stale hook left after repair: %s", raw)
	}
}

func TestResyncInstructionWiringScopedSkipsUnlisted(t *testing.T) {
	openCodeUpdateEnv(t)
	instrPath := util.OpenCodePathsResolved().Instructions
	const stale = "# notes\n\n## Response Style (caveman)\nstale\n"
	write(t, instrPath, stale)
	hookPath := agents.CursorRtkHooksFile()
	staleHook := `{"version":1,"hooks":{` +
		`"sessionStart":[{"command":"tokless cursor-hook project-rules"}],` +
		`"workspaceOpen":[{"command":"tokless cursor-hook project-rules"}]}}`
	if err := util.WriteFile(hookPath, staleHook); err != nil {
		t.Fatal(err)
	}

	if resyncInstructionWiring("context-mode") {
		t.Fatal("scoped resync reported Cursor hook repair")
	}
	if raw, _ := util.ReadFileSafe(instrPath); raw != stale {
		t.Fatalf("unlisted instruction tools were resynced:\n%s", raw)
	}
	if raw, _ := util.ReadFileSafe(hookPath); raw != staleHook {
		t.Fatalf("scoped resync touched Cursor project-rules hook:\n%s", raw)
	}
	if !resyncInstructionWiring() {
		t.Fatal("unscoped resync did not report Cursor hook repair")
	}
	if raw, _ := util.ReadFileSafe(instrPath); strings.Contains(raw, "stale") {
		t.Fatalf("unscoped resync must refresh the stale body:\n%s", raw)
	}
	if !agents.HasCursorProjectRulesHook() {
		t.Fatal("unscoped resync did not repair Cursor project-rules hook")
	}
}
