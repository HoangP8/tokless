package agents

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestCursorMigratesBareCodegraphEntries(t *testing.T) {
	for name, entry := range map[string]string{
		"typed":   `{"type":"stdio","command":"codegraph","args":["serve","--mcp"]}`,
		"untyped": `{"command":"codegraph","args":["serve","--mcp"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			util.SetHomeOverride(home)
			t.Cleanup(func() { util.SetHomeOverride("") })
			if err := util.WriteFile(util.CursorGlobalMcpPath(), `{"mcpServers":{"codegraph":`+entry+`}}`); err != nil {
				t.Fatal(err)
			}
			ConfigureCursorMcp("codegraph")
			raw, _ := os.ReadFile(util.CursorGlobalMcpPath())
			if !strings.Contains(string(raw), "run-mcp") {
				t.Fatalf("bare entry not migrated: %s", raw)
			}
		})
	}
	t.Run("extra field stays user-owned", func(t *testing.T) {
		home := t.TempDir()
		util.SetHomeOverride(home)
		t.Cleanup(func() { util.SetHomeOverride("") })
		body := `{"mcpServers":{"codegraph":{"command":"codegraph","args":["serve","--mcp"],"env":{"A":"1"}}}}`
		if err := util.WriteFile(util.CursorGlobalMcpPath(), body); err != nil {
			t.Fatal(err)
		}
		ConfigureCursorMcp("codegraph")
		if raw, _ := os.ReadFile(util.CursorGlobalMcpPath()); strings.Contains(string(raw), "run-mcp") {
			t.Fatalf("entry with user fields was overwritten: %s", raw)
		}
	})
}
