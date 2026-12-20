package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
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
	if err := util.SaveSelection("full", []string{}); err != nil {
		t.Fatal(err)
	}
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph"}, Add: true}); code != 0 {
		t.Fatalf("additive RunInit over full returned %d", code)
	}
	if saved := util.LoadSelection(); saved == nil || saved.Mode != "full" {
		t.Fatalf("--add narrowed a full selection: %+v", saved)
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
	// A fake pjm that creates .projectmem, so a missing guard shows up even without projectmem installed.
	bin := t.TempDir()
	name, script := "pjm", "#!/bin/sh\nmkdir .projectmem\n"
	if util.IsWin {
		name, script = "pjm.bat", "@mkdir .projectmem\r\n"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	pm := []*core.ToolManifest{core.GetTool("projectmem")}
	before := treeBytes(t, repo)
	projectmemSeedProject(InitOptions{NoProject: true}, pm)
	assertTreeUnchanged(t, repo, before)
	projectmemSeedProject(InitOptions{}, pm)
	if !util.Exists(filepath.Join(repo, ".projectmem")) {
		t.Fatal("control run without --no-project did not reach pjm init")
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

// enterRepo makes a temporary Git-like project the working directory for the test.
func enterRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	repo := t.TempDir()
	files[".git/HEAD"] = "ref: refs/heads/main\n"
	files["go.mod"] = "module x\n"
	for rel, body := range files {
		path := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	return repo
}

// treeBytes maps every path under root to its contents ("" marks a directory).
func treeBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if info.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		raw, err := os.ReadFile(path)
		out[rel] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertTreeUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	after := treeBytes(t, root)
	for k, v := range before {
		if got, ok := after[k]; !ok || got != v {
			t.Errorf("project path changed or removed: %s", k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			t.Errorf("project path created: %s", k)
		}
	}
}

// withWireStub swaps one tool/agent wire function for the duration of a test.
func withWireStub(t *testing.T, toolID, agentID string, fn core.AgentFn) {
	t.Helper()
	tool := core.GetTool(toolID)
	saved, had := tool.WireFor[agentID]
	tool.WireFor[agentID] = fn
	t.Cleanup(func() {
		if had {
			tool.WireFor[agentID] = saved
		} else {
			delete(tool.WireFor, agentID)
		}
	})
}

// TestRunInitNoProjectLeavesCursorProjectAlone checks that --no-project skips Cursor project rules and their hook.
func TestRunInitNoProjectLeavesCursorProjectAlone(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "cursor")
	repo := enterRepo(t, map[string]string{
		".cursor/rules/team.mdc":          "---\nalwaysApply: true\n---\nteam rule\n",
		".cursor/rules/context-tools.mdc": util.CursorProjectRuleContent(util.CursorProjectRuleSpecs()[4]),
	})
	if err := util.SaveSelection("selected", []string{"principles"}); err != nil {
		t.Fatal(err)
	}
	before := treeBytes(t, repo)
	if code := RunInit(InitOptions{Agents: []string{"cursor"}, Tools: []string{"codegraph"}, Add: true, NoProject: true}); code != 0 {
		t.Fatalf("RunInit returned %d", code)
	}
	assertTreeUnchanged(t, repo, before)
	if !wiredFor(t, "codegraph", "cursor") {
		t.Fatal("--no-project skipped global Cursor wiring")
	}
}

// TestRunInitAddCursorRulesSeeAddedTools checks that --add applies project rules for tools being added.
func TestRunInitAddCursorRulesSeeAddedTools(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "cursor")
	repo := enterRepo(t, map[string]string{})
	if code := RunInit(InitOptions{Agents: []string{"cursor"}, Tools: []string{"principles", "context-mode"}}); code != 0 {
		t.Fatalf("seed RunInit returned %d", code)
	}
	// A Tokless-written rule for a tool outside the selection must survive an additive run.
	memory := filepath.Join(repo, ".cursor", "rules", "project-memory.mdc")
	if err := os.WriteFile(memory, []byte(util.CursorProjectRuleContent(util.CursorProjectRuleSpecs()[5])), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := RunInit(InitOptions{Agents: []string{"cursor"}, Tools: []string{"codegraph"}, Add: true}); code != 0 {
		t.Fatalf("additive RunInit returned %d", code)
	}
	for _, name := range []string{"principles.mdc", "context-tools.mdc", "code-index.mdc", "project-memory.mdc"} {
		if !util.Exists(filepath.Join(repo, ".cursor", "rules", name)) {
			t.Errorf("missing Cursor rule %s", name)
		}
	}
	if !wiredFor(t, "context-mode", "cursor") || !wiredFor(t, "codegraph", "cursor") {
		t.Fatal("expected context-mode and codegraph wired for Cursor")
	}
	saved := util.LoadSelection()
	if saved == nil || saved.Mode != "selected" || len(saved.Tools) != 3 || !contains(saved.Tools, "codegraph") {
		t.Fatalf("selection is not the union: %+v", saved)
	}
}

// TestRunInitAddFailureKeepsSavedSelection checks that a failed --add run never records the added tool.
func TestRunInitAddFailureKeepsSavedSelection(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "cursor")
	repo := enterRepo(t, map[string]string{})
	if err := util.SaveSelection("selected", []string{"principles", "context-mode"}); err != nil {
		t.Fatal(err)
	}
	withWireStub(t, "codegraph", "cursor", func(core.RunOpts) (bool, error) { return false, nil })
	if code := RunInit(InitOptions{Agents: []string{"cursor"}, Tools: []string{"codegraph"}, Add: true}); code != 1 {
		t.Fatalf("expected exit 1 for a failed wire, got %d", code)
	}
	saved := util.LoadSelection()
	if saved == nil || len(saved.Tools) != 2 || contains(saved.Tools, "codegraph") {
		t.Fatalf("failed --add persisted the expanded selection: %+v", saved)
	}
	if util.Exists(filepath.Join(repo, ".cursor", "rules", "code-index.mdc")) {
		t.Fatal("failed --add left a Cursor rule for the unwired tool")
	}
}

const legacyCodexProjectConfig = "[mcp_servers.context-mode]\ncommand = \"context-mode\"\n"
const legacyCodexProjectHooks = `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"context-mode hook codex pretooluse"}]}]}}`

// TestRunInitNoProjectLeavesCodexProjectConfig checks that Codex Context-Mode wiring skips project .codex files.
func TestRunInitNoProjectLeavesCodexProjectConfig(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "codex")
	repo := enterRepo(t, map[string]string{
		".codex/config.toml": legacyCodexProjectConfig,
		".codex/hooks.json":  legacyCodexProjectHooks,
	})
	before := treeBytes(t, repo)
	if code := RunInit(InitOptions{Agents: []string{"codex"}, Tools: []string{"context-mode"}, Add: true, NoProject: true}); code != 0 {
		t.Fatalf("RunInit returned %d", code)
	}
	assertTreeUnchanged(t, repo, before)
	if !strings.Contains(readFileString(t, util.CodexPathsResolved().Config), "[mcp_servers.context_mode]") {
		t.Fatal("global Codex config lacks the context-mode MCP entry")
	}
}

