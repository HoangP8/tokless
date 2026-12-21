package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The wire side refuses symlinked project-local settings via
// claudeProjectLocalSettings (TestAllowClaudeProjectLocalRefusesSymlinks);
// unwire must refuse the same escapes instead of rewriting or deleting the
// file outside the project.
func TestDisallowClaudeMcpToolProjectLocalRefusesSymlinks(t *testing.T) {
	seed := `{"permissions":{"allow":["mcp__context-mode__.*","WebSearch"]}}`

	proj := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "settings.local.json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(proj, ".claude")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	DisallowClaudeMcpToolProjectLocal("context-mode")
	raw, err := os.ReadFile(filepath.Join(outside, "settings.local.json"))
	if err != nil {
		t.Fatalf("settings outside project removed through symlinked .claude: %v", err)
	}
	if string(raw) != seed {
		t.Fatalf("settings outside project rewritten through symlinked .claude: %s", raw)
	}

	proj2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj2, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "settings.local.json")
	if err := os.Symlink(target, filepath.Join(proj2, ".claude", "settings.local.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Chdir(proj2); err != nil {
		t.Fatal(err)
	}
	DisallowClaudeMcpToolProjectLocal("context-mode")
	raw, err = os.ReadFile(target)
	if err != nil {
		t.Fatalf("symlinked settings target removed: %v", err)
	}
	if string(raw) != seed {
		t.Fatalf("symlinked settings target changed: %s", raw)
	}
}

func TestDisallowClaudeMcpToolProjectLocalStillUnwiresRealFile(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"permissions":{"allow":["mcp__context-mode__.*","WebSearch"]}}`
	path := filepath.Join(proj, ".claude", "settings.local.json")
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	DisallowClaudeMcpToolProjectLocal("context-mode")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(raw); !strings.Contains(got, `"WebSearch"`) || strings.Contains(got, "mcp__context-mode") {
		t.Fatalf("real project settings not unwired: %s", got)
	}
}
