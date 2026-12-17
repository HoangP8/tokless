package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestAmpMcpForeignEntryPreserved(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AMP_CONFIG_DIR", dir)
	cfg := filepath.Join(dir, "settings.json")
	foreign := "{\n  \"amp.mcpServers\": {\n    \"codegraph\": {\"type\": \"stdio\", \"command\": \"my-server\", \"args\": [\"x\"], \"env\": {\"A\": \"1\"}}\n  }\n}\n"
	if err := os.WriteFile(cfg, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfigureAmpMcpSafe("codegraph"); err == nil {
		t.Fatal("wire overwrote foreign entry")
	}
	if _, err := removeAmpMcpSafe("codegraph"); err == nil {
		t.Fatal("unwire removed foreign entry")
	}
	raw, _ := os.ReadFile(cfg)
	if string(raw) != foreign {
		t.Fatalf("foreign config changed:\n%s", raw)
	}
}

func TestAmpMcpOwnedPreservesExtraKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AMP_CONFIG_DIR", dir)
	cfg := filepath.Join(dir, "settings.json")
	owned := `{"amp.mcpServers":{"codegraph":{"type":"stdio","command":"/old/tokless","args":["run-mcp","--agent","amp","/old/codegraph","serve","--mcp"],"disabled":true,"env":{"A":"1"}}}}`
	if err := os.WriteFile(cfg, []byte(owned), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfigureAmpMcpSafe("codegraph"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfg)
	if !strings.Contains(string(raw), `"env"`) || strings.Contains(string(raw), "/old/tokless") {
		t.Fatalf("extra keys lost or stale path kept:\n%s", raw)
	}
}

func TestCodexGrokMcpForeignPreserved(t *testing.T) {
	codexDir := t.TempDir()
	t.Setenv("CODEX_HOME", codexDir)
	codexCfg := filepath.Join(codexDir, "config.toml")
	foreign := "[mcp_servers.codegraph]\ncommand = \"my-server\"\nargs = [\"x\"]\nenabled = false\n"
	if err := os.WriteFile(codexCfg, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfigureCodexMcpSafe("codegraph"); err == nil {
		t.Fatal("codex wire overwrote foreign")
	}
	if reply := codexMcpAdapter.RemoveMcp("codegraph"); reply.Err == nil {
		t.Fatal("codex unwire removed foreign")
	}
	if raw, _ := os.ReadFile(codexCfg); string(raw) != foreign {
		t.Fatalf("codex foreign changed:\n%s", raw)
	}

	grokDir := t.TempDir()
	t.Setenv("GROK_HOME", grokDir)
	grokCfg := filepath.Join(grokDir, "config.toml")
	if err := os.WriteFile(grokCfg, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfigureGrokMcp("codegraph"); err == nil {
		t.Fatal("grok wire overwrote foreign")
	}
	if _, err := RemoveGrokMcp("codegraph"); err == nil {
		t.Fatal("grok unwire removed foreign")
	}
	if raw, _ := os.ReadFile(grokCfg); string(raw) != foreign {
		t.Fatalf("grok foreign changed:\n%s", raw)
	}
}

func TestDshBlockSiblingPreserved(t *testing.T) {
	raw := "- insert:\n    - id: mcp-codegraph\n      name: '@deepseek-ai/dsh-mcp-client'\n      config:\n        serverName: codegraph\n        transport: stdio\n        command: \"tokless\"\n        args: [\"run-mcp\"]\n    - id: user-plugin\n      name: 'user/plugin'\n"
	start, end, ok := dshBlock(raw, "codegraph")
	if !ok {
		t.Fatal("block not found")
	}
	start = dshRemovalStart(raw, start, strings.Index(raw, "    - id: mcp-codegraph"), end)
	result := raw[:start] + raw[end:]
	if !strings.Contains(result, "- insert:") || !strings.Contains(result, "user-plugin") || strings.Contains(result, "mcp-codegraph") {
		t.Fatalf("sibling damaged:\n%s", result)
	}
}

func TestClaudeAllowPreservesUserEntries(t *testing.T) {
	allow := []any{"mcp__context-mode__custom", "mcp__context-mode__ctx_search", "Bash(ls)"}
	kept := removeClaudeMcpToolEntries(append([]any{}, allow...), "context-mode")
	joined := ""
	for _, x := range kept {
		joined += x.(string) + " "
	}
	if !strings.Contains(joined, "custom") || strings.Contains(joined, "ctx_search") {
		t.Fatalf("kept=%v", kept)
	}
}

func TestExpectedMcpCommand(t *testing.T) {
	if !expectedMcpCommand("amp", "codegraph", []string{"/x/tokless.exe", "run-mcp", "--agent", "amp", "/x/codegraph", "serve", "--mcp"}) {
		t.Fatal("owned shape rejected")
	}
	if expectedMcpCommand("amp", "codegraph", []string{"/x/tokless", "run-mcp", "--agent", "claude", "/x/codegraph", "serve", "--mcp"}) {
		t.Fatal("other agent accepted")
	}
	_ = util.Home
}

func TestOpenCodeMcpForeignEntryRefusedWithError(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	t.Cleanup(func() { util.SetHomeOverride("") })
	path := util.OpenCodePathsResolved().Config
	foreign := `{"mcp":{"codegraph":{"type":"local","command":["my-server","x"],"enabled":true}}}` + "\n"
	if err := util.WriteFile(path, foreign); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfigureOpenCodeMcpV1Safe("codegraph"); err == nil {
		t.Fatal("wire overwrote foreign entry without error")
	}
	if reply := opencodeMcpAdapter.ConfigureMcp("codegraph"); reply.Err == nil {
		t.Fatal("adapter did not surface foreign-entry error")
	}
	if raw, _ := os.ReadFile(path); string(raw) != foreign {
		t.Fatalf("foreign config changed:\n%s", raw)
	}
}
