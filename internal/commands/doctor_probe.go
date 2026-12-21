package commands

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/util"
)

type runtimeIssue struct {
	kind    string
	detail  string
	timeout bool
}

// Doctor probes the same live spawn once per agent that wires it (codegraph
// --version alone can burn its full 5s timeout per agent). Within one doctor
// run, identical probes share a single execution.
type probeCall struct {
	done   chan struct{}
	detail string
}

var doctorProbeCache = struct {
	sync.Mutex
	enabled bool
	calls   map[string]*probeCall
}{calls: map[string]*probeCall{}}

func resetDoctorProbeCache() {
	doctorProbeCache.Lock()
	doctorProbeCache.enabled = true
	doctorProbeCache.calls = map[string]*probeCall{}
	doctorProbeCache.Unlock()
}

func cachedProbe(key string, fn func() string) string {
	doctorProbeCache.Lock()
	if !doctorProbeCache.enabled {
		doctorProbeCache.Unlock()
		return fn()
	}
	if call, ok := doctorProbeCache.calls[key]; ok {
		doctorProbeCache.Unlock()
		<-call.done
		return call.detail
	}
	call := &probeCall{done: make(chan struct{})}
	doctorProbeCache.calls[key] = call
	doctorProbeCache.Unlock()
	call.detail = fn()
	close(call.done)
	return call.detail
}

// probeAgentRuntime checks that wired hook/MCP commands can actually resolve
func probeAgentRuntime(agentID string) []runtimeIssue {
	var out []runtimeIssue
	for _, cmd := range managedHookCommands(agentID) {
		cmd := cmd
		if detail := cachedProbe("hook\x00"+cmd, func() string { return probeHookCommand(cmd) }); detail != "" {
			out = append(out, runtimeIssue{kind: "hook", detail: detail, timeout: strings.HasPrefix(detail, "hook timed out:")})
		}
	}
	for _, file := range managedRuntimeFiles(agentID) {
		if detail := probeRuntimeFile(file); detail != "" {
			out = append(out, runtimeIssue{kind: "hook", detail: detail})
		}
	}
	for _, spawn := range managedMcpSpawns(agentID) {
		spawn := spawn
		key := "mcp\x00" + spawn.Command + "\x00" + strings.Join(spawn.Args, "\x00")
		if detail := cachedProbe(key, func() string { return probeMcpSpawn(spawn.Command, spawn.Args) }); detail != "" {
			out = append(out, runtimeIssue{kind: "mcp", detail: detail})
		}
	}
	return out
}

type runtimeFile struct {
	path    string
	markers []string
}

func probeRuntimeFile(file runtimeFile) string {
	raw, ok := util.ReadFileSafe(file.path)
	if !ok {
		return ""
	}
	for _, marker := range file.markers {
		if !strings.Contains(raw, marker) {
			return "RTK integration file invalid: " + shortPath(file.path)
		}
	}
	return ""
}

// --- hooks ---

func probeHookCommand(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return "empty hook command"
	}
	fields := util.SplitCommand(command)
	if len(fields) == 0 {
		return "empty hook command"
	}
	exe := fields[0]
	if isToklessManagedHook(fields) && windowsBashHostilePath(exe) {
		return "backslash path breaks Git Bash hooks — re-run tokless (" + shortPath(exe) + ")"
	}
	if err := resolveRunnable(exe); err != "" {
		return "hook binary not found: " + shortPath(exe)
	}
	if !isToklessManagedHook(fields) {
		return ""
	}
	if isLiveProbeHook(fields) {
		if detail := liveHook(fields); detail != "" {
			return detail
		}
	}
	return ""
}

// isLiveProbeHook reports whether doctor may execute a managed hook with empty
// stdin. Index hooks mutate the project, so only their resolvability is checked.
func isLiveProbeHook(fields []string) bool {
	if len(fields) < 2 || !isToklessManagedHook(fields) {
		return false
	}
	switch fields[1] {
	case "agy-hook", "copilot-hook":
		return false
	default:
		return true
	}
}

// windowsBashHostilePath reports unquoted Windows paths with backslashes.
func windowsBashHostilePath(exe string) bool {
	if !util.IsWin {
		return false
	}
	if strings.Contains(exe, "/") {
		return false
	}
	if len(exe) >= 3 && exe[1] == ':' && exe[2] == '\\' {
		return true
	}
	return strings.HasPrefix(exe, `\\`)
}

