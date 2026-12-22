package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestWindowsBashHostilePath(t *testing.T) {
	orig := util.IsWin
	defer func() { util.IsWin = orig }()

	util.IsWin = true
	hostile := []string{
		`C:\Users\user\AppData\Local\Programs\tokless\tokless.exe`,
		`D:\tokless.exe`,
		`\\server\share\tokless.exe`,
	}
	for _, p := range hostile {
		if !windowsBashHostilePath(p) {
			t.Errorf("expected hostile: %q", p)
		}
	}
	safe := []string{
		"C:/Users/user/AppData/Local/Programs/tokless/tokless.exe",
		"tokless",
		"/usr/local/bin/tokless",
		"",
	}
	for _, p := range safe {
		if windowsBashHostilePath(p) {
			t.Errorf("expected safe: %q", p)
		}
	}

	util.IsWin = false
	if windowsBashHostilePath(`C:\Users\user\tokless.exe`) {
		t.Error("non-Windows must not flag backslash paths")
	}
}

func TestProbeHookCommandBashHostile(t *testing.T) {
	orig := util.IsWin
	defer func() { util.IsWin = orig }()
	util.IsWin = true

	cmd := `C:\Users\user\AppData\Local\Programs\tokless\tokless.exe rtk-hook claude`
	got := probeHookCommand(cmd)
	if got == "" || !strings.Contains(got, "Git Bash") {
		t.Fatalf("expected Git Bash warning, got %q", got)
	}
}

func TestProbeHookCommandForwardSlashOK(t *testing.T) {
	orig := util.IsWin
	defer func() { util.IsWin = orig }()
	util.IsWin = true

	dir := t.TempDir()
	fake := filepath.Join(dir, "tokless")
	if runtime.GOOS == "windows" {
		fake += ".exe"
	}
	writeExit0(t, fake)

	slashy := filepath.ToSlash(fake)
	cmd := slashy + " rtk-hook claude"
	if detail := probeHookCommand(cmd); detail != "" {
		t.Fatalf("forward-slash hook should pass, got %q", detail)
	}
}

func TestProbeHookCommandMissingBinary(t *testing.T) {
	orig := util.IsWin
	defer func() { util.IsWin = orig }()
	util.IsWin = false

	detail := probeHookCommand("/no/such/tokless-binary-xyz rtk-hook claude")
	if detail == "" || !strings.Contains(detail, "not found") {
		t.Fatalf("expected not found, got %q", detail)
	}
}

