package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Project-local Codex cleanup must not follow a symlinked .codex directory
// out of the project: the home Codex dir is cleaned unconditionally, but the
// project copy is only touched when every path component is a real file or
// directory inside the project (util.SafeProjectPath).
func TestCleanupCodexHooksRefusesSymlinkedProjectCodex(t *testing.T) {
	proj := t.TempDir()
	outside := t.TempDir()
	cfg := `{
  "hooks": {
    "SessionStart": [
      {"matcher":"startup","hooks":[{"type":"command","command":"context-mode hook codex sessionstart"}]}
    ]
  }
}`
	hooksPath := filepath.Join(outside, "hooks.json")
	if err := os.WriteFile(hooksPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(proj, ".codex")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	cleanupCodexContextModeHooks()
	raw, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatalf("hooks.json outside project removed through symlinked .codex: %v", err)
	}
	if string(raw) != cfg {
		t.Fatalf("hooks.json outside project rewritten through symlinked .codex:\n%s", raw)
	}
}

func TestCleanupWorkspaceCodexMcpRefusesSymlinkedProjectCodex(t *testing.T) {
	proj := t.TempDir()
	outside := t.TempDir()
	cfg := "[mcp_servers.context-mode]\ncommand = \"context-mode\"\n"
	configPath := filepath.Join(outside, "config.toml")
	if err := os.WriteFile(configPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(proj, ".codex")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	cleanupWorkspaceCodexContextModeMcp(filepath.Join(proj, "active-codex-home"))
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "mcp_servers.context-mode") {
		t.Fatalf("config.toml outside project rewritten through symlinked .codex:\n%s", raw)
	}
}

func TestEnsureProjectmemProjectRefusesSymlinkedProjectmem(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	legacy := filepath.Join(outside, "AI_INSTRUCTIONS.md")
	if err := os.WriteFile(legacy, []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".projectmem")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Setenv("TOKLESS_TEST", "1")
	if err := EnsureProjectmemProject(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("AI_INSTRUCTIONS.md outside project removed through symlinked .projectmem: %v", err)
	}
}