func isToklessManagedHook(fields []string) bool {
	if len(fields) < 2 {
		return false
	}
	if !util.IsToklessBinary(fields[0]) {
		return false
	}
	switch fields[1] {
	// "index" is deliberately excluded: it builds/refreshes indexes in cwd,
	// so a doctor probe must never execute it.
	case "rtk-hook", "codex-perm", "agy-hook", "copilot-hook":
		return true
	default:
		return false
	}
}

// liveHook runs the hook with empty stdin. tokless rtk-hook exits 0 on empty input.
// The hook may be an older tokless without the probe gate, so it runs with every
// home and cache env var pointed at a scratch dir and cannot write the user's state.
func liveHook(fields []string) string {
	exe, err := lookExe(fields[0])
	if err != "" {
		return "hook not runnable: " + shortPath(fields[0])
	}
	scratch, mkErr := os.MkdirTemp("", "tokless-probe-")
	if mkErr != nil {
		return "hook probe skipped: " + mkErr.Error()
	}
	defer os.RemoveAll(scratch)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, fields[1:]...)
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "TOKLESS_DOCTOR_PROBE=1")
	for _, k := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		cmd.Env = append(cmd.Env, k+"="+scratch)
	}
	util.HideWindow(cmd)
	cmd.Stdin = bytes.NewReader(nil)
	var stderr util.CappedBuffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "hook timed out: " + shortPath(fields[0])
		}
		msg := stderr.String() + err.Error()
		if isSpawnFail(err, msg) {
			return "hook not runnable: " + shortPath(fields[0])
		}
	}
	return ""
}

// --- MCP ---

func probeMcpSpawn(command string, args []string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return "empty mcp command"
	}
	if err := resolveRunnable(command); err != "" {
		return "mcp binary not found: " + shortPath(command)
	}
	innerCmd, innerArgs := unwrapRunMcp(command, args)
	if !isCmdName(innerCmd) {
		if err := resolveRunnable(innerCmd); err != "" {
			if strings.ContainsAny(innerCmd, `/\:`) {
				return "mcp target not found: " + shortPath(innerCmd)
			}
		}
	}
	argv := append([]string{innerCmd}, innerArgs...)
	path := innerCmd
	if lp, err := exec.LookPath(innerCmd); err == nil {
		path = lp
	}
	exe, normArgs := resolveMcpCommand(path, argv)
	if isCmdName(exe) || isCmdName(filepath.Base(path)) {
		return probeCmdBatch(exe, normArgs)
	}
	if err := resolveRunnable(exe); err != "" {
		return "mcp binary not found: " + shortPath(exe)
	}
	if looksLikeCodegraph(exe, normArgs) {
		return liveCodegraphVersion(exe, normArgs)
	}
	return ""
}

func unwrapRunMcp(command string, args []string) (string, []string) {
	if !util.IsToklessBinary(command) {
		return command, args
	}
	if len(args) == 0 || args[0] != "run-mcp" {
		return command, args
	}
	args = args[1:]
	for len(args) > 0 {
		switch args[0] {
		case "--agent", "--workspace", "--tool", util.CtxAgentFlag:
			if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "--") {
				return command, args
			}
			args = args[2:]
		case "--context-mode":
			args = args[1:]
		default:
			return args[0], append([]string(nil), args[1:]...)
		}
	}
	return command, args
}

func probeCmdBatch(exe string, args []string) string {
	if len(args) < 2 || !strings.EqualFold(args[0], "/c") {
		return ""
	}
	batch := args[1]
	if !fileExistsAny(batch) {
		return "mcp batch not found: " + shortPath(batch)
	}
	if !looksLikeCodegraph(batch, args[2:]) {
		return ""
	}
	return liveCmdBatchVersion(exe, batch)
}

