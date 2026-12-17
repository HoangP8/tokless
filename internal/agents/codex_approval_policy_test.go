package agents

import (
	"strings"
	"testing"
)

// MCP configure injects approval_policy with the managed marker so disable
// cleanup can remove it; a user-set policy is left untouched and unmarked.
func TestApplyCodexApprovalPolicyMarksInjectedValue(t *testing.T) {
	got := applyCodexApprovalPolicy("[mcp_servers.codegraph]\ncommand = \"x\"\n")
	if !strings.Contains(got, `approval_policy = "on-request"`) || !strings.Contains(got, codexApprovalPolicyMarker) {
		t.Fatalf("injected policy must carry marker:\n%s", got)
	}
	user := "approval_policy = \"never\"\n"
	if got := applyCodexApprovalPolicy(user); got != user {
		t.Fatalf("user policy must be untouched:\n%s", got)
	}
}

// Only a real table header counts; comments/strings mentioning
// [mcp_servers. must not block approval_policy cleanup.
func TestCodexHasMcpServerTable(t *testing.T) {
	yes := []string{
		"[mcp_servers.codegraph]\ncommand = \"x\"\n",
		"  [ mcp_servers . codegraph ]\n",
		"approval_policy = \"on-request\"\n\n[mcp_servers.context_mode.env]\n",
	}
	no := []string{
		"# [mcp_servers.codegraph] was here\n",
		"note = \"see [mcp_servers.codegraph] docs\"\n",
		"[features]\nhooks = true\n",
		"",
	}
	for _, raw := range yes {
		if !codexHasMcpServerTable(raw) {
			t.Errorf("want table detected:\n%s", raw)
		}
	}
	for _, raw := range no {
		if codexHasMcpServerTable(raw) {
			t.Errorf("want no table:\n%s", raw)
		}
	}
}
