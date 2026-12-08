package commands_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/commands"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/testhome"
	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

func TestMain(m *testing.M) {
	// Keep bun's global dir under the test HOME, never the developer's real one.
	os.Unsetenv("BUN_INSTALL")
	os.Unsetenv("XDG_CACHE_HOME")
	agents.Register()
	tools.Register()
	os.Exit(testhome.Run(m))
}

func TestInitFailsBeforeWiringWithoutStableTokless(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "")
	t.Setenv("TOKLESS_INSTALLER_RUN", "")
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	if code := commands.RunInit(commands.InitOptions{Agents: []string{"claude"}}); code != 1 {
		t.Fatalf("RunInit returned %d, want 1", code)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("RunInit wrote Claude config without stable tokless: %v", err)
	}
}

func seedHeadroomOpenCodeTransportPlugin(t *testing.T) {
	t.Helper()
	root := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai", "lib", "python3.13", "site-packages")
	if util.IsWin {
		root = filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai", "Lib", "site-packages")
	}
	if err := util.WriteFile(filepath.Join(root, "headroom", "providers", "opencode", "_dist", "entry.opencode.js"), "export default async () => ({})\n"); err != nil {
		t.Fatal(err)
	}
}

func pinAppDataEnv(t *testing.T, home string) {
	t.Helper()
	if !util.IsWin {
		return
	}
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
}

