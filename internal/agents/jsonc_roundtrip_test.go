package agents

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// commentedMcp is a user MCP config with a comment and a foreign server.
const commentedMcp = "{\n  // keep me\n  \"mcpServers\": {\n    \"mine\": {\"command\": \"x\"}\n  }\n}\n"

// assertCommentedMcpRoundTrip installs toolID, then removes it. The user's
// comment and foreign server must survive both steps.
func assertCommentedMcpRoundTrip(t *testing.T, file, toolID string, install, remove func() bool) {
	t.Helper()
	assertCommentedMcpRoundTripSeed(t, file, commentedMcp, toolID, install, remove)
}

func assertCommentedMcpRoundTripSeed(t *testing.T, file, seed, toolID string, install, remove func() bool) {
	t.Helper()
	if err := util.EnsureDir(filepath.Dir(file)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(file, seed); err != nil {
		t.Fatal(err)
	}
	if !install() {
		t.Fatalf("install refused commented %s", file)
	}
	raw, _ := util.ReadFileSafe(file)
	if !strings.Contains(raw, "// keep me") || !strings.Contains(raw, `"`+toolID+`"`) {
		t.Fatalf("after install: %s", raw)
	}
	if !remove() {
		t.Fatalf("remove refused commented %s", file)
	}
	raw, _ = util.ReadFileSafe(file)
	if !strings.Contains(raw, "// keep me") || !strings.Contains(raw, `"mine"`) || strings.Contains(raw, `"`+toolID+`"`) {
		t.Fatalf("after remove: %s", raw)
	}
}

func TestPiMcpCommentedRoundTrip(t *testing.T) {
	setPiTestHome(t)
	assertCommentedMcpRoundTrip(t, piMcpFile(), "codegraph",
		func() bool { changed, _ := ConfigurePiMcp("codegraph"); return changed },
		func() bool { return RemovePiMcp("codegraph") })
}

func TestKimiMcpCommentedRoundTrip(t *testing.T) {
	kimiMcpTestHome(t)
	file := util.KimiPathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "/bin/context-mode"}
	adapter := McpAdapterFor("kimi")
	assertCommentedMcpRoundTrip(t, file, "context-mode",
		func() bool {
			r := adapter.ConfigureMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		},
		func() bool {
			r := adapter.RemoveMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		})
}

const commentedZcodeMcp = "{\n  // keep me\n  \"theme\": \"dark\",\n  \"mcp\": {\n    \"servers\": {\n      \"mine\": {\"command\": \"x\"}\n    }\n  }\n}\n"

func TestZcodeMcpCommentedRoundTrip(t *testing.T) {
	kimiMcpTestHome(t)
	file := util.ZcodePathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "--ctx-agent", "zcode", "/bin/context-mode"}
	adapter := McpAdapterFor("zcode")
	assertCommentedMcpRoundTripSeed(t, file, commentedZcodeMcp, "context-mode",
		func() bool {
			r := adapter.ConfigureMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		},
		func() bool {
			r := adapter.RemoveMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		})
}

func TestDroidMcpCommentedRoundTrip(t *testing.T) {
	setTestHome(t)
	assertCommentedMcpRoundTrip(t, droidMcpFile(), "codegraph",
		func() bool { changed, _ := ConfigureDroidMcp("codegraph"); return changed },
		func() bool { return RemoveDroidMcp("codegraph") })
}

func TestCursorMcpCommentedRoundTrip(t *testing.T) {
	withoutWSL(t)
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	assertCommentedMcpRoundTrip(t, util.CursorGlobalMcpPath(), "codegraph",
		func() bool { changed, _ := ConfigureCursorMcp("codegraph"); return changed },
		func() bool { return RemoveCursorMcp("codegraph") })
}

