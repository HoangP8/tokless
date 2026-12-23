package agents

import (
	"encoding/json"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func bareCodegraph() *util.OrderedMap {
	m := util.NewOrderedMap()
	m.Set("type", "stdio")
	m.Set("command", "codegraph")
	m.Set("args", []any{"serve", "--mcp"})
	return m
}

func TestClaudeOwnsBareCodegraphOnlyWithoutNode(t *testing.T) {
	orig := util.BunFallback
	t.Cleanup(func() { util.BunFallback = orig })
	util.BunFallback = func() string { return "" }
	if ClaudeMcpOwned("codegraph", bareCodegraph()) {
		t.Fatal("bare codegraph entry owned although Node works")
	}
	util.BunFallback = func() string { return "/fake/bun" }
	want := !util.IsWin
	if got := ClaudeMcpOwned("codegraph", bareCodegraph()); got != want {
		t.Fatalf("ClaudeMcpOwned = %v, want %v with Bun only", got, want)
	}
	other := bareCodegraph()
	other.Set("args", []any{"serve", "--mcp", "--x"})
	if ClaudeMcpOwned("codegraph", other) {
		t.Fatal("foreign codegraph args treated as tokless-owned")
	}
	custom := bareCodegraph()
	custom.Set("command", "/home/me/codegraph/bin/codegraph")
	if ClaudeMcpOwned("codegraph", custom) {
		t.Fatal("custom codegraph path treated as tokless-owned")
	}
}

func TestClaudeMcpHasRejectsBareCodegraphWithoutNode(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	// The unwrapped spawn is "codegraph serve --mcp" on Unix; Windows wraps it.
	bare := util.PickMcpSpawn("codegraph", "serve", "--mcp")
	raw, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"codegraph": map[string]any{"type": "stdio", "command": bare.Command, "args": bare.Args},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(util.ClaudeCodePaths().GlobalJSON, string(raw)); err != nil {
		t.Fatal(err)
	}
	spawn := util.WrapAutoIndex("claude", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	want := append([]string{spawn.Command}, spawn.Args...)
	orig := util.BunFallback
	t.Cleanup(func() { util.BunFallback = orig })

	util.BunFallback = func() string { return "" }
	if !claudeMcpHas("codegraph", want) {
		t.Fatal("bare codegraph entry rejected although Node works")
	}
	util.BunFallback = func() string { return "/fake/bun" }
	if got := claudeMcpHas("codegraph", want); got == !util.IsWin {
		t.Fatalf("bare codegraph entry accepted=%v with Bun only", got)
	}
}
