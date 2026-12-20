package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanupCodexHooksPreservesInvalidJSONC(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")
	bad := "{\n  // user comment\n  \"hooks\": {\n"
	if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	cleanupCodexContextModeHooksInDir(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("invalid hooks.json removed: %v", err)
	}
	if string(raw) != bad {
		t.Fatalf("invalid hooks.json changed:\n%s", raw)
	}
}

func TestCleanupCodexHooksRemovesOnlyManagedEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")
	cfg := `{
  "hooks": {
    "SessionStart": [
      {"matcher":"startup","hooks":[{"type":"command","command":"context-mode hook codex sessionstart"}]},
      {"matcher":"startup","hooks":[{"type":"command","command":"echo user"}]}
    ]
  }
}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	cleanupCodexContextModeHooksInDir(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "context-mode hook codex") {
		t.Fatalf("managed hook kept:\n%s", raw)
	}
	if !strings.Contains(string(raw), "echo user") {
		t.Fatalf("user hook lost:\n%s", raw)
	}
}
