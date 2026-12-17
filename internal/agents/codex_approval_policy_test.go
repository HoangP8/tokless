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
