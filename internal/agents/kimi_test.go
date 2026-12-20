package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// kimiMcpTestHome pins kimi/zcode config paths under a temp home.
func kimiMcpTestHome(t *testing.T) {
	t.Helper()
	withMcpTest(t)
	t.Setenv("KIMI_CODE_HOME", "")
	t.Setenv("ZCODE_DIST_HOME", "")
}

func writeMcpSeed(t *testing.T, path, seed string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A user entry that merely invokes a binary named tokless is foreign: the
// basename alone must not make it overwritable or removable.
func TestKimiMcpBasenameOnlyEntryIsForeign(t *testing.T) {
	kimiMcpTestHome(t)
	path := util.KimiPathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "/bin/context-mode"}
	foreign := map[string]string{
		"basename only":  `{"mcpServers":{"context-mode":{"command":"/mine/tokless","args":["my-server"]}}}`,
		"wrong server":   `{"mcpServers":{"context-mode":{"command":"/mine/tokless","args":["run-mcp","--context-mode","/bin/other"]}}}`,
		"wrong tool":     `{"mcpServers":{"context-mode":{"command":"/mine/tokless","args":["run-mcp","--agent","kimi","/bin/codegraph","serve","--mcp"]}}}`,
		"user env added": `{"mcpServers":{"context-mode":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","/bin/context-mode"],"env":{"FOO":"bar"}}}}`,
		"url entry":      `{"mcpServers":{"context-mode":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","/bin/context-mode"],"url":"https://example.invalid/mcp"}}}`,
	}
	for name, seed := range foreign {
		t.Run(name, func(t *testing.T) {
			writeMcpSeed(t, path, seed)
			// Both registration slots must refuse, not just the map.
			for _, adapter := range []core.McpAdapter{McpAdapterFor("kimi"), kimi.Mcp} {
				if r := adapter.ConfigureMcp("context-mode", core.WithCommand(cmd)); r.Err == nil || r.Changed {
					t.Fatalf("foreign configure not refused: %+v", r)
				}
				if r := adapter.RemoveMcp("context-mode", core.WithCommand(cmd)); r.Err == nil || r.Changed {
					t.Fatalf("foreign remove not refused: %+v", r)
				}
			}
			if got := string(mustRead(t, path)); got != seed {
				t.Fatalf("foreign entry modified:\nwant %s\ngot  %s", seed, got)
			}
		})
	}
}

