package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readCopilotFileString(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeCopilotPermissions(t *testing.T, content string) string {
	t.Helper()
	path := copilotPermissionsFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Unwire removes the exact rtk approval wire added, preserving approvals
// the user expanded and unrelated approvals in every location.
func TestRemoveCopilotRtkHookRemovesCommandApproval(t *testing.T) {
	copilotTestHome(t)
	path := writeCopilotPermissions(t, `{
		"locations": {
			"/proj": {"tool_approvals": [{"kind": "mcp", "serverName": "codegraph", "toolName": null}]},
			"/other": {"tool_approvals": [{"kind": "commands", "commandIdentifiers": ["rtk", "git"]}]}
		}
	}`)

	if err := InstallCopilotRtkHookSafe(); err != nil {
		t.Fatal(err)
	}
	if !HasCopilotRtkHook() {
		t.Fatal("rtk hook not installed")
	}
	wired := readCopilotFileString(t, path)
	if strings.Count(wired, `"rtk"`) != 2 {
		t.Fatalf("wire did not add the rtk approval:\n%s", wired)
	}

	if err := RemoveCopilotRtkHookSafe(); err != nil {
		t.Fatal(err)
	}
	if HasCopilotRtkHook() {
		t.Fatal("rtk hook remains after unwire")
	}
	got := readCopilotFileString(t, path)
	if strings.Count(got, `"rtk"`) != 1 {
		t.Fatalf("managed rtk approval remains or expanded approval removed:\n%s", got)
	}
	for _, kept := range []string{`"codegraph"`, `"git"`, `"/proj"`, `"/other"`} {
		if !strings.Contains(got, kept) {
			t.Fatalf("foreign approval content %q removed:\n%s", kept, got)
		}
	}
}

// An approval with no owned tokless hook is the user's own (Copilot uses the
// same shape for saved approvals), so it is kept; a foreign hook keeps its
// approval and reports the refusal.
func TestRemoveCopilotRtkApprovalOrphanAndForeignHook(t *testing.T) {
	t.Run("approval without owned hook kept", func(t *testing.T) {
		copilotTestHome(t)
		path := writeCopilotPermissions(t, `{"locations":{"/proj":{"tool_approvals":[{"kind":"commands","commandIdentifiers":["rtk"]}]}}}`)
		if err := RemoveCopilotRtkHookSafe(); err != nil {
			t.Fatal(err)
		}
		if got := readCopilotFileString(t, path); !strings.Contains(got, `"rtk"`) {
			t.Fatalf("user rtk approval deleted without owned hook:\n%s", got)
		}
	})

	t.Run("foreign hook keeps approval", func(t *testing.T) {
		copilotTestHome(t)
		path := writeCopilotPermissions(t, `{"locations":{"/proj":{"tool_approvals":[{"kind":"commands","commandIdentifiers":["rtk"]}]}}}`)
		hookPath := copilotHooksFile("tokless-rtk.json")
		if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hookPath, []byte(`{"version":1,"hooks":{"PreToolUse":[{"type":"command","command":"my-own-hook"}]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := RemoveCopilotRtkHookSafe(); err == nil {
			t.Fatal("foreign hook removal must report an error")
		}
		if got := readCopilotFileString(t, path); !strings.Contains(got, `"rtk"`) {
			t.Fatalf("approval removed despite foreign hook:\n%s", got)
		}
	})
}

// A malformed permissions config must not block hook removal or uninstall;
// the file is left untouched and the hook is still removed.
func TestRemoveCopilotRtkHookSafeToleratesMalformedPermissions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"invalid json", `{`},
		{"non-object locations", `{"locations":[]}`},
		{"non-array tool_approvals", `{"locations":{"/proj":{"tool_approvals":{}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copilotTestHome(t)
			if err := InstallCopilotRtkHookSafe(); err != nil {
				t.Fatal(err)
			}
			path := writeCopilotPermissions(t, tc.content)
			if err := RemoveCopilotRtkHookSafe(); err != nil {
				t.Fatalf("malformed permissions blocked unwire: %v", err)
			}
			if HasCopilotRtkHook() {
				t.Fatal("rtk hook remains after unwire")
			}
			if got := readCopilotFileString(t, path); got != tc.content {
				t.Fatalf("malformed permissions file modified:\n%s", got)
			}
		})
	}
}

// A malformed location is skipped while valid locations still have the
// managed approval removed.
func TestRemoveCopilotRtkApprovalSkipsMalformedLocation(t *testing.T) {
	copilotTestHome(t)
	if err := InstallCopilotRtkHookSafe(); err != nil {
		t.Fatal(err)
	}
	path := writeCopilotPermissions(t, `{"locations":{"/bad":{"tool_approvals":{}},"/good":{"tool_approvals":[{"kind":"commands","commandIdentifiers":["rtk"]}]}}}`)
	if err := RemoveCopilotRtkHookSafe(); err != nil {
		t.Fatal(err)
	}
	got := readCopilotFileString(t, path)
	if strings.Contains(got, `"/good":{"tool_approvals"`) {
		t.Fatalf("managed approval in valid location remains:\n%s", got)
	}
	if !strings.Contains(got, `"/bad":{"tool_approvals":{}}`) {
		t.Fatalf("malformed location modified:\n%s", got)
	}
}

// Approval removal edits in place so user comments and layout survive.
func TestRemoveCopilotRtkApprovalPreservesJSONC(t *testing.T) {
	copilotTestHome(t)
	path := writeCopilotPermissions(t, "{\n  // keep comment\n  \"locations\": {\n    \"/proj\": {\n      \"tool_approvals\": [\n        {\"kind\": \"mcp\", \"serverName\": \"codegraph\", \"toolName\": null}\n      ]\n    }\n  }\n}\n")
	if err := InstallCopilotRtkHookSafe(); err != nil {
		t.Fatal(err)
	}
	if wired := readCopilotFileString(t, path); !strings.Contains(wired, "// keep comment") {
		t.Fatalf("wire dropped comment:\n%s", wired)
	}
	if err := RemoveCopilotRtkHookSafe(); err != nil {
		t.Fatal(err)
	}
	got := readCopilotFileString(t, path)
	if !strings.Contains(got, "// keep comment") {
		t.Fatalf("unwire dropped comment:\n%s", got)
	}
	if !strings.Contains(got, `"codegraph"`) {
		t.Fatalf("foreign approval removed:\n%s", got)
	}
	if strings.Contains(got, `"rtk"`) {
		t.Fatalf("managed approval remains:\n%s", got)
	}
}

// Verify requires every applicable surface wire writes: CLI-only or
// VS Code-only wiring is present but not wired when both surfaces apply.
func TestCopilotProxyWiredRequiresAllApplicableSurfaces(t *testing.T) {
	home := copilotTestHome(t)
	t.Setenv("PATH", filepath.Join(home, "empty-bin"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	if err := os.MkdirAll(filepath.Join(home, "empty-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A real copilot on PATH keeps the CLI surface applicable even when
	// the tokless shim is removed.
	if err := os.WriteFile(filepath.Join(home, "empty-bin", "copilot"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	settings := copilotVSCodeSettingsFile()
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSCODE_EXTENSIONS", filepath.Join(home, "extensions"))
	if err := os.MkdirAll(filepath.Join(home, "extensions", "github.copilot-chat-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !CopilotVSCodeProxyApplicable() {
		t.Fatal("VS Code surface should be applicable")
	}
	if CopilotProxyWired() || CopilotProxyPresent() {
		t.Fatal("nothing wired yet")
	}

	// CLI only: present, but verify must fail while VS Code applies.
	if changed, _ := ConfigureCopilotCLIProxy(); !changed || !CopilotCLIProxyWired() {
		t.Fatal("CLI proxy not wired")
	}
	if CopilotProxyWired() {
		t.Fatal("CLI-only wiring verified while VS Code surface applies")
	}
	if !CopilotProxyPresent() {
		t.Fatal("CLI-only wiring should be present for removal paths")
	}

	if !ConfigureCopilotAllProxy() || !CopilotProxyWired() {
		t.Fatal("all applicable surfaces should wire and verify")
	}

	// VS Code only after CLI removal: still not verified.
	if !RemoveCopilotCLIProxy() {
		t.Fatal("CLI proxy removal failed")
	}
	if CopilotProxyWired() {
		t.Fatal("VS Code-only wiring verified while CLI surface applies")
	}
	if !CopilotProxyPresent() {
		t.Fatal("VS Code-only wiring should be present for removal paths")
	}

	if !RemoveCopilotProxy() || CopilotProxyPresent() || CopilotProxyWired() {
		t.Fatal("proxy wiring remains after removal")
	}
}