// Cline parses its settings with JSON.parse, so a commented file is refused and left byte for byte.
func TestClineMcpCommentedRefused(t *testing.T) {
	p := withClineGlobal(t)
	if err := util.EnsureDir(filepath.Dir(p.McpConfig)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(p.McpConfig, commentedMcp); err != nil {
		t.Fatal(err)
	}
	cmd := []string{"tokless", "run-mcp", "--context-mode", "context-mode"}
	if _, _, err := ConfigureClineMcpSafe("context-mode", cmd); err == nil {
		t.Fatal("install accepted commented Cline config")
	}
	if raw, _ := util.ReadFileSafe(p.McpConfig); raw != commentedMcp {
		t.Fatalf("file changed: %s", raw)
	}
}

func TestAntigravityMcpCommentedRoundTrip(t *testing.T) {
	setTestHome(t)
	assertCommentedMcpRoundTrip(t, antigravityMcpPrimaryFile(), "codegraph",
		func() bool { changed, _ := ConfigureAntigravityMcp("codegraph"); return changed },
		func() bool { return RemoveAntigravityMcp("codegraph") == nil })
}

// Pi packages settings that do not parse must stay untouched.
func TestPiPackagesRefuseUnparseableSettings(t *testing.T) {
	setPiTestHome(t)
	bad := `{"packages": [`
	if err := util.WriteFile(piSettingsFile(), bad); err != nil {
		t.Fatal(err)
	}
	if piPackagesAdd("some-pkg") || piPackagesRemove("some-pkg") {
		t.Fatal("packages write reported success on unparseable settings")
	}
	if raw, _ := util.ReadFileSafe(piSettingsFile()); raw != bad {
		t.Fatalf("unparseable settings overwritten: %s", raw)
	}
}

// Droid hooks keep the user's comment and hook on install and remove.
func TestDroidHooksCommentedRoundTrip(t *testing.T) {
	setTestHome(t)
	if err := util.EnsureDir(droidDir()); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(droidHooksFile(), "{\n  // keep me\n  \"PostToolUse\": [{\"matcher\": \"Read\", \"hooks\": [{\"type\": \"command\", \"command\": \"mine\"}]}]\n}\n"); err != nil {
		t.Fatal(err)
	}
	if !InstallDroidRtkHook() {
		t.Fatal("install refused commented hooks")
	}
	raw, _ := util.ReadFileSafe(droidHooksFile())
	if !strings.Contains(raw, "// keep me") || !strings.Contains(raw, "rtk-hook") || !strings.Contains(raw, `"mine"`) {
		t.Fatalf("after install: %s", raw)
	}
	RemoveDroidRtkHook()
	raw, _ = util.ReadFileSafe(droidHooksFile())
	if !strings.Contains(raw, "// keep me") || strings.Contains(raw, "rtk-hook") || !strings.Contains(raw, `"mine"`) {
		t.Fatalf("after remove: %s", raw)
	}
}

// Pi packages keep the user's comment and package list on add and remove.
func TestPiPackagesCommentedRoundTrip(t *testing.T) {
	setPiTestHome(t)
	if err := util.EnsureDir(piAgentDir()); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(piSettingsFile(), "{\n  // keep me\n  \"packages\": [\"npm:mine\"]\n}\n"); err != nil {
		t.Fatal(err)
	}
	if !piPackagesAdd("some-pkg") {
		t.Fatal("add refused commented settings")
	}
	raw, _ := util.ReadFileSafe(piSettingsFile())
	if !strings.Contains(raw, "// keep me") || !strings.Contains(raw, "npm:mine") || !strings.Contains(raw, "some-pkg") {
		t.Fatalf("after add: %s", raw)
	}
	if !piPackagesRemove("some-pkg") {
		t.Fatal("remove refused commented settings")
	}
	raw, _ = util.ReadFileSafe(piSettingsFile())
	if !strings.Contains(raw, "// keep me") || !strings.Contains(raw, "npm:mine") || strings.Contains(raw, "some-pkg") {
		t.Fatalf("after remove: %s", raw)
	}
}