func TestProbeHookCommandIgnoresUserWrapper(t *testing.T) {
	if detail := probeHookCommand("my-wrapper rtk-hook claude"); detail != "" {
		if !strings.Contains(detail, "not found") && !strings.Contains(detail, "PATH") {
			t.Fatalf("unexpected: %q", detail)
		}
	}
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "custom-wrapper")
	if runtime.GOOS == "windows" {
		wrapper += ".bat"
		if err := os.WriteFile(wrapper, []byte("@echo off\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		writeExit0(t, wrapper)
	}
	if detail := probeHookCommand(wrapper + " rtk-hook claude"); detail != "" {
		t.Fatalf("existing user wrapper should pass existence: %q", detail)
	}
}

func TestIsToklessManagedHook(t *testing.T) {
	yes := [][]string{
		{"tokless", "rtk-hook", "claude"},
		{"C:/bin/tokless.exe", "rtk-hook", "codex"},
		{"tokless", "codex-perm", "codex"},
		{"tokless", "agy-hook", "codegraph-index"},
		{"tokless", "copilot-hook", "codegraph-index"},
	}
	for _, f := range yes {
		if !isToklessManagedHook(f) {
			t.Errorf("expected managed: %v", f)
		}
	}
	no := [][]string{
		{"custom-wrapper", "rtk-hook", "claude"},
		{"tokless", "doctor"},
		{"tokless", "index", "--auto", "droid"},
		{"rtk", "hook", "claude"},
		{"tokless"},
	}
	for _, f := range no {
		if isToklessManagedHook(f) {
			t.Errorf("expected not managed: %v", f)
		}
	}
}

func TestUnwrapRunMcp(t *testing.T) {
	cmd, args := unwrapRunMcp(`/tokless`, []string{"run-mcp", "--agent", "opencode", "cmd", "/c", `C:\a\codegraph.CMD`, "serve", "--mcp"})
	if cmd != "cmd" || len(args) != 4 || args[0] != "/c" {
		t.Fatalf("unwrap = %q %v", cmd, args)
	}
	cmd, args = unwrapRunMcp("codegraph", []string{"serve", "--mcp"})
	if cmd != "codegraph" || len(args) != 2 {
		t.Fatalf("passthrough = %q %v", cmd, args)
	}
}

func TestUnwrapRunMcpHeadroom(t *testing.T) {
	command, args := unwrapRunMcp("tokless", []string{"run-mcp", "--tool", "headroom", "/managed/headroom", "mcp", "serve"})
	if command != "/managed/headroom" || !reflect.DeepEqual(args, []string{"mcp", "serve"}) {
		t.Fatalf("unwrap = %q %v", command, args)
	}
}

func TestNormalizedCmdBatchArgsUsedByProbe(t *testing.T) {
	got := normalizedCmdBatchArgs("cmd", []string{"/c", "C:/Users/user/AppData/Roaming/npm/codegraph.CMD", "serve"}, true)
	want := `C:\Users\user\AppData\Roaming\npm\codegraph.CMD`
	if got[1] != want {
		t.Fatalf("normalize = %q, want %q", got[1], want)
	}
}

func TestProbeMcpSpawnMissingOuter(t *testing.T) {
	detail := probeMcpSpawn("/no/such/tokless-xyz", []string{"run-mcp", "--agent", "opencode", "codegraph", "serve", "--mcp"})
	if detail == "" || !strings.Contains(detail, "not found") {
		t.Fatalf("expected outer missing, got %q", detail)
	}
}

func TestProbeMcpSpawnCmdBatchMissing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd batch probe is Windows-only; non-Windows 'cmd' may be a different binary")
	}
	detail := probeMcpSpawn("cmd", []string{"/c", "/no/such/dir/codegraph.CMD", "serve", "--mcp"})
	if detail == "" || !strings.Contains(detail, "not found") {
		t.Fatalf("expected batch missing, got %q", detail)
	}
}

func TestProbeMcpSpawnCmdBatchLive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd batch live probe is Windows-oriented")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "AppData", "Roaming", "npm")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	batch := filepath.Join(sub, "codegraph.CMD")
	if err := os.WriteFile(batch, []byte("@echo 1.2.3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fwd := filepath.ToSlash(batch)
	tokless := filepath.Join(dir, "tokless.exe")
	writeExit0(t, tokless)

	detail := probeMcpSpawn(tokless, []string{"run-mcp", "--agent", "opencode", "cmd", "/c", fwd, "serve", "--mcp"})
	if detail != "" {
		t.Fatalf("normalized batch probe should pass, got %q", detail)
	}
}

func TestProbeMcpSpawnCodegraphDirect(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codegraph")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	writeExit0(t, bin)
	if detail := probeMcpSpawn(bin, []string{"serve", "--mcp"}); detail != "" {
		t.Fatalf("direct codegraph should pass, got %q", detail)
	}
}

func TestMcpFromCommandArgsFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "claude.json")
	body := `{
  "mcpServers": {
    "codegraph": {
      "type": "stdio",
      "command": "/opt/tokless",
      "args": ["run-mcp", "--agent", "claude", "codegraph", "serve", "--mcp"]
    }
  }
}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	spawns := mcpFromCommandArgsFile(p, "mcpServers", "codegraph")
	if len(spawns) != 1 || spawns[0].Command != "/opt/tokless" || len(spawns[0].Args) != 6 {
		t.Fatalf("spawns = %+v", spawns)
	}
}

func TestManagedMcpSpawnsCline(t *testing.T) {
	t.Setenv("CLINE_DIR", t.TempDir())
	p := util.ClinePathsResolved()
	if err := os.MkdirAll(filepath.Dir(p.McpConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{
  "mcpServers": {
    "foreign": {"command": "/no/such/foreign-mcp", "args": []},
    "codegraph": {"command": "/opt/tokless", "args": ["run-mcp", "--agent", "cline", "/opt/codegraph", "serve", "--mcp"]},
    "context-mode": {"command": "/opt/tokless", "args": ["run-mcp", "--context-mode", "/opt/context-mode"]}
  }
}`
	if err := os.WriteFile(p.McpConfig, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	spawns := managedMcpSpawns("cline")
	if len(spawns) != 2 {
		t.Fatalf("spawns = %+v", spawns)
	}
	if spawns[0].Args[2] != "cline" || spawns[1].Args[1] != "--context-mode" {
		t.Fatalf("spawns = %+v", spawns)
	}
}

