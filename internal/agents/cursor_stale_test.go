package agents

import (
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestCursorMcpHasAnyAcceptsStaleToklessPath(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := filepath.Join(home, ".cursor", "mcp.json")
	for _, tt := range []struct {
		command string
		strict  bool
		loose   bool
	}{
		{"/home/u/Downloads/tokless-linux-x64", false, true},
		{"/opt/acme/bin/tokless-wrapper", false, false},
	} {
		entry := cursorMcpEntryFor("projectmem", false)
		entry.Set("command", tt.command)
		servers := util.NewOrderedMap()
		servers.Set("projectmem", entry)
		cfg := util.NewOrderedMap()
		cfg.Set("mcpServers", servers)
		if err := util.WriteFile(p, util.StringifyJSON(cfg)); err != nil {
			t.Fatal(err)
		}
		if got := CursorMcpHas("projectmem"); got != tt.strict {
			t.Errorf("strict(%q) = %v, want %v", tt.command, got, tt.strict)
		}
		if got := CursorMcpHasAny("projectmem"); got != tt.loose {
			t.Errorf("loose(%q) = %v, want %v", tt.command, got, tt.loose)
		}
	}
}