func fakeUVPATH(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	suffix, body := "", "#!/bin/sh\nexit 0\n"
	if util.IsWin {
		suffix = ".bat"
		body = "@echo off\r\nexit /b 0\r\n"
	}
	for _, name := range []string{"uv", "pjm", "pjm-mcp"} {
		if err := os.WriteFile(filepath.Join(dir, name+suffix), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestInitSandboxWiring(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	fakeUVPATH(t)
	tempdir := t.TempDir()
	pinAppDataEnv(t, tempdir)

	err := os.MkdirAll(filepath.Join(tempdir, ".claude"), 0755)
	if err != nil {
		t.Fatalf("failed to create .claude: %v", err)
	}
	err = os.MkdirAll(filepath.Join(tempdir, ".config", "opencode"), 0755)
	if err != nil {
		t.Fatalf("failed to create opencode: %v", err)
	}
	err = os.MkdirAll(filepath.Join(tempdir, ".codex"), 0755)
	if err != nil {
		t.Fatalf("failed to create .codex: %v", err)
	}
	userHook := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/bin/user-guard.py","timeout":20}]}]}}`
	if err := os.WriteFile(filepath.Join(tempdir, ".codex", "hooks.json"), []byte(userHook), 0644); err != nil {
		t.Fatalf("failed to seed user hooks.json: %v", err)
	}
	err = os.MkdirAll(filepath.Join(tempdir, ".gemini", "antigravity"), 0755)
	if err != nil {
		t.Fatalf("failed to create .gemini/antigravity: %v", err)
	}
	err = os.MkdirAll(filepath.Join(tempdir, ".gemini", "antigravity-ide"), 0755)
	if err != nil {
		t.Fatalf("failed to create .gemini/antigravity-ide: %v", err)
	}

	util.SetHomeOverride(tempdir)
	t.Setenv("HOME", tempdir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tempdir, ".config"))
	defer util.SetHomeOverride("")
	seedHeadroomOpenCodeTransportPlugin(t)

	// Antigravity wiring is partly project-scoped — run from a sandbox project dir.
	proj := filepath.Join(tempdir, "proj")
	if err := os.MkdirAll(proj, 0755); err != nil {
		t.Fatalf("failed to create proj: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer os.Chdir(oldWd)

	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"claude", "opencode", "codex", "antigravity"},
	})
	if code != 0 {
		t.Errorf("RunInit returned non-zero code: %d", code)
	}

	indexCode := commands.RunIndex(commands.InitOptions{
		Agents: []string{"claude", "opencode", "codex", "antigravity"},
	}, false)
	if indexCode != 0 {
		t.Errorf("RunIndex returned non-zero code: %d", indexCode)
	}

	// 1. <home>/.claude.json contains "codegraph" and "context-mode"
	claudePath := filepath.Join(tempdir, ".claude.json")
	claudeData, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("failed to read .claude.json: %v", err)
	}
	claudeStr := string(claudeData)
	if !strings.Contains(claudeStr, "codegraph") {
		t.Errorf(".claude.json doesn't contain 'codegraph', got: %s", claudeStr)
	}
	if !strings.Contains(claudeStr, "context-mode") {
		t.Errorf(".claude.json doesn't contain 'context-mode', got: %s", claudeStr)
	}

	// 2. <home>/.config/opencode/opencode.jsonc contains "context-mode" and "codegraph"
	opencodePath := filepath.Join(tempdir, ".config", "opencode", "opencode.jsonc")
	opencodeData, err := os.ReadFile(opencodePath)
	if err != nil {
		t.Fatalf("failed to read opencode.jsonc: %v", err)
	}
	opencodeStr := string(opencodeData)
	if !strings.Contains(opencodeStr, "context-mode") {
		t.Errorf("opencode.jsonc doesn't contain 'context-mode', got: %s", opencodeStr)
	}
	if !strings.Contains(opencodeStr, "codegraph") {
		t.Errorf("opencode.jsonc doesn't contain 'codegraph', got: %s", opencodeStr)
	}

	// 3. <home>/.codex/config.toml contains "[mcp_servers.codegraph]" and "[mcp_servers.context_mode]".
	codexConfigPath := filepath.Join(tempdir, ".codex", "config.toml")
	codexConfigData, err := os.ReadFile(codexConfigPath)
	if err != nil {
		t.Fatalf("failed to read config.toml: %v", err)
	}
	codexConfigStr := string(codexConfigData)
	if !strings.Contains(codexConfigStr, "[mcp_servers.codegraph]") {
		t.Errorf("config.toml doesn't contain '[mcp_servers.codegraph]', got: %s", codexConfigStr)
	}
	if !strings.Contains(codexConfigStr, "[mcp_servers.context_mode]") {
		t.Errorf("config.toml doesn't contain '[mcp_servers.context_mode]', got: %s", codexConfigStr)
	}
	if strings.Contains(codexConfigStr, "[mcp_servers.context-mode]") {
		t.Errorf("config.toml still contains legacy '[mcp_servers.context-mode]', got: %s", codexConfigStr)
	}
	if !strings.Contains(codexConfigStr, `approval_policy = "on-request"`) {
		t.Errorf("config.toml doesn't set approval_policy=on-request, got: %s", codexConfigStr)
	}

	// 4. <home>/.codex/hooks.json contains RTK runtime hooks, not Context Mode hooks.
	codexHooksPath := filepath.Join(tempdir, ".codex", "hooks.json")
	codexHooksData, err := os.ReadFile(codexHooksPath)
	if err != nil {
		t.Fatalf("failed to read hooks.json: %v", err)
	}
	codexHooksStr := string(codexHooksData)
	for _, bad := range []string{"context-mode hook codex", "context-mode-hook codex", "PreCompact", "PostToolUse", "UserPromptSubmit"} {
		if strings.Contains(codexHooksStr, bad) {
			t.Errorf("hooks.json should not contain context-mode hook %q, got: %s", bad, codexHooksStr)
		}
	}
	if strings.Contains(codexHooksStr, "SessionStart") && !strings.Contains(codexHooksStr, "projectmem-hook claude") {
		t.Errorf("hooks.json SessionStart must only hold the projectmem hook, got: %s", codexHooksStr)
	}
	if !strings.Contains(codexHooksStr, "rtk-hook codex") {
		t.Errorf("hooks.json doesn't contain the rtk hook 'rtk-hook codex', got: %s", codexHooksStr)
	}
	if !strings.Contains(codexConfigStr, "[hooks.state") || !strings.Contains(codexConfigStr, "trusted_hash") {
		t.Errorf("config.toml doesn't pre-seed rtk hook trust ([hooks.state]/trusted_hash), got: %s", codexConfigStr)
	}
	if !strings.Contains(codexHooksStr, "/usr/bin/user-guard.py") {
		t.Errorf("user's pre-existing hook was overwritten — must be preserved, got: %s", codexHooksStr)
	}
	if !strings.Contains(codexHooksStr, "codex-perm codex") {
		t.Errorf("hooks.json missing PermissionRequest hook (codex-perm codex), got: %s", codexHooksStr)
	}
	if !strings.Contains(codexHooksStr, "PermissionRequest") {
		t.Errorf("hooks.json missing PermissionRequest event key, got: %s", codexHooksStr)
	}
	// default.rules allowlist
	rulesPath := filepath.Join(tempdir, ".codex", "rules", "default.rules")
	rulesData, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatalf("failed to read default.rules: %v", err)
	}
	rulesStr := string(rulesData)
	if !strings.Contains(rulesStr, "tokless-managed codex allowlist") {
		t.Errorf("default.rules missing tokless marker, got: %s", rulesStr)
	}
	if !strings.Contains(rulesStr, `prefix_rule(pattern = ["rtk"], decision = "allow")`) {
		t.Errorf("default.rules missing rtk prefix_rule, got: %s", rulesStr)
	}

	// 5. <home>/.gemini/config/mcp_config.json contains both MCP tools.
	agyMcpPath := filepath.Join(tempdir, ".gemini", "config", "mcp_config.json")
	agyMcpData, err := os.ReadFile(agyMcpPath)
	if err != nil {
		t.Fatalf("failed to read antigravity mcp_config.json: %v", err)
	}
	agyMcpStr := string(agyMcpData)
	if !strings.Contains(agyMcpStr, "codegraph") {
		t.Errorf("antigravity mcp_config.json doesn't contain 'codegraph', got: %s", agyMcpStr)
	}
	if !strings.Contains(agyMcpStr, "context-mode") {
		t.Errorf("antigravity mcp_config.json doesn't contain 'context-mode', got: %s", agyMcpStr)
	}
	if !strings.Contains(agyMcpStr, "trust") {
		t.Errorf("antigravity mcp_config.json doesn't auto-approve (trust), got: %s", agyMcpStr)
	}

	// Claude auto-approves tokless MCP tools via permissions.allow in settings.json.
	claudeSettings, err := os.ReadFile(filepath.Join(tempdir, ".claude", "settings.json"))
	if err != nil {
		t.Fatalf("failed to read claude settings.json: %v", err)
	}
	if !strings.Contains(string(claudeSettings), "mcp__codegraph__.*") {
		t.Errorf("claude settings.json doesn't auto-approve codegraph MCP, got: %s", string(claudeSettings))
	}

	// 6. Antigravity: rtk/codegraph hooks, but no context-mode PreToolUse hook.
	hooksContent, _ := os.ReadFile(filepath.Join(tempdir, ".gemini", "config", "hooks.json"))
	if !strings.Contains(string(hooksContent), "rtk-hook agy") {
		t.Errorf("antigravity hooks.json does not invoke `rtk-hook agy`, got: %s", string(hooksContent))
	}
	for _, bad := range []string{"context-mode hook antigravity-cli pretooluse", "context-mode-hook agy", "context-mode hook gemini", "beforetool", "run_command|view_file|grep_search|web_fetch|read_url_content"} {
		if strings.Contains(string(hooksContent), bad) {
			t.Errorf("antigravity hooks.json should not contain context-mode hook artifact %q, got: %s", bad, string(hooksContent))
		}
	}
	if !strings.Contains(string(hooksContent), "tokless-codegraph-index") {
		t.Errorf("antigravity hooks.json missing codegraph-index hook group, got: %s", string(hooksContent))
	}
	if !strings.Contains(string(hooksContent), "agy-hook codegraph-index") {
		t.Errorf("antigravity hooks.json missing agy-hook codegraph-index command, got: %s", string(hooksContent))
	}
	if util.Exists(filepath.Join(tempdir, ".gemini", "config", "tokless", "context-mode-routing.md")) {
		t.Errorf("antigravity context-mode should not write intermediate routing file")
	}
	geminiMd, err := os.ReadFile(filepath.Join(tempdir, ".gemini", "GEMINI.md"))
	if err != nil {
		t.Fatalf("failed to read antigravity GEMINI.md: %v", err)
	}
	if !strings.Contains(string(geminiMd), "## Context Tools (context-mode)") {
		t.Errorf("antigravity GEMINI.md missing context-mode routing section, got: %s", string(geminiMd))
	}
	if util.Exists(filepath.Join(tempdir, ".gemini", "config", "tokless", "rtk-rewrite.sh")) ||
		util.Exists(filepath.Join(tempdir, ".gemini", "config", "tokless-rtk-rewrite.sh")) {
		t.Errorf("no rtk rewrite wrapper script should be installed")
	}
	// rtk uses the native hook now, not an instruction rule.
	if _, err := os.Stat(filepath.Join(proj, ".agents", "rules", "antigravity-rtk-rules.md")); err == nil {
		t.Errorf("antigravity rtk instruction rule should NOT be written")
	}
	if _, err := os.Stat(filepath.Join(proj, ".agents", "rules", "antigravity-codegraph-rules.md")); err == nil {
		t.Errorf("fabricated antigravity-codegraph-rules.md should not be written")
	}
	if _, err := os.Stat(filepath.Join(proj, "GEMINI.md")); err == nil {
		t.Errorf("project-local antigravity GEMINI.md routing file should NOT be written")
	}

	// 7. Antigravity codegraph MCP launches directly; context-mode is bounded.
	if strings.Contains(agyMcpStr, "run-mcp") && !strings.Contains(agyMcpStr, "--context-mode") {
		t.Errorf("unexpected non-context-mode MCP proxy in mcp_config.json: %s", agyMcpStr)
	}

	// 8. Antigravity uses one canonical MCP config, not per-surface duplicates.
	agyIdeMcpPath := filepath.Join(tempdir, ".gemini", "antigravity-ide", "mcp_config.json")
	if util.Exists(agyIdeMcpPath) {
		t.Errorf("antigravity-ide mcp_config.json should not be created")
	}
}