// Entries in the exact shapes tokless writes stay owned across rewire and
// remove, for every tool.
func TestKimiMcpOwnedShapesRoundTrip(t *testing.T) {
	kimiMcpTestHome(t)
	path := util.KimiPathsResolved().McpConfig
	cases := []struct {
		tool string
		cmd  []string
		seed string
	}{
		{"context-mode",
			[]string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "/bin/context-mode"},
			`{"mcpServers":{"context-mode":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","/bin/context-mode"],"enabled":true}}}`},
		{"codegraph",
			[]string{"/home/u/.local/bin/tokless", "run-mcp", "--agent", "kimi", "/bin/codegraph", "serve", "--mcp"},
			`{"mcpServers":{"codegraph":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--agent","kimi","/bin/codegraph","serve","--mcp"],"type":"stdio","enable":true}}}`},
		{"projectmem",
			[]string{"/home/u/.local/bin/tokless", "run-mcp", "--tool", "projectmem", "/bin/pjm-mcp"},
			`{"mcpServers":{"projectmem":{"command":["/home/u/.local/bin/tokless","run-mcp","--tool","projectmem","cmd","/c","C:\\bin\\pjm-mcp.cmd"],"args":[]}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			writeMcpSeed(t, path, tc.seed)
			adapter := McpAdapterFor("kimi")
			if r := adapter.ConfigureMcp(tc.tool, core.WithCommand(tc.cmd)); r.Err != nil || !r.Changed {
				t.Fatalf("owned configure refused: %+v", r)
			}
			if !adapter.HasMcp(tc.tool, core.WithCommand(tc.cmd)) {
				t.Fatal("has false after configure")
			}
			if r := adapter.RemoveMcp(tc.tool, core.WithCommand(tc.cmd)); r.Err != nil || !r.Changed {
				t.Fatalf("owned remove refused: %+v", r)
			}
			if strings.Contains(string(mustRead(t, path)), tc.tool) {
				t.Fatalf("owned entry survived remove: %s", mustRead(t, path))
			}
		})
	}
	// A codegraph entry wired for another agent is foreign in kimi's config.
	seed := `{"mcpServers":{"codegraph":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--agent","zcode","/bin/codegraph","serve","--mcp"]}}}`
	writeMcpSeed(t, path, seed)
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--agent", "kimi", "/bin/codegraph", "serve", "--mcp"}
	if r := McpAdapterFor("kimi").ConfigureMcp("codegraph", core.WithCommand(cmd)); r.Err == nil {
		t.Fatalf("other-agent entry adopted: %+v", r)
	}
	if got := string(mustRead(t, path)); got != seed {
		t.Fatalf("other-agent entry modified: %s", got)
	}
}

// ZCode's nested mcp.servers gets the same shape-checked ownership.
func TestZcodeMcpOwnership(t *testing.T) {
	kimiMcpTestHome(t)
	path := util.ZcodePathsResolved().McpConfig
	cmd := []string{"/home/u/.local/bin/tokless", "run-mcp", "--context-mode", "--ctx-agent", "zcode", "/bin/context-mode"}

	foreign := `{"mcp":{"servers":{"context-mode":{"type":"stdio","command":"/mine/tokless","args":["my-server"]}}}}`
	writeMcpSeed(t, path, foreign)
	for _, adapter := range []core.McpAdapter{McpAdapterFor("zcode"), zcode.Mcp} {
		if r := adapter.ConfigureMcp("context-mode", core.WithCommand(cmd)); r.Err == nil || r.Changed {
			t.Fatalf("foreign configure not refused: %+v", r)
		}
		if r := adapter.RemoveMcp("context-mode", core.WithCommand(cmd)); r.Err == nil || r.Changed {
			t.Fatalf("foreign remove not refused: %+v", r)
		}
	}
	if got := string(mustRead(t, path)); got != foreign {
		t.Fatalf("foreign entry modified:\nwant %s\ngot  %s", foreign, got)
	}

	owned := `{"mcp":{"servers":{"context-mode":{"type":"local","command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","--ctx-agent","zcode","/bin/context-mode"],"enabled":true}}}}`
	writeMcpSeed(t, path, owned)
	adapter := McpAdapterFor("zcode")
	if r := adapter.ConfigureMcp("context-mode", core.WithCommand(cmd)); r.Err != nil || !r.Changed {
		t.Fatalf("owned configure refused: %+v", r)
	}
	if !adapter.HasMcp("context-mode", core.WithCommand(cmd)) {
		t.Fatal("has false after configure")
	}
	if r := adapter.RemoveMcp("context-mode", core.WithCommand(cmd)); r.Err != nil || !r.Changed {
		t.Fatalf("owned remove refused: %+v", r)
	}
}

// McpOwned uses the same shape check as configure/remove: exact tokless
// run-mcp shape is owned; foreign entries and entries with user-added keys
// (env, etc.) are not.
func TestKimiZcodeMcpOwnedShapeCheck(t *testing.T) {
	kimiMcpTestHome(t)
	cases := []struct {
		name, agent, path, seed string
		want                    bool
	}{
		{"kimi owned", "kimi", util.KimiPathsResolved().McpConfig,
			`{"mcpServers":{"context-mode":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","/bin/context-mode"],"type":"stdio","enable":true}}}`, true},
		{"kimi foreign", "kimi", util.KimiPathsResolved().McpConfig,
			`{"mcpServers":{"context-mode":{"command":"/mine/tokless","args":["my-server"]}}}`, false},
		{"kimi env added", "kimi", util.KimiPathsResolved().McpConfig,
			`{"mcpServers":{"context-mode":{"command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","/bin/context-mode"],"env":{"FOO":"bar"}}}}`, false},
		{"zcode owned", "zcode", util.ZcodePathsResolved().McpConfig,
			`{"mcp":{"servers":{"context-mode":{"type":"local","command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","--ctx-agent","zcode","/bin/context-mode"],"enabled":true}}}}`, true},
		{"zcode foreign", "zcode", util.ZcodePathsResolved().McpConfig,
			`{"mcp":{"servers":{"context-mode":{"type":"stdio","command":"/mine/tokless","args":["my-server"]}}}}`, false},
		{"zcode env added", "zcode", util.ZcodePathsResolved().McpConfig,
			`{"mcp":{"servers":{"context-mode":{"type":"local","command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","--ctx-agent","zcode","/bin/context-mode"],"enabled":true,"env":{"FOO":"bar"}}}}}`, false},
		{"zcode extra key", "zcode", util.ZcodePathsResolved().McpConfig,
			`{"mcp":{"servers":{"context-mode":{"type":"local","command":"/home/u/.local/bin/tokless","args":["run-mcp","--context-mode","--ctx-agent","zcode","/bin/context-mode"],"enabled":true,"cwd":"/tmp"}}}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeMcpSeed(t, tc.path, tc.seed)
			if got := McpOwned(tc.agent, "context-mode"); got != tc.want {
				t.Fatalf("McpOwned(%q, context-mode) = %v, want %v", tc.agent, got, tc.want)
			}
		})
	}
}
