package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// dshUpstreamCodegraph is verbatim codegraph 1.6.5 `install --target dsh` output,
// followed by an unrelated block.
const dshUpstreamCodegraph = `- insert:
    - id: mcp-codegraph
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: codegraph
        transport: stdio
        command: codegraph
        args:
          - serve
          - --mcp
- insert:
    - id: other
`

func TestDshReplacesUpstreamCodegraphBlockWithoutNode(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	path := filepath.Join(home, ".dsh", "cordis.patch.yml")
	_ = util.EnsureDir(filepath.Dir(path))
	if err := util.WriteFile(path, dshUpstreamCodegraph); err != nil {
		t.Fatal(err)
	}
	orig := util.BunFallback
	t.Cleanup(func() { util.BunFallback = orig })
	a := dshMcpAdapterValue
	cmd := core.WithCommand([]string{"/usr/bin/tokless", "run-mcp", "--agent", "dsh"})

	util.BunFallback = func() string { return "" }
	if !a.HasMcp("codegraph") {
		t.Fatal("upstream block rejected although Node works")
	}
	a.ConfigureMcp("codegraph", cmd)
	if raw, _ := os.ReadFile(path); string(raw) != dshUpstreamCodegraph {
		t.Fatalf("block rewritten although Node works: %s", raw)
	}

	util.BunFallback = func() string { return "/fake/bun" }
	if util.IsWin {
		return
	}
	if a.HasMcp("codegraph") {
		t.Fatal("upstream block accepted with Bun only")
	}
	a.ConfigureMcp("codegraph", cmd)
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "tokless") || strings.Contains(string(raw), "command: codegraph") || !strings.Contains(string(raw), "id: other") {
		t.Fatalf("block not replaced cleanly: %s", raw)
	}
	if !a.HasMcp("codegraph") {
		t.Fatal("replaced block not accepted")
	}
}

func TestDshKeepsUserOwnedCodegraphBlockWithoutNode(t *testing.T) {
	if util.IsWin {
		t.Skip("Bun-only wiring is Unix-only")
	}
	const head = `- insert:
    - id: mcp-codegraph
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: codegraph
        transport: stdio
`
	for name, tail := range map[string]string{
		"bun with env":     "        command: bun\n        args: [\"/home/u/.bun/bin/codegraph\",\"serve\",\"--mcp\"]\n        env: {A: \"1\"}\n",
		"extra arg":        "        command: codegraph\n        args: [\"serve\",\"--mcp\",\"--path\",\"/x\"]\n",
		"extra list item":  "        command: codegraph\n        args:\n          - serve\n          - --mcp\n          - --path\n          - /x\n",
		"extra key":        "        command: codegraph\n        args: [\"serve\",\"--mcp\"]\n        env: {A: \"1\"}\n",
		"other executable": "        command: mycodegraph\n        args: [\"serve\",\"--mcp\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			util.SetHomeOverride(home)
			t.Cleanup(func() { util.SetHomeOverride("") })
			path := filepath.Join(home, ".dsh", "cordis.patch.yml")
			_ = util.EnsureDir(filepath.Dir(path))
			user := head + tail
			if err := util.WriteFile(path, user); err != nil {
				t.Fatal(err)
			}
			orig := util.BunFallback
			t.Cleanup(func() { util.BunFallback = orig })
			util.BunFallback = func() string { return "/fake/bun" }
			a := dshMcpAdapterValue
			a.ConfigureMcp("codegraph", core.WithCommand([]string{"/usr/bin/tokless", "run-mcp"}))
			a.RemoveMcp("codegraph")
			if raw, _ := os.ReadFile(path); string(raw) != user {
				t.Fatalf("user block changed: %s", raw)
			}
			if !a.HasMcp("codegraph") {
				t.Fatal("user-owned block rejected")
			}
		})
	}
}