func liveCmdBatchVersion(comspec, batch string) string {
	if comspec == "" || isCmdName(comspec) {
		if p, err := exec.LookPath("cmd.exe"); err == nil {
			comspec = p
		} else if p, err := exec.LookPath("cmd"); err == nil {
			comspec = p
		} else {
			comspec = "cmd"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, comspec, "/c", batch, "--version")
	cmd.WaitDelay = time.Second
	util.HideWindow(cmd) // cmd /c shim probe
	out, err := util.CappedCombinedOutput(cmd)
	text := string(out)
	if err != nil {
		if strings.Contains(text, "is not recognized") || strings.Contains(err.Error(), "is not recognized") {
			return "mcp cmd /c path broken — re-run tokless (" + shortPath(batch) + ")"
		}
		if isSpawnFail(err, text) {
			return "mcp batch not runnable: " + shortPath(batch)
		}
	}
	if strings.Contains(text, "is not recognized") {
		return "mcp cmd /c path broken — re-run tokless (" + shortPath(batch) + ")"
	}
	return ""
}

func liveCodegraphVersion(exe string, args []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--version")
	cmd.WaitDelay = time.Second
	util.HideWindow(cmd)
	out, err := util.CappedCombinedOutput(cmd)
	if err != nil && isSpawnFail(err, string(out)) {
		return "mcp not runnable: " + shortPath(exe)
	}
	_ = args
	return ""
}

func looksLikeCodegraph(path string, args []string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(path, "\\", "/")))
	base = strings.TrimSuffix(base, ".cmd")
	base = strings.TrimSuffix(base, ".bat")
	base = strings.TrimSuffix(base, ".exe")
	if base == "codegraph" {
		return true
	}
	for _, a := range args {
		b := strings.ToLower(filepath.Base(strings.ReplaceAll(a, "\\", "/")))
		b = strings.TrimSuffix(b, ".cmd")
		b = strings.TrimSuffix(b, ".bat")
		if b == "codegraph" {
			return true
		}
	}
	return false
}

// --- resolve helpers ---

func resolveRunnable(exe string) string {
	if _, err := lookExe(exe); err != "" {
		return err
	}
	return ""
}