// TestRunInitWithoutNoProjectStillCleansCodexProject checks that default runs keep the legacy cleanup.
func TestRunInitWithoutNoProjectStillCleansCodexProject(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "codex")
	repo := enterRepo(t, map[string]string{
		".codex/config.toml": legacyCodexProjectConfig,
		".codex/hooks.json":  legacyCodexProjectHooks,
	})
	if code := RunInit(InitOptions{Agents: []string{"codex"}, Tools: []string{"context-mode"}, Add: true}); code != 0 {
		t.Fatalf("RunInit returned %d", code)
	}
	if strings.Contains(readFileString(t, filepath.Join(repo, ".codex", "config.toml")), "context-mode") {
		t.Fatal("default run no longer removes the legacy project MCP block")
	}
	if util.Exists(filepath.Join(repo, ".codex", "hooks.json")) {
		t.Fatal("default run no longer removes legacy project context-mode hooks")
	}
}

// TestRunInitDryRunKeepsExcludedToolsWired checks that a non-additive dry-run never unwires excluded tools.
func TestRunInitDryRunKeepsExcludedToolsWired(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"principles", "codegraph"}}); code != 0 {
		t.Fatalf("seed RunInit returned %d", code)
	}
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"principles"}, DryRun: true}); code != 0 {
		t.Fatalf("dry-run RunInit returned %d", code)
	}
	if !wiredFor(t, "codegraph", "claude") {
		t.Fatal("dry-run unwired codegraph")
	}
}

// TestMaybeSelfUpdateHonorsNoSelfUpdate checks that update --no-self-update never checks for a release.
func TestMaybeSelfUpdateHonorsNoSelfUpdate(t *testing.T) {
	saved := util.Version
	util.Version = "1.0.0"
	t.Cleanup(func() { util.Version = saved })
	out, _ := util.CaptureLogs(func() error {
		MaybeSelfUpdate(InitOptions{NoSelfUpdate: true})
		return nil
	})
	if out != "" {
		t.Fatalf("MaybeSelfUpdate ran with NoSelfUpdate: %q", out)
	}
}

