package agents

import (
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// MCP config rewrites must never silently destroy user comments. The OMP
// and Amp write paths refuse comment-bearing configs outright. Kimi and
// ZCode write through WriteJSONC/EditJSONC, which splice only the members
// that differ, so their configure/remove preserve comments and layout
// instead - the round-trip tests below pin that behaviour.

func TestConfigureOmpMcpRefusesComments(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	raw := "{ // my omp mcp config - do not lose\n \"mcpServers\": {} }"
	if err := util.WriteFile(ompMcpFile(), raw); err != nil {
		t.Fatal(err)
	}
	if changed, _, _ := ConfigureOmpMcp("codegraph"); changed {
		t.Fatal("configure rewrote a comment-bearing config")
	}
	got, _ := util.ReadFileSafe(ompMcpFile())
	if got != raw {
		t.Fatalf("config changed:\n%s", got)
	}
}

func TestRemoveOmpMcpRefusesComments(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	if changed, _, _ := ConfigureOmpMcp("codegraph"); !changed {
		t.Fatal("codegraph not configured")
	}
	raw, _ := util.ReadFileSafe(ompMcpFile())
	raw = "// user note\n" + raw
	if err := util.WriteFile(ompMcpFile(), raw); err != nil {
		t.Fatal(err)
	}
	if RemoveOmpMcp("codegraph") {
		t.Fatal("remove rewrote a comment-bearing config")
	}
	got, _ := util.ReadFileSafe(ompMcpFile())
	if got != raw {
		t.Fatalf("config changed:\n%s", got)
	}
}

// Kimi writes through WriteJSONC, so a commented config round-trips:
// install adds the entry, remove drops it, the comment and the user's own
// server survive both steps.
func TestKimiMcpPreservesCommentsRoundTrip(t *testing.T) {
	kimiMcpTestHome(t)
	file := util.KimiPathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "/bin/context-mode"}
	assertCommentedMcpRoundTrip(t, file, "context-mode",
		func() bool {
			r := kimiMcpAdapter.ConfigureMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		},
		func() bool {
			r := kimiMcpAdapter.RemoveMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		})
}

// ZCode gets the same round-trip preservation as Kimi, through the shared
// owned adapter.
func TestZcodeMcpPreservesCommentsRoundTrip(t *testing.T) {
	kimiMcpTestHome(t)
	file := util.ZcodePathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "--ctx-agent", "zcode", "/bin/context-mode"}
	assertCommentedMcpRoundTripSeed(t, file, commentedZcodeMcp, "context-mode",
		func() bool {
			r := zcodeMcpAdapter.ConfigureMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		},
		func() bool {
			r := zcodeMcpAdapter.RemoveMcp("context-mode", core.WithCommand(cmd))
			return r.Err == nil && r.Changed
		})
}

// A comment added after install must survive remove, and the entry must go.
func TestKimiMcpRemovePreservesComments(t *testing.T) {
	kimiMcpTestHome(t)
	path := util.KimiPathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "/bin/context-mode"}
	if reply := kimiMcpAdapter.ConfigureMcp("context-mode", core.WithCommand(cmd)); reply.Err != nil || !reply.Changed {
		t.Fatalf("configure reply = %+v", reply)
	}
	raw, _ := util.ReadFileSafe(path)
	raw = "/* keep me */\n" + raw
	if err := util.WriteFile(path, raw); err != nil {
		t.Fatal(err)
	}
	reply := kimiMcpAdapter.RemoveMcp("context-mode", core.WithCommand(cmd))
	if reply.Err != nil || !reply.Changed {
		t.Fatalf("remove reply = %+v, want the entry removed and the comment kept", reply)
	}
	got, _ := util.ReadFileSafe(path)
	if !strings.Contains(got, "/* keep me */") || strings.Contains(got, `"context-mode"`) {
		t.Fatalf("config after remove:\n%s", got)
	}
}

func TestConfigureAmpMcpRefusesComments(t *testing.T) {
	setTestHome(t)
	t.Setenv("AMP_CONFIG_DIR", "")
	p := util.AmpPathsResolved()
	raw := "{ // amp settings, annotated\n \"amp.mcpServers\": {} }"
	if err := util.WriteFile(p.Config, raw); err != nil {
		t.Fatal(err)
	}
	if changed, _, _ := ConfigureAmpMcp("codegraph"); changed {
		t.Fatal("configure rewrote a comment-bearing config")
	}
	got, _ := util.ReadFileSafe(p.Config)
	if got != raw {
		t.Fatalf("config changed:\n%s", got)
	}
}

func TestRemoveAmpMcpRefusesComments(t *testing.T) {
	setTestHome(t)
	t.Setenv("AMP_CONFIG_DIR", "")
	p := util.AmpPathsResolved()
	if changed, _, _ := ConfigureAmpMcp("codegraph"); !changed {
		t.Fatal("codegraph not configured")
	}
	raw, _ := util.ReadFileSafe(p.Config)
	raw = "// user note\n" + raw
	if err := util.WriteFile(p.Config, raw); err != nil {
		t.Fatal(err)
	}
	if removeAmpMcp("codegraph") {
		t.Fatal("remove rewrote a comment-bearing config")
	}
	got, _ := util.ReadFileSafe(p.Config)
	if got != raw {
		t.Fatalf("config changed:\n%s", got)
	}
}
