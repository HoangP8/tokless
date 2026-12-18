package commands

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestResyncWiringStaleOnlyRewritesOwnedNonCanonical(t *testing.T) {
	ctxAgentEnv(t, true)
	seedAgentInstalled(t, "opencode")
	for _, tt := range []struct {
		name             string
		owned, canonical bool
		staleOnly        bool
		want             int
	}{
		{"owned stale is rewritten", true, false, true, 1},
		{"owned canonical is skipped", true, true, true, 0},
		{"foreign is skipped", false, false, true, 0},
		{"full resync rewrites canonical", true, true, false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wired := 0
			tool := &core.ToolManifest{
				ID: "fake",
				WireFor: map[string]core.AgentFn{"opencode": func(core.RunOpts) (bool, error) {
					wired++
					return true, nil
				}},
				OwnedFor:  func(string) bool { return tt.owned },
				VerifyFor: map[string]core.VerifyFn{"opencode": func() *bool { return core.BoolPtr(tt.canonical) }},
			}
			resyncWiringOpts([]*core.ToolManifest{tool}, core.RunOpts{}, tt.staleOnly)
			if wired != tt.want {
				t.Fatalf("wired %d times, want %d", wired, tt.want)
			}
		})
	}
}

// homeText concatenates every file under home, so a test can assert nothing changed.
func homeText(t *testing.T, home string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		b.WriteString(p + "\n" + string(raw) + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestStaleWiringLeavesForeignMcpEntries(t *testing.T) {
	const current = "/opt/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	for _, agent := range []string{"codex", "grok", "pi"} {
		t.Run(agent, func(t *testing.T) {
			t.Setenv("TOKLESS_TEST", "1")
			home := withSelHome(t)
			seedAgentInstalled(t, agent)
			tools := []*core.ToolManifest{core.GetTool("projectmem"), core.GetTool("codegraph")}
			for _, tool := range tools {
				if ok, err := tool.WireFor[agent](core.RunOpts{}); !ok || err != nil {
					t.Fatalf("%s wire: ok=%v err=%v", tool.ID, ok, err)
				}
			}
			staleRewrite(t, home, current, "/usr/bin/npx")
			before := homeText(t, home)
			for _, tool := range tools {
				if tool.OwnedFor(agent) {
					t.Fatalf("%s: foreign entry counts as owned", tool.ID)
				}
			}
			if resyncStaleWiring(tools, nil) {
				t.Fatal("stale repair rewrote a foreign entry")
			}
			if homeText(t, home) != before {
				t.Fatal("foreign entry changed on update")
			}
		})
	}
}

func TestResyncStaleWiringRepairsReleaseAssetMcp(t *testing.T) {
	withSelHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	seedAgentInstalled(t, "cursor")
	if _, err := core.GetTool("projectmem").WireFor["cursor"](core.RunOpts{}); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(core.GetAgent("cursor").ConfigDir(), "mcp.json")
	var cfg struct {
		McpServers map[string]map[string]any `json:"mcpServers"`
	}
	load := func() {
		raw, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(raw, &cfg) != nil {
			t.Fatal("cursor mcp.json unreadable")
		}
	}
	load()
	canonical := cfg.McpServers["projectmem"]["command"]
	cfg.McpServers["projectmem"]["command"] = "/home/u/Downloads/tokless-linux-x64"
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if agents.CursorMcpHas("projectmem") {
		t.Fatal("release-asset entry passes strict check; setup is not stale")
	}
	resyncStaleWiring([]*core.ToolManifest{core.GetTool("projectmem")}, nil)
	load()
	if got := cfg.McpServers["projectmem"]["command"]; got != canonical {
		t.Fatalf("command = %v, want canonical %v", got, canonical)
	}
}
