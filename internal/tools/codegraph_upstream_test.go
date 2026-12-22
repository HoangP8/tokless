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

// Codegraph's installer writes its own entry over tokless's on every run.
func TestCodegraphWireReplacesUpstreamEntry(t *testing.T) {
	const toml = "[mcp_servers.codegraph]\ncommand = \"codegraph\"\nargs = [\"serve\", \"--mcp\"]\n"
	const typed = `{"mcpServers":{"codegraph":{"type":"stdio","command":"codegraph","args":["serve","--mcp"]}}}`
	const plain = `{"mcpServers":{"codegraph":{"command":"codegraph","args":["serve","--mcp"]}}}`
	for _, tc := range []struct{ agent, file, entry string }{
		{"codex", ".codex/config.toml", toml},
		{"grok", ".grok/config.toml", toml},
		{"droid", ".factory/mcp.json", typed},
		{"kimi", ".kimi-code/mcp.json", plain},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			bunOnlyHome(t)
			util.BunFallback = func() string { return "" }
			util.PinToklessPersisted(filepath.Join(util.Home(), "tokless"))
			t.Cleanup(func() { util.PinToklessPersisted("") })
			for _, env := range []string{"CODEX_HOME", "GROK_HOME", "KIMI_CODE_HOME"} {
				t.Setenv(env, "")
			}
			path := filepath.Join(util.Home(), filepath.FromSlash(tc.file))
			entry := tc.entry
			codegraphUpstreamInstall = func(core.RunOpts, string) bool {
				return util.WriteFile(path, entry) == nil
			}
			for _, run := range []string{"first", "repeat"} {
				if ok, err := codegraphWire(tc.agent)(core.RunOpts{}); !ok || err != nil {
					raw, _ := os.ReadFile(path)
					t.Fatalf("%s wire = %v, %v:\n%s", run, ok, err, raw)
				}
			}
			if tc.agent == "droid" && !agents.RemoveDroidMcp("codegraph") {
				t.Fatal("wired entry not removed")
			}
			entry = strings.Replace(tc.entry, `"--mcp"`, `"--mcp", "--mine"`, 1)
			if ok, _ := codegraphWire(tc.agent)(core.RunOpts{}); ok {
				t.Fatal("custom entry reported as wired")
			}
			if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), "--mine") {
				t.Fatalf("custom entry overwritten:\n%s", raw)
			}
		})
	}
}
