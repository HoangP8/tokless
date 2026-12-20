package commands

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// Doctor must never live-run the index hook: it mutates the project.
func TestDoctorDoesNotLiveProbeIndexHook(t *testing.T) {
	if isToklessManagedHook([]string{"tokless", "index", "--auto", "droid"}) {
		t.Fatal("index hook must not be live-probed by doctor")
	}
	if !isToklessManagedHook([]string{"tokless", "rtk-hook", "claude"}) {
		t.Fatal("rtk-hook should stay live-probeable")
	}
	for _, cmd := range [][]string{
		{"tokless", "agy-hook", "codegraph-index"},
		{"tokless", "copilot-hook", "codegraph-index"},
		{"tokless", "copilot-hook", "codegraph-index", "--vscode"},
	} {
		if !isToklessManagedHook(cmd) {
			t.Fatalf("%v must stay managed so resolvability is checked", cmd)
		}
		if isLiveProbeHook(cmd) {
			t.Fatalf("%v must not be live-probed by doctor", cmd)
		}
	}
}

func TestAgentTreeRowWarnsWhenUnwired(t *testing.T) {
	row := stripDoctorANSI(agentTreeRow(agentReport{label: "Amp", installed: true, wired: false}))
	if !strings.HasPrefix(row, util.Sym.Warn+" Amp") {
		t.Fatalf("unwired agent row = %q, want warn mark", row)
	}
	row = stripDoctorANSI(agentTreeRow(agentReport{label: "Amp", installed: true, wired: true}))
	if !strings.HasPrefix(row, util.Sym.Check+" Amp") {
		t.Fatalf("wired agent row = %q, want check mark", row)
	}
}

// Resync must skip agents without a verifier.
func TestResyncWiringSkipsUnverifiable(t *testing.T) {
	ctxAgentEnv(t, true)
	seedAgentInstalled(t, "opencode")
	if !core.GetAgent("opencode").Detect().Installed {
		t.Skip("opencode not detected in this environment")
	}
	called := false
	tool := &core.ToolManifest{
		ID: "fake-tool",
		WireFor: map[string]core.AgentFn{
			"opencode": func(core.RunOpts) (bool, error) { called = true; return false, nil },
		},
	}
	if _, errs := resyncWiringOpts([]*core.ToolManifest{tool}, core.RunOpts{}, false); called || len(errs) != 0 {
		t.Fatalf("no-verifier agent must be skipped: called=%v errs=%v", called, errs)
	}
}

// A user-owned context-mode entry makes WiredAnyFor true but the wire refuses;
// a full resync must not treat that refusal as an error.
func TestResyncWiringIgnoresUserOwnedClaudeEntry(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	ctxAgentEnv(t, false)
	seedAgentInstalled(t, "claude")
	if !core.GetAgent("claude").Detect().Installed {
		t.Skip("claude not detected in this environment")
	}
	cfg := `{"mcpServers":{"context-mode":{"command":"/opt/user/bin/context-mode"}}}`
	if err := os.WriteFile(util.ClaudeCodePaths().GlobalJSON, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := core.GetTool("context-mode")
	if ctx == nil {
		t.Fatal("context-mode tool not registered")
	}
	if _, errs := resyncWiringOpts([]*core.ToolManifest{ctx}, core.RunOpts{Upgrade: true}, false); len(errs) != 0 {
		t.Fatalf("user-owned claude entry must not error: %v", errs)
	}
}

// Exit 1 is for wired-but-broken only; unwired/incomplete agents and
// outdated tools warn in the report but must not fail scripts.
func TestDoctorExitCodeOnlyRuntimeIssuesFail(t *testing.T) {
	cases := []struct {
		name    string
		reports []agentReport
		want    int
	}{
		{"none", nil, 0},
		{"wired", []agentReport{{installed: true, wired: true}}, 0},
		{"intentionally unwired", []agentReport{{installed: true, missing: []string{"RTK", "CodeGraph"}}}, 0},
		{"runtime broken", []agentReport{{installed: true, runtime: []runtimeIssue{{kind: "hook", detail: "hook binary not found"}}}}, 1},
		{"hook timeout", []agentReport{{installed: true, runtime: []runtimeIssue{{kind: "hook", detail: "hook timed out", timeout: true}}}}, 0},
		{"unwired plus broken", []agentReport{{installed: true, missing: []string{"RTK"}}, {installed: true, runtime: []runtimeIssue{{kind: "mcp"}}}}, 1},
	}
	for _, tc := range cases {
		if got := doctorExitCode(tc.reports); got != tc.want {
			t.Errorf("%s: doctorExitCode = %d, want %d", tc.name, got, tc.want)
		}
	}
}
