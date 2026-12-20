package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopilotMcpOwnedSkipsProjectWhenProjectLocalDisabled(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"servers":{"codegraph":{"command":"tokless","args":["run-mcp","--agent","copilot","codegraph"]}}}`
	if err := os.WriteFile(filepath.Join(proj, ".vscode", "mcp.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)
	oldRoot := ideProjectRoot
	SetIdeProjectRoot("")
	defer SetIdeProjectRoot(oldRoot)

	prev := ProjectLocalDisabled
	ProjectLocalDisabled = false
	if !McpOwned("copilot", "codegraph") {
		t.Fatal("project entry not owned when project-local enabled")
	}
	ProjectLocalDisabled = true
	defer func() { ProjectLocalDisabled = prev }()
	if McpOwned("copilot", "codegraph") {
		t.Fatal("project entry counted as owned when project-local disabled")
	}
}

func TestCopilotIdeChecksSkipOutsideProject(t *testing.T) {
	proj := t.TempDir()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)
	oldRoot := ideProjectRoot
	SetIdeProjectRoot(".")
	defer SetIdeProjectRoot(oldRoot)
	prev := ProjectLocalDisabled
	ProjectLocalDisabled = false
	defer func() { ProjectLocalDisabled = prev }()

	if IdeInProject() {
		t.Fatal("temp dir must not be a project")
	}
	if !HasCopilotIdeRtkHook() || !HasCopilotIdeRtkHookCanonical() ||
		!HasCopilotIdeCodegraphIndexHook() || !HasCopilotIdeProjectmemHook() ||
		!CopilotIdeMcpHas("codegraph") || !CopilotMcpBounded("context-mode", true) {
		t.Fatal("project-scoped Copilot checks failed outside a project")
	}
}