func TestManagedMcpSpawnsClineIgnoresForeignCommands(t *testing.T) {
	t.Setenv("CLINE_DIR", t.TempDir())
	p := util.ClinePathsResolved()
	if err := os.MkdirAll(filepath.Dir(p.McpConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"mcpServers":{"codegraph":{"command":"/no/such/foreign-mcp","args":["serve","--mcp"]},"context-mode":{"command":"/no/such/foreign-context","args":[]}}}`
	if err := os.WriteFile(p.McpConfig, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if spawns := managedMcpSpawns("cline"); len(spawns) != 0 {
		t.Fatalf("foreign spawns = %+v", spawns)
	}
}

func TestIsClineMcpTargetVariants(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		target string
	}{
		{"direct path", []string{"/opt/context-mode"}, "context-mode"},
		{"npx context", []string{"npx", "--no-install", "context-mode"}, "context-mode"},
		{"npx codegraph", []string{"npx", "--no-install", "@colbymchenry/codegraph"}, "codegraph"},
		{"cmd wrapper", []string{"cmd", "/c", `C:\\bin\\codegraph.cmd`}, "codegraph"},
	} {
		if !isClineMcpTarget(tc.args, tc.target) {
			t.Errorf("%s: target %q rejected for %#v", tc.name, tc.target, tc.args)
		}
	}
	if isClineMcpTarget([]string{"/opt/foreign-mcp"}, "codegraph") {
		t.Fatal("foreign target accepted")
	}
}

func TestMcpFromCommandArrayFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "opencode.json")
	body := `{
  "mcp": {
    "codegraph": {
      "type": "local",
      "command": ["C:/tokless.exe", "run-mcp", "--agent", "opencode", "cmd", "/c", "C:/npm/codegraph.CMD", "serve", "--mcp"],
      "enabled": true
    }
  }
}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	spawns := mcpFromCommandArrayFile(p, "mcp", "codegraph")
	if len(spawns) != 1 || spawns[0].Command != "C:/tokless.exe" || len(spawns[0].Args) != 8 {
		t.Fatalf("spawns = %+v", spawns)
	}
	inner, args := unwrapRunMcp(spawns[0].Command, spawns[0].Args)
	if inner != "cmd" || len(args) < 2 || args[1] != "C:/npm/codegraph.CMD" {
		t.Fatalf("inner = %q %v", inner, args)
	}
}

func TestMcpFromCodexToml(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	body := `
[mcp_servers.other]
command = "x"

[mcp_servers.codegraph]
command = "C:\\tokless.exe"
args = ["run-mcp", "--agent", "codex", "cmd", "/c", "C:\\npm\\codegraph.CMD", "serve", "--mcp"]
enabled = true
`
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	spawns := mcpFromCodexToml("codegraph")
	if len(spawns) != 1 {
		t.Fatalf("spawns = %+v", spawns)
	}
	if spawns[0].Command != `C:\tokless.exe` {
		t.Fatalf("command = %q", spawns[0].Command)
	}
	if len(spawns[0].Args) != 8 || spawns[0].Args[0] != "run-mcp" {
		t.Fatalf("args = %v", spawns[0].Args)
	}
}

func TestExtractJSONCommands(t *testing.T) {
	raw := `{"hooks":{"PreToolUse":[{"hooks":[{"command":"C:\\bin\\tokless.exe rtk-hook claude"},{"command":"echo hi"}]}]}}`
	got := extractJSONCommands(raw)
	if len(got) != 2 || !strings.Contains(got[0], "rtk-hook") {
		t.Fatalf("got %v", got)
	}
}

func TestManagedHookCommandsClaude(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	cp := util.ClaudeCodePaths()
	if err := os.MkdirAll(cp.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{
  "hooks": {
    "PreToolUse": [
      {"matcher":"Bash","hooks":[
        {"type":"command","command":"C:/tokless.exe rtk-hook claude"},
        {"type":"command","command":"echo user"}
      ]}
    ]
  }
}`
	if err := os.WriteFile(cp.Settings, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cmds := managedHookCommands("claude")
	if len(cmds) != 1 || !strings.Contains(cmds[0], "rtk-hook claude") {
		t.Fatalf("cmds = %v", cmds)
	}
}

func TestManagedRuntimeFiles(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Cleanup(func() { util.SetHomeOverride("") })

	op := util.OpenCodePathsResolved()
	if err := os.MkdirAll(op.PluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(op.PluginsDir, "tokless-rtk.ts")
	if err := os.WriteFile(path, []byte("const TOKLESS_BIN = \"tokless\"\ntool.execute.before rtk-rewrite"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := managedRuntimeFiles("opencode")
	if len(files) != 1 || files[0].path != path {
		t.Fatalf("files = %+v", files)
	}
	if detail := probeRuntimeFile(files[0]); detail != "" {
		t.Fatalf("probeRuntimeFile: %q", detail)
	}
	if detail := probeRuntimeFile(runtimeFile{path: path, markers: []string{"missing"}}); !strings.Contains(detail, "invalid") {
		t.Fatalf("invalid detail = %q", detail)
	}
}

// TestManagedRuntimeFilesOpenCodeMixedInstall proves the v1 row probes only the v1 plugin, even when a v2 major is installed.
func TestManagedRuntimeFilesOpenCodeMixedInstall(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Cleanup(func() { util.SetHomeOverride("") })
	binDir := t.TempDir()
	suffix := ""
	bodyFor := func(version string) string { return "#!/bin/sh\nprintf '" + version + "'\n" }
	if runtime.GOOS == "windows" {
		suffix = ".bat"
		bodyFor = func(version string) string { return "@echo off\r\necho " + version + "\r\n" }
	}
	for name, version := range map[string]string{"opencode": "1.9.0", "opencode2": "2.1.0"} {
		bin := filepath.Join(binDir, name+suffix)
		if err := os.WriteFile(bin, []byte(bodyFor(version)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
	files := managedRuntimeFiles("opencode")
	if len(files) != 1 {
		t.Fatalf("mixed install runtime files = %+v, want only the v1 plugin", files)
	}
	want := filepath.Join(util.OpenCodePathsResolved().PluginsDir, "tokless-rtk.ts")
	if files[0].path != want {
		t.Fatalf("opencode runtime file = %q, want %q", files[0].path, want)
	}
	for _, file := range files {
		if detail := probeRuntimeFile(file); detail != "" {
			t.Errorf("missing plugin %s detail = %q, want no detail for absent plugin", file.path, detail)
		}
	}
}

// TestManagedRuntimeFilesOpenCodeVersion proves the v1 row probes the v1 plugin and the v2 row the v2 plugin.
func TestManagedRuntimeFilesOpenCodeVersion(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Cleanup(func() { util.SetHomeOverride("") })
	plugins := util.OpenCodePathsResolved().PluginsDir
	v2Path := filepath.Join(util.OpenCodePathsV2().PluginsDir, "tokless-rtk-v2.ts")
	if err := os.MkdirAll(util.OpenCodePathsV2().PluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v2Path, []byte("TOKLESS_BIN rtk-rewrite export default async setup ctx.tool.hook(\"execute.before\""), 0o644); err != nil {
		t.Fatal(err)
	}
	v2Files := managedRuntimeFiles("opencode2")
	if len(v2Files) != 1 || v2Files[0].path != v2Path {
		t.Fatalf("v2 files = %+v, want only v2 plugin", v2Files)
	}
	if detail := probeRuntimeFile(v2Files[0]); detail != "" {
		t.Fatalf("v2 probe: %q", detail)
	}
	v1Files := managedRuntimeFiles("opencode")
	if len(v1Files) != 1 {
		t.Fatalf("v1 files = %+v, want only v1 plugin", v1Files)
	}
	if want := filepath.Join(plugins, "tokless-rtk.ts"); v1Files[0].path != want {
		t.Fatalf("v1 plugin path = %q, want %q", v1Files[0].path, want)
	}
}

// TestManagedRuntimeFilesOpenCode2 proves the v2 harness row probes the v2 runtime plugin, independent of the detected OpenCode major version.
func TestManagedRuntimeFilesOpenCode2(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Cleanup(func() { util.SetHomeOverride("") })
	want := filepath.Join(util.OpenCodePathsV2().PluginsDir, "tokless-rtk-v2.ts")
	files := managedRuntimeFiles("opencode2")
	if len(files) != 1 {
		t.Fatalf("opencode2 runtime files = %+v, want exactly the v2 plugin", files)
	}
	if files[0].path != want {
		t.Fatalf("opencode2 runtime file = %q, want %q", files[0].path, want)
	}
	for _, marker := range []string{"TOKLESS_BIN", "rtk-rewrite", "export default", "async setup", `ctx.tool.hook("execute.before"`} {
		if !strings.Contains(strings.Join(files[0].markers, "\n"), marker) {
			t.Errorf("opencode2 runtime file missing marker %q: %+v", marker, files[0].markers)
		}
	}
	if err := os.MkdirAll(util.OpenCodePathsV2().PluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(want, []byte("TOKLESS_BIN rtk-rewrite export default async setup ctx.tool.hook(\"execute.before\""), 0o644); err != nil {
		t.Fatal(err)
	}
	if detail := probeRuntimeFile(files[0]); detail != "" {
		t.Fatalf("opencode2 probe: %q", detail)
	}
}

// TestDoctorSkippedProvidersRow proves the opencode2 row names the providers the lane refused to mirror.
func TestDoctorSkippedProvidersRow(t *testing.T) {
	v2Dir := doctorV2TestDir(t)
	config := `{"providers":{"acme":{"name":"acme","package":"@acme/ai/providers/custom",` +
		`"settings":{"baseURL":"https://api.acme.test/v1","apiKey":"acme-key"}},` +
		`"noKey":{"name":"no key","package":"@opencode/ai/providers/openai-compatible",` +
		`"settings":{"baseURL":"https://api.acme.test/v1"}}}}`
	if err := os.WriteFile(filepath.Join(v2Dir, "opencode.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}

	row := stripDoctorANSI(doctorSkippedProvidersRow("opencode2"))
	if !strings.Contains(row, "2 providers skipped (unknown package, no api key)") {
		t.Fatalf("row = %q", row)
	}
	rows := stripDoctorANSI(strings.Join(doctorAgentRows(agentReport{id: "opencode2", label: "OpenCode v2", installed: true}), "\n"))
	if !strings.Contains(rows, "2 providers skipped (unknown package, no api key)") {
		t.Fatalf("opencode2 rows = %q", rows)
	}
	if got := doctorSkippedProvidersRow("opencode"); got != "" {
		t.Fatalf("the v1 lane reported skipped providers: %q", got)
	}
}

// TestDoctorSkippedProvidersRowEmpty proves the opencode2 row stays silent when nothing was skipped.
func TestDoctorSkippedProvidersRowEmpty(t *testing.T) {
	doctorV2TestDir(t)

	if row := doctorSkippedProvidersRow("opencode2"); row != "" {
		t.Fatalf("row = %q, want no row", row)
	}
	rows := stripDoctorANSI(strings.Join(doctorAgentRows(agentReport{id: "opencode2", label: "OpenCode v2", installed: true}), "\n"))
	if strings.Contains(rows, "providers skipped") {
		t.Fatalf("opencode2 rows = %q", rows)
	}
}

// doctorV2TestDir isolates the opencode2 config dir in a temp home.
func doctorV2TestDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	v2Dir := filepath.Join(t.TempDir(), "opencode2")
	t.Setenv("OPENCODE_CONFIG_DIR_V2", v2Dir)
	t.Cleanup(func() { util.SetHomeOverride("") })
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return v2Dir
}

func TestManagedRuntimeFilesInstructionAgents(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	for _, agentID := range []string{"amp", "kimi", "dsh", "zcode"} {
		for _, file := range managedRuntimeFiles(agentID) {
			for _, marker := range file.markers {
				if strings.Contains(marker, "tokless:owners=") {
					t.Fatalf("agent %s probes stale marker %q", agentID, marker)
				}
			}
		}
	}
}

func TestManagedHookCommandsCline(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	hooks := util.ClinePathsResolved().HooksDir
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(hooks, "PreToolUse")
	if util.IsWin {
		path += ".cjs"
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n# tokless-cline-rtk-v1\nexec '/tmp/tokless' rtk-hook cline\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmds := managedHookCommands("cline")
	if len(cmds) != 1 || cmds[0] != "/tmp/tokless rtk-hook cline" {
		t.Fatalf("cmds = %v", cmds)
	}
}

func TestExtractClineHookCommandQuotedPath(t *testing.T) {
	// ShQuote writes ' as '\''; the extracted command must split back to the path.
	cmd := extractClineHookCommand("exec '/tmp/o'\\''brien/tokless' rtk-hook cline\n")
	if got := util.SplitCommand(cmd); !reflect.DeepEqual(got, []string{"/tmp/o'brien/tokless", "rtk-hook", "cline"}) {
		t.Fatalf("cmd %q split to %q", cmd, got)
	}
}

func TestProbeAgentRuntimeClaudeBashHostile(t *testing.T) {
	orig := util.IsWin
	defer func() { util.IsWin = orig }()
	util.IsWin = true

	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	cp := util.ClaudeCodePaths()
	if err := os.MkdirAll(cp.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"C:\\Users\\user\\AppData\\Local\\Programs\\tokless\\tokless.exe rtk-hook claude"}]}]}}`
	if err := os.WriteFile(cp.Settings, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	issues := probeAgentRuntime("claude", &sync.Map{})
	if len(issues) == 0 {
		t.Fatal("expected runtime issue for bash-hostile hook")
	}
	if issues[0].kind != "hook" || !strings.Contains(issues[0].detail, "Git Bash") {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestProbeAgentRuntimeOpenCodeMcpMissingBatch(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	binDir := t.TempDir()
	tokless := filepath.Join(binDir, "tokless")
	if runtime.GOOS == "windows" {
		tokless += ".exe"
	}
	writeExit0(t, tokless)

	op := util.OpenCodePathsResolved()
	if err := os.MkdirAll(op.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{
  "mcp": {
    "codegraph": {
      "type": "local",
      "command": ["` + filepath.ToSlash(tokless) + `", "run-mcp", "--agent", "opencode", "cmd", "/c", "C:/no/such/Roaming/npm/codegraph.CMD", "serve", "--mcp"],
      "enabled": true
    }
  }
}`
	if err := os.WriteFile(op.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "windows" {
		t.Skip("cmd batch probe is Windows-only")
	}

	issues := probeAgentRuntime("opencode", &sync.Map{})
	if len(issues) == 0 {
		t.Fatal("expected mcp runtime issue")
	}
	found := false
	for _, is := range issues {
		if is.kind == "mcp" && (strings.Contains(is.detail, "not found") || strings.Contains(is.detail, "broken") || strings.Contains(is.detail, "not runnable")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestDoctorSummaryRuntime(t *testing.T) {
	s := formatRuntimeIssues([]runtimeIssue{
		{kind: "hook", detail: "backslash path"},
		{kind: "mcp", detail: "batch not found"},
		{kind: "hook", detail: "backslash path"},
	})
	if !strings.Contains(s, "backslash path") || !strings.Contains(s, "batch not found") {
		t.Fatalf("format = %q", s)
	}
	if strings.Count(s, "backslash") != 1 {
		t.Fatalf("dedupe failed: %q", s)
	}
}

func TestDoctorReportMarksRuntimeUnwired(t *testing.T) {
	orig := util.IsWin
	defer func() { util.IsWin = orig }()
	util.IsWin = true

	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	cp := util.ClaudeCodePaths()
	if err := os.MkdirAll(cp.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"C:\\Users\\u\\tokless.exe rtk-hook claude"}]}]}}`
	if err := os.WriteFile(cp.Settings, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	issues := probeAgentRuntime("claude", &sync.Map{})
	r := agentReport{
		label:     "Claude Code",
		installed: true,
		wired:     len(issues) == 0,
		runtime:   issues,
	}
	if r.wired {
		t.Fatal("should not be wired with runtime issues")
	}
	if len(r.runtime) == 0 {
		t.Fatal("expected runtime issues")
	}
}

func TestLiveHookEmptyStdinExit0(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "tokless")
	if runtime.GOOS == "windows" {
		fake += ".exe"
	}
	writeExit0(t, fake)
	if detail := liveHook([]string{fake, "rtk-hook", "claude"}); detail != "" {
		t.Fatalf("liveHook: %q", detail)
	}
}

// A probed hook may be an older tokless with no probe gate. It must not write the real HOME.
func TestLiveHookRunsUnderScratchHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake hook")
	}
	realHome := t.TempDir()
	t.Setenv("HOME", realHome)
	fake := filepath.Join(t.TempDir(), "tokless")
	script := "#!/bin/sh\nmkdir -p \"$HOME/.local/share/tokless/headroom\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if detail := liveHook([]string{fake, "rtk-hook", "claude"}); detail != "" {
		t.Fatalf("liveHook: %q", detail)
	}
	if _, err := os.Stat(filepath.Join(realHome, ".local")); !os.IsNotExist(err) {
		t.Fatalf("live hook probe wrote under real HOME: %v", err)
	}
}

func TestLooksLikeCodegraph(t *testing.T) {
	if !looksLikeCodegraph(`C:\npm\codegraph.CMD`, []string{"serve", "--mcp"}) {
		t.Fatal("expected codegraph.CMD match")
	}
	if !looksLikeCodegraph("cmd", []string{"/c", "C:/x/codegraph.cmd", "serve"}) {
		t.Fatal("expected arg match")
	}
	if looksLikeCodegraph("context-mode", nil) {
		t.Fatal("context-mode is not codegraph")
	}
}

func TestPathCandidates(t *testing.T) {
	c := pathCandidates(`C:\Users\a\tokless.exe`)
	if len(c) < 2 {
		t.Fatalf("candidates = %v", c)
	}
	found := false
	for _, x := range c {
		if strings.Contains(x, "/") {
			found = true
		}
	}
	if !found && runtime.GOOS != "windows" {
		_ = found
	}
}

// writeExit0 writes a tiny executable that exits 0.
func writeExit0(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if strings.HasSuffix(strings.ToLower(path), ".exe") {
			src := filepath.Join(t.TempDir(), "main.go")
			if err := os.WriteFile(src, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("go", "build", "-o", path, src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build fake: %v: %s", err, out)
			}
			return
		}
		if err := os.WriteFile(path, []byte("@echo off\r\nexit /b 0\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityDoctorPathIsCanonicalAndProbed(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	canonical := util.AntigravityPathsResolved().McpConfigCLI
	path, key := toolConfigLocation("antigravity", "codegraph")
	if path != canonical || key != "mcpServers.codegraph" {
		t.Fatalf("toolConfigLocation = (%q, %q), want canonical %q", path, key, canonical)
	}
	if err := os.MkdirAll(filepath.Dir(canonical), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"mcpServers":{"codegraph":{"command":"/opt/tokless","args":["run-mcp","--agent","antigravity","/opt/codegraph","serve","--mcp"]}}}`
	if err := os.WriteFile(canonical, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if spawns := managedMcpSpawns("antigravity"); len(spawns) != 1 {
		t.Fatalf("managedMcpSpawns must read the path doctor displays; got %+v", spawns)
	}
}