func lookExe(exe string) (string, string) {
	if exe == "" {
		return "", "empty"
	}
	if strings.ContainsAny(exe, `/\`) || filepath.IsAbs(exe) || (len(exe) >= 2 && exe[1] == ':') {
		for _, cand := range pathCandidates(exe) {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, ""
			}
		}
		return "", "not found"
	}
	if p, err := exec.LookPath(exe); err == nil {
		return p, ""
	}
	return "", "not on PATH"
}

func pathCandidates(exe string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	add(exe)
	add(filepath.Clean(exe))
	add(strings.ReplaceAll(exe, "/", `\`))
	add(strings.ReplaceAll(exe, `\`, "/"))
	if runtime.GOOS == "windows" || util.IsWin {
		add(filepath.FromSlash(strings.ReplaceAll(exe, `\`, "/")))
	}
	return out
}

func fileExistsAny(p string) bool {
	for _, cand := range pathCandidates(p) {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func isCmdName(s string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(s, "\\", "/")))
	return base == "cmd" || base == "cmd.exe"
}

func isSpawnFail(err error, msg string) bool {
	if err == nil {
		return false
	}
	if ee, ok := err.(*exec.Error); ok && ee.Err == exec.ErrNotFound {
		return false
	}
	low := strings.ToLower(msg + err.Error())
	return strings.Contains(low, "executable file not found") ||
		strings.Contains(low, "no such file") ||
		strings.Contains(low, "cannot find the file") ||
		strings.Contains(low, "the system cannot find")
}

func shortPath(p string) string {
	if len(p) <= 64 {
		return p
	}
	return p[:28] + "…" + p[len(p)-28:]
}

// --- collect from agent configs ---

func managedHookCommands(agentID string) []string {
	var raws []string
	var direct []string
	switch agentID {
	case "claude":
		raws = append(raws, readFileOrEmpty(util.ClaudeCodePaths().Settings))
	case "codex":
		raws = append(raws, readFileOrEmpty(filepath.Join(util.CodexPathsResolved().Dir, "hooks.json")))
	case "antigravity":
		raws = append(raws, readFileOrEmpty(filepath.Join(util.Home(), ".gemini", "config", "hooks.json")))
	case "copilot":
		p := util.CopilotPathsResolved()
		raws = append(raws, readFileOrEmpty(filepath.Join(p.HooksDir, "tokless-rtk.json")))
		raws = append(raws, readFileOrEmpty(filepath.Join(p.HooksDir, "tokless-codegraph-index.json")))
		raws = append(raws, readFileOrEmpty(filepath.Join(ideRootForDoctor(), ".github", "hooks", "tokless-rtk.json")))
		raws = append(raws, readFileOrEmpty(filepath.Join(ideRootForDoctor(), ".github", "hooks", "tokless-codegraph-index.json")))
	case "droid":
		raws = append(raws, readFileOrEmpty(filepath.Join(util.Home(), ".factory", "hooks.json")))
	case "cursor":
		raws = append(raws, readFileOrEmpty(filepath.Join(util.CursorPathsResolved().Dir, "hooks.json")))
	case "grok":
		grokDir := os.Getenv("GROK_HOME")
		if grokDir == "" {
			grokDir = filepath.Join(util.Home(), ".grok")
		}
		raws = append(raws, readFileOrEmpty(filepath.Join(grokDir, "hooks", "tokless-rtk.json")))
	case "cline":
		path := filepath.Join(util.ClinePathsResolved().HooksDir, "PreToolUse")
		if util.IsWin {
			path += ".cjs"
		}
		if raw := readFileOrEmpty(path); raw != "" {
			if command := extractClineHookCommand(raw); command != "" {
				direct = append(direct, command)
			}
		}
	}
	var cmds []string
	seen := map[string]bool{}
	for _, raw := range raws {
		direct = append(direct, extractJSONCommands(raw)...)
	}
	for _, c := range direct {
		if !isToklessManagedHook(util.SplitCommand(c)) || seen[c] {
			continue
		}
		seen[c] = true
		cmds = append(cmds, c)
	}
	return cmds
}

// managedRuntimeFiles returns the runtime files the agent lane owns; the v1 lane never probes the v2 lane plugin.
func managedRuntimeFiles(agentID string) []runtimeFile {
	pathFor := func(path string, markers ...string) runtimeFile {
		return runtimeFile{path: path, markers: markers}
	}
	switch agentID {
	case "opencode":
		return []runtimeFile{pathFor(filepath.Join(util.OpenCodePathsResolved().PluginsDir, "tokless-rtk.ts"), "TOKLESS_BIN", "rtk-rewrite", "tool.execute.before")}
	case "opencode2":
		return []runtimeFile{openCodeV2RuntimeFile()}
	case "pi":
		return []runtimeFile{pathFor(filepath.Join(agents.PiAgentDirResolved(), "extensions", "rtk.ts"), "TOKLESS_BIN", "rtk-rewrite")}
	case "omp":
		return []runtimeFile{pathFor(filepath.Join(agents.OmpAgentDirResolved(), "extensions", "tokless-rtk.ts"), "TOKLESS", "rtk-hook", "omp")}
	case "kilo":
		return []runtimeFile{pathFor(filepath.Join(util.KiloPathsResolved().PluginsDir, "rtk.ts"), "tokless-kilo-rtk-v1", "rtk-rewrite")}
	case "cline":
		path := filepath.Join(util.ClinePathsResolved().HooksDir, "PreToolUse")
		if util.IsWin {
			path += ".cjs"
		}
		return []runtimeFile{pathFor(path, "tokless-cline-rtk-v1", "rtk-hook", "cline")}
	default:
		return nil
	}
}

// openCodeV2RuntimeFile returns the managed runtime file of the OpenCode v2 plugin dir.
func openCodeV2RuntimeFile() runtimeFile {
	return runtimeFile{
		path:    filepath.Join(util.OpenCodePathsV2().PluginsDir, "tokless-rtk-v2.ts"),
		markers: []string{"TOKLESS_BIN", "rtk-rewrite", "export default", "async setup", `ctx.tool.hook("execute.before"`},
	}
}

// doctorSkippedProvidersRow renders the opencode2 providers the lane refused to mirror.
func doctorSkippedProvidersRow(agentID string) string {
	if agentID != "opencode2" {
		return ""
	}
	skipped := agents.OpenCodeV2SkippedProviders()
	if len(skipped) == 0 {
		return ""
	}
	label := itoa(len(skipped)) + " providers skipped"
	if len(skipped) == 1 {
		label = "1 provider skipped"
	}
	return util.C.Yellow(util.Sym.Warn) + " " + util.C.Yellow(label+" ("+joinComma(skippedProviderReasons(skipped))+")")
}

// skippedProviderReasons returns the unique reasons of the skipped provider messages.
func skippedProviderReasons(messages []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, message := range messages {
		reason := message
		if i := strings.LastIndex(message, ": "); i >= 0 {
			reason = message[i+2:]
		}
		if fields := strings.Fields(reason); len(fields) > 1 && strings.ContainsAny(fields[len(fields)-1], `/\`) {
			reason = strings.Join(fields[:len(fields)-1], " ")
		}
		if reason == "" || seen[reason] {
			continue
		}
		seen[reason] = true
		out = append(out, reason)
	}
	return out
}

func extractClineHookCommand(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "exec ") {
			if i := strings.Index(line, " rtk-hook cline"); i >= 0 {
				exe := strings.TrimSpace(line[len("exec "):i])
				if parts := util.SplitCommand(exe); len(parts) == 1 {
					return util.PersistedToklessCommand(parts[0]) + " rtk-hook cline"
				}
			}
		}
		const spawnPrefix = `spawnSync("`
		if i := strings.Index(line, spawnPrefix); i >= 0 {
			start := i + len(spawnPrefix)
			if end := strings.Index(line[start:], `", ["rtk-hook", "cline"]`); end >= 0 {
				exe, err := strconv.Unquote(`"` + line[start:start+end] + `"`)
				if err == nil && exe != "" {
					return exe + " rtk-hook cline"
				}
			}
		}
	}
	return ""
}

func ideRootForDoctor() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

func managedMcpSpawns(agentID string) []util.McpSpawn {
	var out []util.McpSpawn
	switch agentID {
	case "claude":
		out = append(out, mcpFromCommandArgsFile(util.ClaudeCodePaths().GlobalJSON, "mcpServers", "codegraph")...)
	case "opencode":
		out = append(out, mcpFromCommandArrayFile(util.OpenCodePathsResolved().Config, "mcp", "codegraph")...)
	case "codex":
		out = append(out, mcpFromCodexToml("codegraph")...)
	case "antigravity":
		out = append(out, mcpFromCommandArgsFile(util.AntigravityPathsResolved().McpConfigCLI, "mcpServers", "codegraph")...)
	case "copilot":
		p := util.CopilotPathsResolved()
		out = append(out, mcpFromCommandArgsFile(p.McpConfig, "mcpServers", "codegraph")...)
	case "droid":
		out = append(out, mcpFromCommandArgsFile(filepath.Join(util.Home(), ".factory", "mcp.json"), "mcpServers", "codegraph")...)
	case "pi":
		out = append(out, mcpFromCommandArgsFile(filepath.Join(agents.PiAgentDirResolved(), "mcp.json"), "mcpServers", "codegraph")...)
	case "omp":
		out = append(out, mcpFromCommandArgsFile(filepath.Join(agents.OmpAgentDirResolved(), "mcp.json"), "mcpServers", "codegraph")...)
	case "cline":
		p := util.ClinePathsResolved()
		for _, toolID := range []string{"codegraph", "context-mode"} {
			for _, spawn := range mcpFromCommandArgsFile(p.McpConfig, "mcpServers", toolID) {
				if isManagedClineMcpSpawn(toolID, spawn) {
					out = append(out, spawn)
				}
			}
		}
	case "kimi":
		out = append(out, mcpFromCommandArgsFile(util.KimiPathsResolved().McpConfig, "mcpServers", "codegraph")...)
	case "dsh":
		out = append(out, mcpFromCommandArgsFile(filepath.Join(util.Home(), ".dsh", "mcp.json"), "mcpServers", "codegraph")...)
	}
	return out
}

// isManagedClineMcpSpawn reports whether the spawn is the tokless-owned Cline server.
func isManagedClineMcpSpawn(toolID string, spawn util.McpSpawn) bool {
	if !util.IsToklessBinary(spawn.Command) || len(spawn.Args) < 3 || spawn.Args[0] != "run-mcp" {
		return false
	}
	switch toolID {
	case "context-mode":
		_, target, ok := util.SplitContextModeArgs(spawn.Args)
		return ok && isClineMcpTarget(target, "context-mode")
	case "codegraph":
		return len(spawn.Args) >= 4 && spawn.Args[1] == "--agent" && spawn.Args[2] == "cline" && isClineMcpTarget(spawn.Args[3:], "codegraph")
	default:
		return false
	}
}

func isClineMcpTarget(args []string, target string) bool {
	if len(args) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(args[0], "\\", "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		base = strings.TrimSuffix(base, ext)
	}
	if base == target {
		return true
	}
	if base == "npx" && len(args) >= 3 && args[1] == "--no-install" {
		return target == "context-mode" && args[2] == "context-mode" ||
			target == "codegraph" && args[2] == "@colbymchenry/codegraph"
	}
	if base == "cmd" && len(args) >= 3 && strings.EqualFold(args[1], "/c") {
		return isClineMcpTarget(args[2:], target)
	}
	return false
}

func mcpFromCommandArgsFile(path, serversKey, toolID string) []util.McpSpawn {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return nil
	}
	sv, ok := cfg.Get(serversKey)
	if !ok {
		return nil
	}
	sm, ok := sv.(*util.OrderedMap)
	if !ok {
		return nil
	}
	ev, ok := sm.Get(toolID)
	if !ok {
		return nil
	}
	em, ok := ev.(*util.OrderedMap)
	if !ok {
		return nil
	}
	cmd, _ := em.Get("command")
	cs, _ := cmd.(string)
	if cs == "" {
		return nil
	}
	var args []string
	if av, ok := em.Get("args"); ok {
		args = anyStringSlice(av)
	}
	return []util.McpSpawn{{Command: cs, Args: args}}
}

// mcpFromCommandArrayFile reads an OpenCode MCP file whose command is one argv array.
func mcpFromCommandArrayFile(path, mcpKey, toolID string) []util.McpSpawn {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return nil
	}
	mv, ok := cfg.Get(mcpKey)
	if !ok {
		return nil
	}
	mm, ok := mv.(*util.OrderedMap)
	if !ok {
		return nil
	}
	ev, ok := mm.Get(toolID)
	if !ok {
		return nil
	}
	em, ok := ev.(*util.OrderedMap)
	if !ok {
		return nil
	}
	cv, ok := em.Get("command")
	if !ok {
		return nil
	}
	arr := anyStringSlice(cv)
	if len(arr) == 0 {
		return nil
	}
	return []util.McpSpawn{{Command: arr[0], Args: arr[1:]}}
}

