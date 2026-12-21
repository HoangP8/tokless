package agents

import (
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// An unparseable settings.json (truncated, hand-edited, top-level
// non-object) must be preserved byte-for-byte: AllowClaudeBashPattern
// runs on every RTK wire and used to replace the whole file with just
// the new permission entry.
func TestAllowClaudeBashPatternPreservesUnparseableSettings(t *testing.T) {
	for _, raw := range []string{
		`{"env":{"ANTHROPIC_API_KEY":"sk-secret"},"model":"opus","permiss`,
		`["not","an","object"]`,
		`"just a string"`,
	} {
		claudeProxyTestHome(t)
		p := util.ClaudeCodePaths()
		if err := util.WriteFile(p.Settings, raw); err != nil {
			t.Fatal(err)
		}
		AllowClaudeBashPattern("Bash(rtk *)")
		got, _ := util.ReadFileSafe(p.Settings)
		if got != raw {
			t.Fatalf("settings overwritten for %q: got %q", raw, got)
		}
	}
}

// A non-object permissions value must not be silently replaced either.
func TestAllowClaudeBashPatternPreservesNonObjectPermissions(t *testing.T) {
	claudeProxyTestHome(t)
	p := util.ClaudeCodePaths()
	raw := `{"permissions":"user-managed","model":"opus"}`
	if err := util.WriteFile(p.Settings, raw); err != nil {
		t.Fatal(err)
	}
	AllowClaudeBashPattern("Bash(rtk *)")
	got, _ := util.ReadFileSafe(p.Settings)
	if got != raw {
		t.Fatalf("settings overwritten: got %q", got)
	}
}

// A non-array allow value must not be silently replaced.
func TestAllowClaudeBashPatternPreservesNonArrayAllow(t *testing.T) {
	claudeProxyTestHome(t)
	p := util.ClaudeCodePaths()
	raw := `{"permissions":{"allow":"Bash(ls *)"}}`
	if err := util.WriteFile(p.Settings, raw); err != nil {
		t.Fatal(err)
	}
	AllowClaudeBashPattern("Bash(rtk *)")
	got, _ := util.ReadFileSafe(p.Settings)
	if got != raw {
		t.Fatalf("settings overwritten: got %q", got)
	}
}

// The happy path still appends the pattern and keeps existing keys.
func TestAllowClaudeBashPatternAppendsAndPreservesKeys(t *testing.T) {
	claudeProxyTestHome(t)
	p := util.ClaudeCodePaths()
	raw := `{"env":{"KEEP":"1"},"permissions":{"allow":["Bash(ls *)"]}}`
	if err := util.WriteFile(p.Settings, raw); err != nil {
		t.Fatal(err)
	}
	AllowClaudeBashPattern("Bash(rtk *)")
	got, _ := util.ReadFileSafe(p.Settings)
	cfg := util.TryParseJsonc(got)
	if cfg == nil {
		t.Fatalf("settings unparseable after allow: %q", got)
	}
	if v, _ := cfg.Get("env"); v == nil {
		t.Fatalf("env key lost: %q", got)
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		t.Fatalf("permissions lost: %q", got)
	}
	allowRaw, _ := perms.Get("allow")
	allow, _ := allowRaw.([]any)
	found := false
	for _, x := range allow {
		if s, _ := x.(string); s == "Bash(rtk *)" {
			found = true
		}
	}
	if !found || len(allow) != 2 {
		t.Fatalf("allow = %v, want existing entry plus Bash(rtk *)", allow)
	}
	if !strings.Contains(got, "Bash(ls *)") {
		t.Fatalf("existing allow entry lost: %q", got)
	}
}
