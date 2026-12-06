package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// TestRunInitAddKeepsUnselectedWiringAndSelection checks that --add never unwires or narrows.
func TestRunInitAddKeepsUnselectedWiringAndSelection(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")

	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"principles", "context-mode"}}); code != 0 {
		t.Fatalf("seed RunInit returned %d", code)
	}
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph"}, Add: true}); code != 0 {
		t.Fatalf("additive RunInit returned %d", code)
	}
	if !wiredFor(t, "context-mode", "claude") {
		t.Fatal("--add unwired context-mode")
	}
	if !wiredFor(t, "codegraph", "claude") {
		t.Fatal("--add did not wire codegraph")
	}
	saved := util.LoadSelection()
	if saved == nil || saved.Mode != "selected" || len(saved.Tools) != 3 {
		t.Fatalf("--add must merge the persisted selection: %+v", saved)
	}
}

// TestRunInitAddLeavesFullOrMissingSelection checks that --add never creates a narrowing selection.
func TestRunInitAddLeavesFullOrMissingSelection(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")

	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph"}, Add: true}); code != 0 {
		t.Fatalf("additive RunInit returned %d", code)
	}
	if util.LoadSelection() != nil {
		t.Fatal("--add created a selection file that would narrow later runs")
	}
}

// TestRunInitNoProjectSkipsRepositorySetup checks that --no-project leaves the cwd repository alone.
func TestRunInitNoProjectSkipsRepositorySetup(t *testing.T) {
	seedInitEnv(t)
	t.Setenv("TOKLESS_TEST", "")
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	projectmemSeedProject(InitOptions{NoProject: true}, []*core.ToolManifest{core.GetTool("projectmem")})
	if util.Exists(filepath.Join(repo, ".projectmem")) {
		t.Fatal("--no-project created .projectmem")
	}
}

// TestRunInitDryRunKeepsInstructionBytes checks that dry-run never normalizes instruction files.
func TestRunInitDryRunKeepsInstructionBytes(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	path := util.ClaudeCodePaths().Instructions
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	irregular := "<!-- a-start -->\nA\n<!-- a-end --><!-- b-start -->\nB\n<!-- b-end -->\n"
	if err := os.WriteFile(path, []byte(irregular), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph"}, DryRun: true, Add: true}); code != 0 {
		t.Fatalf("dry-run RunInit returned %d", code)
	}
	if got := readFileString(t, path); got != irregular {
		t.Fatalf("dry-run rewrote instructions:\n%q", got)
	}
}

// TestRunInitDryRunLeavesCodexConfigAbsent checks that context-mode's Codex wiring honors dry-run.
func TestRunInitDryRunLeavesCodexConfigAbsent(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "codex")
	if code := RunInit(InitOptions{Agents: []string{"codex"}, Tools: []string{"context-mode"}, DryRun: true, Add: true}); code != 0 {
		t.Fatalf("dry-run RunInit returned %d", code)
	}
	if util.Exists(util.CodexPathsResolved().Config) {
		t.Fatal("dry-run wrote Codex config.toml")
	}
}

// TestRunInitNoProjectSkipsClaudeProjectLocalSettings checks that --no-project never writes cwd/.claude.
func TestRunInitNoProjectSkipsClaudeProjectLocalSettings(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	repo := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"context-mode"}, Add: true, NoProject: true}); code != 0 {
		t.Fatalf("RunInit returned %d", code)
	}
	if util.Exists(filepath.Join(repo, ".claude")) {
		t.Fatal("--no-project wrote cwd/.claude")
	}
}