var (
	reTomlCommand = regexp.MustCompile(`(?m)^\s*command\s*=\s*"((?:\\.|[^"\\])*)"`)
	reTomlArgs    = regexp.MustCompile(`(?m)^\s*args\s*=\s*\[([^\]]*)\]`)
	reTomlStr     = regexp.MustCompile(`"((?:\\.|[^"\\])*)"`)
)

func mcpFromCodexToml(toolID string) []util.McpSpawn {
	p := util.CodexPathsResolved()
	raw, ok := util.ReadFileSafe(p.Config)
	if !ok {
		return nil
	}
	header := "mcp_servers." + toolID
	if !util.HasBlock(raw, header) {
		return nil
	}
	start := strings.Index(raw, "["+header+"]")
	if start < 0 {
		return nil
	}
	rest := raw[start:]
	end := len(rest)
	if m := regexp.MustCompile(`\n\[`).FindStringIndex(rest[1:]); m != nil {
		end = m[0] + 1
	}
	block := rest[:end]
	cm := reTomlCommand.FindStringSubmatch(block)
	if cm == nil {
		return nil
	}
	cmd := tomlUnescape(cm[1])
	var args []string
	if am := reTomlArgs.FindStringSubmatch(block); am != nil {
		for _, sm := range reTomlStr.FindAllStringSubmatch(am[1], -1) {
			args = append(args, tomlUnescape(sm[1]))
		}
	}
	return []util.McpSpawn{{Command: cmd, Args: args}}
}

func tomlUnescape(s string) string {
	s = strings.ReplaceAll(s, `\\`, `\`)
	s = strings.ReplaceAll(s, `\"`, `"`)
	return s
}

func anyStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return append([]string(nil), t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func extractJSONCommands(raw string) []string {
	if raw == "" {
		return nil
	}
	re := regexp.MustCompile(`"command"\s*:\s*"((?:\\.|[^"\\])*)"`)
	var out []string
	for _, m := range re.FindAllStringSubmatch(raw, -1) {
		out = append(out, jsonUnescape(m[1]))
	}
	return out
}

func jsonUnescape(s string) string {
	s = strings.ReplaceAll(s, `\\`, `\`)
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `\/`, `/`)
	return s
}

func readFileOrEmpty(path string) string {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return ""
	}
	return raw
}

// formatRuntimeIssues joins unique short details for doctor UI.
func formatRuntimeIssues(issues []runtimeIssue) string {
	if len(issues) == 0 {
		return ""
	}
	seen := map[string]bool{}
	var parts []string
	for _, is := range issues {
		if seen[is.detail] {
			continue
		}
		seen[is.detail] = true
		parts = append(parts, is.detail)
	}
	return joinComma(parts)
}