const legacyCopilotIdeContextModeHook = `{"version":1,"hooks":{"PreToolUse":[{"type":"command","command":"context-mode hook copilot-vscode pretooluse","timeout":10}]}}`

// TestRunInitNoProjectLeavesCopilotAndKiloProjectFiles checks that --no-project never touches
// Copilot VS Code files or legacy Kilo plugins, even when context-mode migrates Copilot hooks.
func TestRunInitNoProjectLeavesCopilotAndKiloProjectFiles(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "copilot")
	seedAgentInstalled(t, "claude")
	repo := enterRepo(t, map[string]string{
		".github/hooks/context-mode.json": legacyCopilotIdeContextModeHook,
		".kilo/plugin/tokless-rtk.ts":     "// tokless-kilo-rtk-v1\n",
	})
	agents.SetIdeProjectRoot(repo)
	t.Cleanup(func() { agents.SetIdeProjectRoot("") })
	before := treeBytes(t, repo)
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"context-mode"}, Add: true, NoProject: true}); code != 0 {
		t.Fatalf("claude RunInit returned %d", code)
	}
	assertTreeUnchanged(t, repo, before)
	if code := RunInit(InitOptions{Agents: []string{"copilot"}, Tools: []string{"codegraph", "principles"}, Add: true, NoProject: true}); code != 0 {
		t.Fatalf("copilot RunInit returned %d", code)
	}
	assertTreeUnchanged(t, repo, before)
	seedAgentInstalled(t, "kilo")
	if code := RunInit(InitOptions{Agents: []string{"kilo"}, Tools: []string{"rtk"}, Add: true, NoProject: true}); code != 0 {
		t.Fatalf("kilo RunInit returned %d", code)
	}
	assertTreeUnchanged(t, repo, before)
	// Full verification needs the IDE files; the global Copilot CLI hook proves wiring ran.
	if !agents.HasCopilotCodegraphIndexHook() {
		t.Fatal("--no-project skipped global Copilot wiring")
	}
}

// TestRunInitAddCursorWithoutSelectionWritesOnlyAddedRules checks that a fresh --add writes only its own rules.
func TestRunInitAddCursorWithoutSelectionWritesOnlyAddedRules(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "cursor")
	repo := enterRepo(t, map[string]string{})
	if code := RunInit(InitOptions{Agents: []string{"cursor"}, Tools: []string{"codegraph"}, Add: true}); code != 0 {
		t.Fatalf("RunInit returned %d", code)
	}
	entries, err := os.ReadDir(filepath.Join(repo, ".cursor", "rules"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "code-index.mdc" {
		t.Fatalf("want only code-index.mdc, got %v (err %v)", entries, err)
	}
}

// TestRunInitCursorToolFailureKeepsOtherRules checks that one failed tool rolls back only its own Cursor rule.
func TestRunInitCursorToolFailureKeepsOtherRules(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "cursor")
	repo := enterRepo(t, map[string]string{})
	withWireStub(t, "principles", "cursor", func(core.RunOpts) (bool, error) { return false, nil })
	if code := RunInit(InitOptions{Agents: []string{"cursor"}, Tools: []string{"principles", "codegraph"}}); code != 1 {
		t.Fatalf("expected exit 1 for a failed wire, got %d", code)
	}
	rules := filepath.Join(repo, ".cursor", "rules")
	if !util.Exists(filepath.Join(rules, "code-index.mdc")) {
		t.Fatal("a failed tool removed the rule of a wired tool")
	}
	if util.Exists(filepath.Join(rules, "principles.mdc")) {
		t.Fatal("the rule of the failed tool survived")
	}
	if !agents.HasCursorProjectRulesHook() {
		t.Fatal("a failed tool removed the Cursor project-rules hook")
	}
}

// TestRunInitAddEveryToolSavesFull checks that --add reaching every tool saves "full", so future tools are wired too.
func TestRunInitAddEveryToolSavesFull(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	var rest []string
	for _, id := range core.ToolIDs() {
		if id != "principles" {
			rest = append(rest, id)
		}
	}
	if err := util.SaveSelection("selected", rest); err != nil {
		t.Fatal(err)
	}
	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"principles"}, Add: true}); code != 0 {
		t.Fatalf("additive RunInit returned %d", code)
	}
	if saved := util.LoadSelection(); saved == nil || saved.Mode != "full" {
		t.Fatalf("--add covering every tool must save full: %+v", saved)
	}
}
