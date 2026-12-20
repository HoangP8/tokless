package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAllowClaudeMcpToolProjectLocalPreservesAndAppends(t *testing.T) {
	proj := t.TempDir()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	settings := filepath.Join(proj, ".claude", "settings.local.json")
	seed := `{
  "permissions": {
    "allow": [
      "WebSearch",
      "mcp__context-mode__ctx_search"
    ]
  }
}
`
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	AllowClaudeMcpToolProjectLocal("context-mode")
	AllowClaudeMcpToolProjectLocal("codegraph")
	AllowClaudeMcpToolProjectLocal("context-mode")

	raw, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{
		"WebSearch",
		"mcp__context-mode__ctx_search",
		"mcp__context-mode__ctx_execute",
		"mcp__context-mode__ctx_execute_file",
		"mcp__context-mode__ctx_batch_execute",
		"mcp__context-mode__ctx_batch",
		"mcp__context-mode__ctx_index",
		"mcp__context-mode__ctx_fetch_and_index",
		"mcp__codegraph__.*",
		"mcp__codegraph__codegraph_explore",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
		if strings.Count(got, `"`+want+`"`) != 1 {
			t.Fatalf("duplicate %q in %s", want, got)
		}
	}
	if strings.Contains(got, "mcp__context-mode__.*") {
		t.Fatalf("context-mode wildcard should be migrated: %s", got)
	}
}

func TestAllowClaudeProjectLocalRefusesSymlinks(t *testing.T) {
	proj := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(proj, ".claude")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	AllowClaudeMcpToolProjectLocal("codegraph")
	AllowClaudeBashPatternProjectLocal("Bash(ls)")
	if _, err := os.Stat(filepath.Join(outside, "settings.local.json")); err == nil {
		t.Fatal("project settings written through symlinked .claude")
	}

	proj2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj2, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "settings.local.json")
	seed := `{"permissions":{"allow":["WebSearch"]}}`
	if err := os.WriteFile(target, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(proj2, ".claude", "settings.local.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Chdir(proj2); err != nil {
		t.Fatal(err)
	}
	AllowClaudeMcpToolProjectLocal("codegraph")
	AllowClaudeBashPatternProjectLocal("Bash(ls)")
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != seed {
		t.Fatalf("symlinked settings target changed: %s", raw)
	}
}

func TestAllowClaudeMcpToolProjectLocalCreatesFile(t *testing.T) {
	proj := t.TempDir()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	AllowClaudeMcpToolProjectLocal("codegraph")

	raw, err := os.ReadFile(filepath.Join(proj, ".claude", "settings.local.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if !strings.Contains(got, "mcp__codegraph__.*") || !strings.Contains(got, "mcp__codegraph__codegraph_explore") {
		t.Fatalf("missing codegraph permissions in %s", got)
	}
}