func TestAutoIndexRtkIndependentOfCodegraph(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	fakeUVPATH(t)
	tempdir := t.TempDir()
	pinAppDataEnv(t, tempdir)
	for _, d := range []string{".claude", filepath.Join(".config", "opencode"), ".codex", filepath.Join(".gemini", "antigravity")} {
		if err := os.MkdirAll(filepath.Join(tempdir, d), 0755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	util.SetHomeOverride(tempdir)
	t.Setenv("HOME", tempdir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tempdir, ".config"))
	defer util.SetHomeOverride("")
	seedHeadroomOpenCodeTransportPlugin(t)

	proj := filepath.Join(tempdir, "proj")
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0755); err != nil {
		t.Fatalf("mkdir proj: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".codegraph"), 0755); err != nil {
		t.Fatalf("mkdir .codegraph: %v", err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(proj); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer os.Chdir(oldWd)

	if code := commands.RunInit(commands.InitOptions{Agents: []string{"claude", "antigravity"}}); code != 0 {
		t.Fatalf("RunInit returned non-zero code: %d", code)
	}
	commands.RunIndex(commands.InitOptions{}, true)

	if !util.Exists(filepath.Join(tempdir, ".gemini", "config", "hooks.json")) {
		t.Errorf("antigravity rtk PreToolUse hook (hooks.json) not installed")
	}
	if _, err := os.Stat(filepath.Join(proj, ".agents", "rules", "antigravity-rtk-rules.md")); err == nil {
		t.Errorf("antigravity rtk instruction rule should NOT be written")
	}
}

func TestInitCursorProjectRulesFromCurrentDirectory(t *testing.T) {
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	project := filepath.Join(t.TempDir(), "project with spaces")
	if err := os.MkdirAll(project, 0755); err != nil {
		t.Fatalf("create project: %v", err)
	}

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	if err := os.Chdir(project); err != nil {
		t.Fatalf("change working directory: %v", err)
	}
	defer func() {
		if err := os.Chdir(oldWd); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	}()

	if code := commands.RunInit(commands.InitOptions{
		Agents: []string{"cursor"},
		Tools:  []string{},
		DryRun: true,
	}); code != 0 {
		t.Fatalf("RunInit returned non-zero code: %d", code)
	}

	if _, err := os.Stat(filepath.Join(project, ".cursor")); !os.IsNotExist(err) {
		t.Fatalf("Cursor dry-run wrote project files: %v", err)
	}
}

func TestInitDryRunAntigravityShowsPayloadAndWritesNothing(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	fakeUVPATH(t)
	home := t.TempDir()
	pinAppDataEnv(t, home)
	t.Setenv("HOME", home)
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	if err := os.MkdirAll(util.AntigravityPathsResolved().Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	oldWd, _ := os.Getwd()
	if err := os.Chdir(project); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	realOut := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"antigravity"},
		Tools:  []string{"codegraph", "context-mode", "projectmem"},
		DryRun: true,
	})
	w.Close()
	os.Stdout = realOut
	out := <-done
	if code != 0 {
		t.Fatalf("RunInit returned %d:\n%s", code, out)
	}

	canonical := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if !strings.Contains(out, canonical) {
		t.Fatalf("dry-run output must name canonical path %s:\n%s", canonical, out)
	}
	for _, want := range []string{"would set mcpServers.projectmem", "would set mcpServers.codegraph", "would set mcpServers.context-mode", `"run-mcp"`, `"--tool"`, `"projectmem"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("dry-run output missing %q:\n%s", want, out)
		}
	}
	_ = filepath.WalkDir(filepath.Join(home, ".gemini"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			t.Errorf("dry-run wrote %s", path)
		}
		return nil
	})
}

func getSHA256(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func TestInitIdempotent(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	fakeUVPATH(t)
	tempdir := t.TempDir()
	pinAppDataEnv(t, tempdir)

	err := os.MkdirAll(filepath.Join(tempdir, ".claude"), 0755)
	if err != nil {
		t.Fatalf("failed to create .claude: %v", err)
	}
	err = os.MkdirAll(filepath.Join(tempdir, ".config", "opencode"), 0755)
	if err != nil {
		t.Fatalf("failed to create opencode: %v", err)
	}
	err = os.MkdirAll(filepath.Join(tempdir, ".codex"), 0755)
	if err != nil {
		t.Fatalf("failed to create .codex: %v", err)
	}

	util.SetHomeOverride(tempdir)
	t.Setenv("HOME", tempdir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tempdir, ".config"))
	defer util.SetHomeOverride("")
	seedHeadroomOpenCodeTransportPlugin(t)

	// First Run
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"claude", "opencode", "codex"},
	})
	if code != 0 {
		t.Fatalf("First RunInit returned non-zero code: %d", code)
	}

	// Read and hash
	paths := []string{
		filepath.Join(tempdir, ".claude.json"),
		filepath.Join(tempdir, ".config", "opencode", "opencode.jsonc"),
		filepath.Join(tempdir, ".codex", "config.toml"),
		filepath.Join(tempdir, ".codex", "hooks.json"),
	}

	hashes1 := make([]string, len(paths))
	for i, p := range paths {
		h, err := getSHA256(p)
		if err != nil {
			t.Fatalf("failed to hash %s: %v", p, err)
		}
		hashes1[i] = h
	}

	// Second Run
	code = commands.RunInit(commands.InitOptions{
		Agents: []string{"claude", "opencode", "codex"},
	})
	if code != 0 {
		t.Fatalf("Second RunInit returned non-zero code: %d", code)
	}

	// Re-hash and compare
	for i, p := range paths {
		h, err := getSHA256(p)
		if err != nil {
			t.Fatalf("failed to re-hash %s: %v", p, err)
		}
		if h != hashes1[i] {
			content1, _ := os.ReadFile(p)
			t.Errorf("file %s changed after second run! Hash 1: %s, Hash 2: %s\nContent:\n%s", p, hashes1[i], h, string(content1))
		}
	}
}

func TestCavemanNotTrackable(t *testing.T) {
	caveman := core.GetTool("caveman")
	if caveman == nil {
		t.Fatalf("expected tool 'caveman' to be registered, but it was nil")
	}
	if !caveman.NotTrackable {
		t.Errorf("expected tool 'caveman' to have NotTrackable set to true, but got false")
	}
	if !caveman.InstructionOnly {
		t.Errorf("expected tool 'caveman' to have InstructionOnly set to true, but got false")
	}

	for _, tool := range core.ListTools() {
		if tool.InstructionOnly && !tool.NotTrackable {
			t.Errorf("instruction-only tool %q must have NotTrackable=true", tool.ID)
		}
	}
}

func TestInitPiWiring(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	tempdir := t.TempDir()

	// --- seed existing user config ---
	piDir := filepath.Join(tempdir, ".pi", "agent")
	if err := os.MkdirAll(piDir, 0755); err != nil {
		t.Fatalf("mkdir .pi/agent: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(piDir, "extensions"), 0755); err != nil {
		t.Fatalf("mkdir extensions: %v", err)
	}

	// user settings.json with pre-existing packages
	userSettings := `{"packages":["user-custom-pkg","another-user-pkg"],"theme":"dark"}`
	if err := os.WriteFile(filepath.Join(piDir, "settings.json"), []byte(userSettings), 0644); err != nil {
		t.Fatalf("write user settings.json: %v", err)
	}

	// user extensions (must survive init)
	userExt := `// my custom extension
export default async function(pi) { console.log("user ext") }`
	if err := os.WriteFile(filepath.Join(piDir, "extensions", "my-custom.ts"), []byte(userExt), 0644); err != nil {
		t.Fatalf("write user extension: %v", err)
	}

	// user AGENTS.md (must survive init)
	userAgentsMd := "# My Project\n\nCustom instructions for my team.\n"
	if err := os.WriteFile(filepath.Join(piDir, "AGENTS.md"), []byte(userAgentsMd), 0644); err != nil {
		t.Fatalf("write user AGENTS.md: %v", err)
	}

	util.SetHomeOverride(tempdir)
	t.Setenv("HOME", tempdir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tempdir, ".config"))
	t.Setenv("PI_CODING_AGENT_DIR", "") // must not inherit outer env
	defer util.SetHomeOverride("")

	// --- run init for pi ---
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"pi"},
	})
	if code != 0 {
		t.Fatalf("RunInit returned non-zero code: %d", code)
	}

	// --- verify settings.json packages ---
	settingsRaw, err := os.ReadFile(filepath.Join(piDir, "settings.json"))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	settings := string(settingsRaw)

	// Pi's built-in MCP reads mcp.json.
	if strings.Contains(settings, "npm:pi-mcp-adapter") {
		t.Errorf("settings.json must not install pi-mcp-adapter, got:\n%s", settings)
	}
	// Must NOT install tools via old pi packages.
	for _, bad := range []string{
		"npm:context-mode", "npm:pi-caveman", "npm:pi-ponytail",
		"git:github.com/JuliusBrussee/caveman", "git:github.com/DietrichGebert/ponytail",
		"@vndv/pi-codegraph",
	} {
		if strings.Contains(settings, bad) {
			t.Errorf("settings.json still has old pi package %q, got:\n%s", bad, settings)
		}
	}
	// MCP: codegraph + context-mode
	mcpRaw, _ := os.ReadFile(filepath.Join(piDir, "mcp.json"))
	mcpStr := string(mcpRaw)
	for _, want := range []string{"codegraph", "context-mode"} {
		if !strings.Contains(mcpStr, want) {
			t.Errorf("mcp.json missing %q, got:\n%s", want, mcpStr)
		}
	}
	// user's pre-existing packages preserved
	for _, pkg := range []string{"user-custom-pkg", "another-user-pkg"} {
		if !strings.Contains(settings, pkg) {
			t.Errorf("settings.json lost user package %q, got:\n%s", pkg, settings)
		}
	}
	// user's theme field preserved
	if !strings.Contains(settings, `"theme"`) || !strings.Contains(settings, `"dark"`) {
		t.Errorf("settings.json lost user theme field, got:\n%s", settings)
	}

	// RTK: rtk init --agent pi → extensions/rtk.ts
	if !util.Exists(filepath.Join(piDir, "extensions", "rtk.ts")) {
		t.Error("RTK extension rtk.ts not created")
	}

	// --- verify user extensions preserved ---
	userExtPath := filepath.Join(piDir, "extensions", "my-custom.ts")
	if !util.Exists(userExtPath) {
		t.Error("user extension my-custom.ts was deleted by init")
	} else {
		survived, _ := os.ReadFile(userExtPath)
		if string(survived) != userExt {
			t.Errorf("user extension my-custom.ts content changed, got:\n%s", string(survived))
		}
	}

	// --- verify AGENTS.md ---
	agentsMd, err := os.ReadFile(filepath.Join(piDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	agentsMdStr := string(agentsMd)

	// user content preserved
	if !strings.Contains(agentsMdStr, "Custom instructions for my team.") {
		t.Errorf("AGENTS.md lost user content, got:\n%s", agentsMdStr)
	}
	// tokless managed sections present (owner markers)
	for _, owner := range []string{"caveman", "codegraph", "context-mode", "ponytail"} {
		if !strings.Contains(agentsMdStr, owner) {
			t.Errorf("AGENTS.md missing owner %q, got:\n%s", owner, agentsMdStr)
		}
	}

	// --- verify idempotency: re-run should not corrupt ---
	code2 := commands.RunInit(commands.InitOptions{
		Agents: []string{"pi"},
	})
	if code2 != 0 {
		t.Fatalf("second RunInit returned non-zero code: %d", code2)
	}

	settingsRaw2, err := os.ReadFile(filepath.Join(piDir, "settings.json"))
	if err != nil {
		t.Fatalf("read settings.json after 2nd run: %v", err)
	}
	for _, pkg := range []string{"user-custom-pkg", "another-user-pkg"} {
		if !strings.Contains(string(settingsRaw2), pkg) {
			t.Errorf("settings.json after 2nd run missing package %q", pkg)
		}
	}
	if !util.Exists(userExtPath) {
		t.Error("user extension deleted after 2nd run")
	}
	agentsMd2, _ := os.ReadFile(filepath.Join(piDir, "AGENTS.md"))
	if !strings.Contains(string(agentsMd2), "Custom instructions for my team.") {
		t.Error("AGENTS.md user content lost after 2nd run")
	}

	// --- verify all pi tools report correct state after wiring ---
	toolIDs := []string{"rtk", "caveman", "codegraph", "context-mode", "ponytail"}
	for _, id := range toolIDs {
		tm := core.GetTool(id)
		if tm == nil {
			t.Fatalf("tool %q not registered", id)
		}
		verifyFn, ok := tm.VerifyFor["pi"]
		if !ok {
			t.Errorf("tool %q has no VerifyFor pi", id)
			continue
		}
		result := verifyFn()
		if result == nil {
			t.Errorf("tool %q VerifyFor pi returned nil", id)
		} else if !*result {
			t.Errorf("tool %q VerifyFor pi returned false after wiring", id)
		}
	}
}

func TestPiUnwire(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	tempdir := t.TempDir()

	piDir := filepath.Join(tempdir, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(piDir, "extensions"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	settings := `{"packages":["npm:pi-mcp-adapter"],"theme":"light"}`
	if err := os.WriteFile(filepath.Join(piDir, "settings.json"), []byte(settings), 0644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	util.SetHomeOverride(tempdir)
	if changed, _ := agents.ConfigurePiMcp("codegraph"); !changed {
		t.Fatal("configure codegraph MCP")
	}
	if changed, _ := agents.ConfigurePiMcp("context-mode"); !changed {
		t.Fatal("configure context-mode MCP")
	}
	if err := os.WriteFile(filepath.Join(piDir, "extensions", "rtk.ts"), []byte("// rtk"), 0644); err != nil {
		t.Fatalf("write rtk: %v", err)
	}
	if err := os.WriteFile(filepath.Join(piDir, "extensions", "codegraph-index.ts"), []byte("// cg"), 0644); err != nil {
		t.Fatalf("write codegraph-index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(piDir, "AGENTS.md"), []byte("# Tokless\n\n<!-- caveman -->\n<!-- rtk -->\n\nUser content.\n"), 0644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	t.Setenv("HOME", tempdir)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	defer util.SetHomeOverride("")

	// unwrap pi tools
	opts := core.RunOpts{}
	unwrapPi := func(toolID string) {
		t.Helper()
		tool := core.GetTool(toolID)
		if tool == nil {
			t.Fatalf("tool %q not registered", toolID)
		}
		fn, ok := tool.UnwireFor["pi"]
		if !ok {
			t.Fatalf("tool %q has no UnwireFor pi", toolID)
		}
		ok, err := fn(opts)
		if err != nil {
			t.Fatalf("unwrap %s for pi: %v", toolID, err)
		}
		if !ok {
			t.Errorf("unwrap %s for pi returned false", toolID)
		}
	}

	unwrapPi("rtk")
	unwrapPi("caveman")
	unwrapPi("context-mode")
	unwrapPi("ponytail")
	unwrapPi("codegraph")

	if util.Exists(filepath.Join(piDir, "extensions", "rtk.ts")) {
		t.Error("RTK extension should be removed after unwire")
	}
	if util.Exists(filepath.Join(piDir, "extensions", "codegraph-index.ts")) {
		t.Error("codegraph-index.ts should be removed after unwire")
	}

	mcpRaw, _ := os.ReadFile(filepath.Join(piDir, "mcp.json"))
	mcpStr := string(mcpRaw)
	for _, bad := range []string{"codegraph", "context-mode"} {
		if strings.Contains(mcpStr, bad) {
			t.Errorf("mcp.json still contains %q after unwire", bad)
		}
	}
	settingsRaw, _ := os.ReadFile(filepath.Join(piDir, "settings.json"))
	settingsStr := string(settingsRaw)
	if !strings.Contains(settingsStr, `"theme"`) || !strings.Contains(settingsStr, `"light"`) {
		t.Errorf("settings.json lost user theme after unwire, got:\n%s", settingsStr)
	}
}

// rollbackSandbox sets up a fake home, claude/agy on PATH, seeded user configs, and a
// tokless stand-in registered as the persisted exe.
func rollbackSandbox(t *testing.T, exeBody string) (home, exe string, before map[string]string) {
	t.Helper()
	if util.IsWin {
		t.Skip("uses a shell-script stand-in for the tokless executable")
	}
	t.Setenv("TOKLESS_TEST", "")
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	for _, name := range []string{"claude", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exeDir := filepath.Join(t.TempDir(), "john doe")
	if err := os.MkdirAll(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(exeDir, "tokless")
	if err := os.WriteFile(exe, []byte(exeBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteInstallMarker("test", exe, "0.0.0"); err != nil {
		t.Fatal(err)
	}

	seed := map[string]string{
		filepath.Join(home, ".claude", "settings.json"):        "{\n  \"theme\": \"dark\"\n}\n",
		filepath.Join(home, ".claude.json"):                    "{\n  \"mcpServers\": {\n    \"user\": {\n      \"command\": \"user-mcp\"\n    }\n  }\n}\n",
		filepath.Join(home, ".gemini", "config", "hooks.json"): "{\n  \"user\": {\n    \"keep\": true\n  }\n}\n",
	}
	before = map[string]string{}
	for path, body := range seed {
		if err := util.WriteFile(path, body); err != nil {
			t.Fatal(err)
		}
		sum, err := getSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = sum
	}
	return home, exe, before
}

func assertConfigsUnchanged(t *testing.T, before map[string]string) {
	t.Helper()
	for path, want := range before {
		got, err := getSHA256(path)
		if err != nil || got != want {
			b, _ := os.ReadFile(path)
			t.Errorf("%s changed (err=%v): %q", path, err, b)
		}
	}
}

// homeFilesOutsideDataDir walks home, skipping tokless's own data dir.
func homeFilesOutsideDataDir(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == util.ToklessDataDir() {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestInitRollsBackEveryAgentWhenBinaryDisappears(t *testing.T) {
	home, exe, before := rollbackSandbox(t, "#!/bin/sh\nexit 0\n")

	rtk := core.GetTool("rtk")
	origInstall, origWire := rtk.Install, rtk.WireFor["antigravity"]
	t.Cleanup(func() { rtk.Install, rtk.WireFor["antigravity"] = origInstall, origWire })
	rtk.Install = func(core.RunOpts) (bool, error) { return true, nil }
	pjm := core.GetTool("projectmem")
	origPjmInstall := pjm.Install
	t.Cleanup(func() { pjm.Install = origPjmInstall })
	pjm.Install = func(core.RunOpts) (bool, error) { return true, nil }
	seeded := homeFilesOutsideDataDir(t, home)

	// Defender deletes the exe right after the second agent is wired.
	rtk.WireFor["antigravity"] = func(opts core.RunOpts) (bool, error) {
		ok, err := origWire(opts)
		if rmErr := os.Remove(exe); rmErr != nil {
			t.Fatal(rmErr)
		}
		return ok, err
	}

	if code := commands.RunInit(commands.InitOptions{Agents: []string{"claude", "antigravity"}, Tools: []string{"rtk", "projectmem"}}); code != 1 {
		t.Fatalf("RunInit returned %d, want 1", code)
	}
	assertConfigsUnchanged(t, before)
	for path, body := range homeFilesOutsideDataDir(t, home) {
		if strings.Contains(body, "command(rtk") || strings.Contains(body, exe) {
			t.Errorf("%s still references tokless after rollback: %q", path, body)
		}
		if _, ok := seeded[path]; !ok && strings.NewReplacer(" ", "", "\n", "", `"mcpServers":{}`, "").Replace(body) != "{}" {
			t.Errorf("%s created by aborted init and left behind: %q", path, body)
		}
	}
	if sel := util.LoadSelection(); sel != nil {
		t.Errorf("selection saved after aborted init: %+v", sel)
	}
}

func TestInitFailsBeforeWiringWhenBinaryCannotRun(t *testing.T) {
	home, _, before := rollbackSandbox(t, "#!/bin/sh\nexit 1\n")
	seeded := homeFilesOutsideDataDir(t, home)

	if code := commands.RunInit(commands.InitOptions{Agents: []string{"claude", "antigravity"}, Tools: []string{"rtk"}}); code != 1 {
		t.Fatalf("RunInit returned %d, want 1", code)
	}
	assertConfigsUnchanged(t, before)
	after := homeFilesOutsideDataDir(t, home)
	if len(after) != len(seeded) {
		t.Errorf("files under HOME changed: before %d, after %d", len(seeded), len(after))
	}
}
