package agents

import (
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestOmpMcpRoundTripPreservesComments(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	raw := "{ // my omp mcp config - do not lose\n \"mcpServers\": {} }"
	if err := util.WriteFile(ompMcpFile(), raw); err != nil {
		t.Fatal(err)
	}
	if changed, _, err := ConfigureOmpMcp("codegraph"); err != nil || !changed || !OmpMcpHas("codegraph") {
		t.Fatalf("configure changed=%v err=%v", changed, err)
	}
	if got, _ := util.ReadFileSafe(ompMcpFile()); !strings.Contains(got, "// my omp mcp config - do not lose") {
		t.Fatalf("comment lost:\n%s", got)
	}
	if !RemoveOmpMcp("codegraph") {
		t.Fatal("remove failed")
	}
	if got, _ := util.ReadFileSafe(ompMcpFile()); got != raw {
		t.Fatalf("round trip changed config:\n%s", got)
	}
}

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

func TestAmpMcpRoundTripPreservesComments(t *testing.T) {
	setTestHome(t)
	t.Setenv("AMP_CONFIG_DIR", "")
	file := util.AmpPathsResolved().Config
	raw := "{ // amp settings, annotated\n \"amp.mcpServers\": {} }"
	if err := util.WriteFile(file, raw); err != nil {
		t.Fatal(err)
	}
	if changed, _, err := ConfigureAmpMcp("codegraph"); err != nil || !changed {
		t.Fatalf("configure changed=%v err=%v", changed, err)
	}
	if got, _ := util.ReadFileSafe(file); !strings.Contains(got, "// amp settings, annotated") {
		t.Fatalf("comment lost:\n%s", got)
	}
	if !removeAmpMcp("codegraph") {
		t.Fatal("remove failed")
	}
	if got, _ := util.ReadFileSafe(file); got != raw {
		t.Fatalf("round trip changed config:\n%s", got)
	}
}
