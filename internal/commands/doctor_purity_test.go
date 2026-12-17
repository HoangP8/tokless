package commands

import (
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

// Resync must skip agents without a verifier and surface wire !ok as error.
func TestResyncWiringSkipsUnverifiableAndReportsNotOk(t *testing.T) {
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
	tool.VerifyFor = map[string]core.VerifyFn{
		"opencode": func() *bool { return core.BoolPtr(true) },
	}
	_, errs := resyncWiringOpts([]*core.ToolManifest{tool}, core.RunOpts{}, false)
	if !called || errs["fake-tool"] == nil {
		t.Fatalf("wire !ok must surface as error: called=%v errs=%v", called, errs)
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
		{"runtime broken", []agentReport{{installed: true, runtime: []runtimeIssue{{kind: "hook", detail: "hook timed out"}}}}, 1},
		{"unwired plus broken", []agentReport{{installed: true, missing: []string{"RTK"}}, {installed: true, runtime: []runtimeIssue{{kind: "mcp"}}}}, 1},
	}
	for _, tc := range cases {
		if got := doctorExitCode(tc.reports); got != tc.want {
			t.Errorf("%s: doctorExitCode = %d, want %d", tc.name, got, tc.want)
		}
	}
}
