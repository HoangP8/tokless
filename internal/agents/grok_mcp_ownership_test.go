package agents

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestGrokMcpForeignEntryRefused(t *testing.T) {
	seed := "[mcp_servers.codegraph]\ncommand = \"my-server\"\nargs = [\"--flag\"]\nenabled = false\nstartup_timeout_sec = 30\n"
	grokSeedConfig(t, seed)
	if changed, _, err := ConfigureGrokMcp("codegraph"); err == nil || changed {
		t.Fatalf("Configure foreign = (%v, %v), want refusal", changed, err)
	}
	if changed, err := RemoveGrokMcp("codegraph"); err == nil || changed {
		t.Fatalf("Remove foreign = (%v, %v), want refusal", changed, err)
	}
	got, _ := os.ReadFile(grokConfigFile())
	if string(got) != seed {
		t.Fatalf("foreign entry mutated:\n%s", got)
	}
}

func TestGrokMcpUnparseableTableRefused(t *testing.T) {
	seed := "[mcp_servers.context-mode]\ncommand = 42\n"
	grokSeedConfig(t, seed)
	if _, _, err := ConfigureGrokMcp("context-mode"); err == nil {
		t.Fatal("unparseable table overwritten")
	}
	got, _ := os.ReadFile(grokConfigFile())
	if string(got) != seed {
		t.Fatalf("unparseable entry mutated:\n%s", got)
	}
}

func TestGrokMcpOwnedRewirePreservesUserKeys(t *testing.T) {
	setGrokTestHome(t)
	if _, _, err := ConfigureGrokMcp("codegraph"); err != nil {
		t.Fatal(err)
	}
	raw, _ := util.ReadFileSafe(grokConfigFile())
	raw = strings.Replace(raw, "enabled = true", "enabled = true\nstartup_timeout_sec = 30", 1)
	if err := util.WriteFile(grokConfigFile(), raw); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConfigureGrokMcp("codegraph"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(grokConfigFile())
	if !strings.Contains(string(got), "startup_timeout_sec") {
		t.Fatalf("user key dropped on rewire:\n%s", got)
	}
	if changed, err := RemoveGrokMcp("codegraph"); err != nil || !changed {
		t.Fatalf("Remove owned = (%v, %v)", changed, err)
	}
}
