package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func cursorMcpEntry(toolID string) *util.OrderedMap {
	return cursorMcpEntryFor(toolID, false)
}

func cursorMcpEntryFor(toolID string, windowsBridge bool) *util.OrderedMap {
	harness := "cursor"
	if windowsBridge {
		harness = "cursor-wsl" // no ${workspaceFolder} through wsl.exe; context-mode runs from spawn dir
	}
	spawn := util.McpSpawnForAgent(harness, toolID)
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("cursor", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
		spawn.Args = append([]string{"run-mcp", "--agent", "cursor", "--workspace", "${workspaceFolder}"}, spawn.Args[3:]...)
	}
	if windowsBridge {
		args := []string{"--"}
		if toolID == "codegraph" {
			filtered := make([]string, 0, len(spawn.Args))
			for i := 0; i < len(spawn.Args); i++ {
				if spawn.Args[i] == "--workspace" && i+1 < len(spawn.Args) && spawn.Args[i+1] == "${workspaceFolder}" {
					i++
					continue
				}
				filtered = append(filtered, spawn.Args[i])
			}
			spawn.Args = filtered
		}
		if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
			args = []string{"-d", distro}
			args = append(args, "--")
		}
		spawn = util.McpSpawn{Command: "wsl.exe", Args: append(args, append([]string{spawn.Command}, spawn.Args...)...)}
	}
	e := util.NewOrderedMap()
	e.Set("type", "stdio")
	e.Set("command", spawn.Command)
	e.Set("args", toAny(spawn.Args))
	return e
}

func cursorMcpPath() string {
	return util.CursorGlobalMcpPath()
}

type cursorConfigTarget struct {
	dir    string
	bridge bool
}

func cursorConfigTargets() []cursorConfigTarget {
	targets := []cursorConfigTarget{{dir: util.CursorPathsResolved().Dir}}
	if os.Getenv("TOKLESS_CURSOR_WINDOWS_BRIDGE") == "1" {
		if winHome := util.WindowsCursorHomeFromWSL(); winHome != "" {
			targets = append(targets, cursorConfigTarget{dir: filepath.Join(winHome, ".cursor"), bridge: true})
		}
	}
	return targets
}

func cursorMcpTargets() []struct {
	path   string
	bridge bool
} {
	targets := cursorConfigTargets()
	out := make([]struct {
		path   string
		bridge bool
	}, len(targets))
	for i, target := range targets {
		out[i] = struct {
			path   string
			bridge bool
		}{filepath.Join(target.dir, "mcp.json"), target.bridge}
	}
	return out
}

func CursorMcpConfigPath() string { return cursorMcpPath() }

func cursorMcpMap(cfg *util.OrderedMap) (*util.OrderedMap, bool) {
	v, ok := cfg.Get("mcpServers")
	if !ok {
		m := util.NewOrderedMap()
		cfg.Set("mcpServers", m)
		return m, true
	}
	m, ok := v.(*util.OrderedMap)
	return m, ok
}

func cursorEntryMatches(v any, want *util.OrderedMap) bool {
	a, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	// Only exact Tokless-owned entries are safe to remove. Extra fields may
	// carry user configuration and must make this matcher refuse ownership.
	if !cursorEntryHasExactFields(a, want) {
		return false
	}
	at, atok := a.Get("type")
	wt, wtok := want.Get("type")
	ac, aok := a.Get("command")
	wc, wok := want.Get("command")
	aa, _ := a.Get("args")
	wa, _ := want.Get("args")
	args, ok := wa.([]any)
	if !ok {
		return false
	}
	wantArgs := make([]string, len(args))
	for i, v := range args {
		var sok bool
		wantArgs[i], sok = v.(string)
		if !sok {
			return false
		}
	}
	return atok && wtok && at == wt && aok && wok && ac == wc && anyStringSliceEqual(aa, wantArgs)
}

func cursorEntryHasExactFields(a, want *util.OrderedMap) bool {
	if a.Len() != want.Len() {
		return false
	}
	for _, key := range want.Keys() {
		if _, ok := a.Get(key); !ok {
			return false
		}
	}
	return true
}

// cursorStaleToklessEntryMatches recognizes an exact managed entry whose only
// difference is the outer tokless executable path.
func cursorStaleToklessEntryMatches(v any, want *util.OrderedMap) bool {
	a, ok := v.(*util.OrderedMap)
	if !ok || !cursorEntryHasExactFields(a, want) {
		return false
	}
	at, atok := a.Get("type")
	wt, wtok := want.Get("type")
	if !atok || !wtok || at != wt || at != "stdio" {
		return false
	}
	ac, acok := a.Get("command")
	wc, wcok := want.Get("command")
	aa, aaok := a.Get("args")
	wa, waok := want.Get("args")
	if !acok || !wcok || !aaok || !waok {
		return false
	}
	oldCommand, oldOK := ac.(string)
	wantCommand, wantOK := wc.(string)
	oldArgs, oldOKArgs := aa.([]any)
	wantArgs, wantOKArgs := wa.([]any)
	if !oldOK || !wantOK || !oldOKArgs || !wantOKArgs {
		return false
	}
	if cursorToklessCodegraphArgs(oldCommand, oldArgs) && cursorToklessCodegraphArgs(wantCommand, wantArgs) {
		return true
	}

	if wantCommand == "wsl.exe" {
		if oldCommand != "wsl.exe" || len(oldArgs) != len(wantArgs) {
			return false
		}
		staleIndex := toklessArgIndex(wantArgs)
		if staleIndex < 0 {
			return false
		}
		for i := range wantArgs {
			if oldArgs[i] == wantArgs[i] {
				continue
			}
			if i == staleIndex && cursorIsToklessCommand(oldArgs[i]) && cursorIsToklessCommand(wantArgs[i]) {
				continue
			}
			return false
		}
		return true
	}

	return cursorIsToklessCommand(oldCommand) && cursorIsToklessCommand(wantCommand) &&
		anyStringSliceEqual(aa, stringArgs(wantArgs))
}

// cursorPreHostFlagEntryMatches recognizes a context-mode entry written before
// host flags existed: same shape as want minus the flags, tokless path may differ.
func cursorPreHostFlagEntryMatches(v any, want *util.OrderedMap) bool {
	a, ok := v.(*util.OrderedMap)
	if !ok || !cursorEntryHasExactFields(a, want) {
		return false
	}
	ac, _ := a.Get("command")
	wc, _ := want.Get("command")
	aa, _ := a.Get("args")
	wa, _ := want.Get("args")
	oldArgs, ok1 := aa.([]any)
	wantArgs, ok2 := wa.([]any)
	if !ok1 || !ok2 {
		return false
	}
	o, w := stringArgs(oldArgs), stringArgs(wantArgs)
	if wc == "wsl.exe" {
		i := toklessArgIndex(wantArgs)
		if ac != wc || i < 0 || len(o) <= i || !cursorIsToklessCommand(o[i]) || !stringSlicesEqual(o[:i], w[:i]) {
			return false
		}
		return ctxArgsLegacy(o[i+1:], w[i+1:])
	}
	return cursorIsToklessCommand(ac) && cursorIsToklessCommand(wc) && ctxArgsLegacy(o, w)
}

func ctxArgsLegacy(old, want []string) bool {
	stripped := util.StripContextModeFlags(want)
	return len(stripped) != len(want) && stringSlicesEqual(old, stripped)
}

func cursorToklessCodegraphArgs(command string, args []any) bool {
	if command == "wsl.exe" {
		start := -1
		for i, arg := range args {
			if arg == "--" {
				start = i + 1
				break
			}
		}
		if start < 0 || start >= len(args) {
			return false
		}
		command, args = stringValue(args[start]), args[start+1:]
	}
	if !cursorIsToklessCommand(command) || len(args) < 6 ||
		args[0] != "run-mcp" || args[1] != "--agent" || args[2] != "cursor" {
		return false
	}
	target := 3
	if args[target] == "--workspace" {
		if len(args) < target+3 {
			return false
		}
		target += 2
	}
	if target+2 < len(args) && cursorLegacyCodegraphCommand(stringValue(args[target])) &&
		args[target+1] == "serve" && args[target+2] == "--mcp" {
		return true
	}
	return cursorNpxCodegraphArgs(args[target:])
}

func cursorNpxCodegraphArgs(args []any) bool {
	if len(args) != 5 || !cursorNpxCommand(stringValue(args[0])) {
		return false
	}
	return args[1] == "--no-install" && args[2] == "@colbymchenry/codegraph" &&
		args[3] == "serve" && args[4] == "--mcp"
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func toklessArgIndex(args []any) int {
	for i, arg := range args {
		if arg == "--" && i+1 < len(args) {
			return i + 1
		}
	}
	return -1
}

func cursorIsToklessCommand(command any) bool {
	s, ok := command.(string)
	return ok && util.IsToklessBinary(s)
}

// cursorIsToklessHookBinary also recognizes stale local build names
// (tokless-new, tokless-final, ...) left in persisted hook entries.
func cursorIsToklessHookBinary(s string) bool {
	if util.IsToklessBinary(s) {
		return true
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(s, `\`, `/`)))
	return strings.HasPrefix(base, "tokless-") || strings.HasPrefix(base, "tokless_")
}

func stringArgs(args []any) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i], _ = arg.(string)
	}
	return out
}

func cursorLegacyEntryMatches(v any, want *util.OrderedMap) bool {
	a, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	// Only migrate Cursor's documented direct CodeGraph entry. Do not treat
	// arbitrary commands with a similar tail as Tokless-managed entries. Extra
	// fields are user-owned and make this matcher refuse migration.
	t, tok := a.Get("type")
	if tok && (a.Len() != 3 || t != "stdio") || !tok && a.Len() != 2 {
		return false
	}
	command, cok := a.Get("command")
	args, aok := a.Get("args")
	commandName, commandOK := command.(string)
	if !cok || !commandOK || !cursorLegacyCodegraphCommand(commandName) || !aok {
		return false
	}
	legacyArgs, ok := args.([]any)
	if !ok || (len(legacyArgs) != 2 && len(legacyArgs) != 4) {
		return false
	}
	if legacyArgs[0] != "serve" || legacyArgs[1] != "--mcp" {
		return false
	}
	if len(legacyArgs) == 4 && (legacyArgs[2] != "--path" || legacyArgs[3] != "${workspaceFolder}") {
		return false
	}

	// Keep matcher specific to desired Cursor CodeGraph entry. This prevents
	// the legacy exception from widening to other tools.
	wantCommand, wcok := want.Get("command")
	wa, wok := want.Get("args")
	wantArgs, ok := wa.([]any)
	if !wok || !wcok || !ok {
		return false
	}
	if wantCommand == "wsl.exe" {
		for i, arg := range wantArgs {
			if arg == "--" && i+1 < len(wantArgs) {
				wantArgs = wantArgs[i+1:]
				break
			}
		}
	}
	for i := 0; i+2 < len(wantArgs); i++ {
		if wantArgs[i] == "run-mcp" && wantArgs[i+1] == "--agent" && wantArgs[i+2] == "cursor" {
			return true
		}
	}
	return false
}

func cursorLegacyCodegraphCommand(command string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, "\\", "/")))
	switch base {
	case "codegraph", "codegraph.exe", "codegraph.cmd", "codegraph.bat":
		return true
	default:
		return false
	}
}

func cursorNpxCommand(command string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, "\\", "/")))
	switch base {
	case "npx", "npx.exe", "npx.cmd", "npx.bat":
		return true
	default:
		return false
	}
}

// ConfigureCursorMcp updates Cursor global MCP config only. Malformed non-empty files are left untouched.
func ConfigureCursorMcp(toolID string) (bool, string) {
	targets := cursorMcpTargets()
	type prepared struct {
		path, before, after string
		changed             bool
		exists              bool
	}
	preparedFiles := make([]prepared, 0, len(targets))
	for _, target := range targets {
		p := target.path
		raw, exists := util.ReadFileSafe(p)
		cfg := util.TryParseJsonc(raw)
		if cfg == nil && exists && strings.TrimSpace(raw) != "" {
			return false, p
		}
		if cfg == nil {
			cfg = util.NewOrderedMap()
		}
		servers, ok := cursorMcpMap(cfg)
		if !ok {
			return false, p
		}
		desired := cursorMcpEntryFor(toolID, target.bridge)
		if existing, found := servers.Get(toolID); found && !cursorEntryMatches(existing, desired) && !cursorStaleToklessEntryMatches(existing, desired) && !cursorLegacyEntryMatches(existing, desired) && !cursorPreHostFlagEntryMatches(existing, desired) {
			return false, p
		}
		if existing, found := servers.Get(toolID); found && cursorEntryMatches(existing, desired) {
			preparedFiles = append(preparedFiles, prepared{path: p, before: raw, exists: exists})
			continue
		}
		servers.Set(toolID, desired)
		after, err := util.EditJSONC(raw, cfg)
		if err != nil {
			return false, p
		}
		preparedFiles = append(preparedFiles, prepared{path: p, before: raw, after: after, changed: true, exists: exists})
	}
	changed := false
	for _, file := range preparedFiles {
		if !file.changed {
			continue
		}
		if err := util.WriteFile(file.path, file.after); err != nil {
			for _, prior := range preparedFiles {
				if prior.path == file.path {
					break
				}
				if prior.changed {
					if prior.exists {
						_ = util.WriteFile(prior.path, prior.before)
					} else {
						_ = os.Remove(prior.path)
					}
				}
			}
			return false, file.path
		}
		changed = true
	}
	return changed, cursorMcpPath()
}

func RemoveCursorMcp(toolID string) bool {
	type prepared struct {
		path, before, after string
		exists              bool
	}
	var files []prepared
	for _, target := range cursorMcpTargets() {
		raw, ok := util.ReadFileSafe(target.path)
		if !ok {
			continue
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		servers, ok := cursorMcpMapRead(cfg)
		if !ok {
			continue
		}
		v, ok := servers.Get(toolID)
		if !ok {
			continue
		}
		want := cursorMcpEntryFor(toolID, target.bridge)
		if !cursorEntryMatches(v, want) && !cursorPreHostFlagEntryMatches(v, want) && !cursorStaleToklessEntryMatches(v, want) && !cursorLegacyEntryMatches(v, want) {
			return false
		}
		servers.Delete(toolID)
		if servers.Len() == 0 {
			cfg.Delete("mcpServers")
		}
		after, err := util.EditJSONC(raw, cfg)
		if err != nil {
			return false
		}
		files = append(files, prepared{target.path, raw, after, true})
	}
	if len(files) == 0 {
		return false
	}
	for i, file := range files {
		if err := util.WriteFile(file.path, file.after); err != nil {
			for _, prior := range files[:i] {
				if prior.exists {
					_ = util.WriteFile(prior.path, prior.before)
				} else {
					_ = os.Remove(prior.path)
				}
			}
			return false
		}
	}
	return true
}

func cursorMcpMapRead(cfg *util.OrderedMap) (*util.OrderedMap, bool) {
	v, ok := cfg.Get("mcpServers")
	m, mok := v.(*util.OrderedMap)
	return m, ok && mok
}

func CursorMcpHas(toolID string) bool { return cursorMcpHas(toolID, false) }

// CursorMcpHasAny also accepts an entry written before host flags existed.
func CursorMcpHasAny(toolID string) bool { return cursorMcpHas(toolID, true) }

func cursorMcpHas(toolID string, anyShape bool) bool {
	for _, target := range cursorMcpTargets() {
		raw, ok := util.ReadFileSafe(target.path)
		if !ok {
			return false
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		servers, ok := cursorMcpMapRead(cfg)
		if !ok {
			return false
		}
		v, ok := servers.Get(toolID)
		want := cursorMcpEntryFor(toolID, target.bridge)
		if !ok || !(cursorEntryMatches(v, want) || anyShape && (cursorStaleToklessEntryMatches(v, want) || cursorPreHostFlagEntryMatches(v, want))) {
			return false
		}
	}
	return true
}

func cursorConfigDir() string {
	return util.CursorPathsResolved().Dir
}

func cursorIDEConfigDirs() []string {
	targets := cursorConfigTargets()
	dirs := make([]string, len(targets))
	for i, target := range targets {
		dirs[i] = target.dir
	}
	return dirs
}

func cursorTargetBridge(path string) bool {
	path = filepath.Clean(path)
	for _, target := range cursorConfigTargets() {
		dir := filepath.Clean(target.dir)
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return target.bridge
		}
	}
	return false
}

func cursorHooksFile() string { return filepath.Join(cursorConfigDir(), "hooks.json") }

func CursorRtkHooksFile() string { return cursorHooksFile() }

func cursorHooksFiles() []string {
	dirs := cursorIDEConfigDirs()
	paths := make([]string, len(dirs))
	for i, dir := range dirs {
		paths[i] = filepath.Join(dir, "hooks.json")
	}
	return paths
}

func cursorPermissionsFile() string {
	return filepath.Join(cursorConfigDir(), "permissions.json")
}

func cursorPermissionsFiles() []string {
	dirs := cursorIDEConfigDirs()
	paths := make([]string, len(dirs))
	for i, dir := range dirs {
		paths[i] = filepath.Join(dir, "permissions.json")
	}
	return paths
}
func cursorCLIConfigFile() string {
	return cursorNativeCLIConfigFile()
}

func cursorNativeCLIConfigFile() string {
	if util.IsWin || runtime.GOOS == "darwin" {
		return filepath.Join(util.Home(), ".cursor", "cli-config.json")
	}
	if dir := os.Getenv("CURSOR_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "cli-config.json")
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "cursor", "cli-config.json")
	}
	return filepath.Join(util.Home(), ".cursor", "cli-config.json")
}

func cursorCLIConfigFiles() []string {
	return []string{cursorNativeCLIConfigFile()}
}

func cursorRtkHookCommand() string {
	return cursorRtkHookCommandFor(false)
}
func cursorRtkHookCommandFor(bridge bool) string {
	if bridge {
		args := []string{"--"}
		if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
			args = []string{"-d", cursorWindowsCommandArg(distro), "--"}
		}
		args = append(args, cursorWindowsCommandArg(util.ToklessAbs()), "rtk", "hook", "cursor")
		return strings.Join(append([]string{"wsl.exe"}, args...), " ")
	}
	return "rtk hook cursor"
}

func cursorCodegraphHookCommand() string {
	return cursorCodegraphHookCommandFor(false)
}
func cursorCodegraphHookCommandFor(bridge bool) string {
	args := []string{"cursor-hook", "codegraph-index"}
	if bridge {
		wsl := []string{"--"}
		if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
			wsl = []string{"-d", cursorWindowsCommandArg(distro), "--"}
		}
		return strings.Join(append([]string{"wsl.exe"}, append(wsl, append([]string{cursorWindowsCommandArg(util.ToklessAbs())}, args...)...)...), " ")
	}
	path := util.ToklessAbs()
	if util.IsWin {
		path = cursorWindowsCommandArg(path)
	} else {
		path = util.ShQuote(path)
	}
	return strings.Join(append([]string{path}, args...), " ")
}

func cursorProjectRulesHookCommand() string {
	return cursorProjectRulesHookCommandFor(false)
}

func cursorProjectRulesHookCommandFor(bridge bool) string {
	args := []string{"cursor-hook", "project-rules"}
	if bridge {
		wsl := []string{"--"}
		if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
			wsl = []string{"-d", cursorWindowsCommandArg(distro), "--"}
		}
		return strings.Join(append([]string{"wsl.exe"}, append(wsl, append([]string{cursorWindowsCommandArg(util.ToklessAbs())}, args...)...)...), " ")
	}
	path := util.ToklessAbs()
	if util.IsWin {
		path = cursorWindowsCommandArg(path)
	} else {
		path = util.ShQuote(path)
	}
	return strings.Join(append([]string{path}, args...), " ")
}

func cursorWindowsCommandArg(arg string) string {
	return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
}

func cursorOwnedCodegraphHookEntry(v any) bool {
	return cursorOwnedCodegraphHookEntryFor(v, cursorCodegraphHookCommand())
}
func cursorOwnedCodegraphHookEntryFor(v any, want string) bool {
	e, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	if e.Len() != 1 {
		return false
	}
	command, ok := e.Get("command")
	return ok && command == want
}

// cursorCodegraphHookEntryMatchesFor reports whether a hook entry exactly
// matches one canonical Tokless CodeGraph hook command.
func cursorCodegraphHookEntryMatchesFor(entry any, want string) bool {
	e, ok := entry.(*util.OrderedMap)
	if !ok || e.Len() != 1 {
		return false
	}
	command, ok := e.Get("command")
	return ok && command == want
}

// cursorCodegraphHookEntryMatches reports whether a hook entry is a
// Tokless-owned CodeGraph hook.
func cursorCodegraphHookEntryMatches(entry any) bool {
	a, ok := entry.(*util.OrderedMap)
	if !ok || a.Len() != 1 {
		return false
	}
	command, ok := a.Get("command")
	if !ok {
		return false
	}
	cmdStr, ok := command.(string)
	if !ok {
		return false
	}
	parts := util.SplitCommand(cmdStr)
	if len(parts) == 0 {
		return false
	}
	if strings.ToLower(filepath.Base(strings.ReplaceAll(parts[0], `\`, `/`))) == "wsl.exe" {
		sep := -1
		for i := 1; i < len(parts); i++ {
			if parts[i] == "--" {
				sep = i
				break
			}
		}
		if sep < 0 || sep+3 != len(parts)-1 {
			return false
		}
		return cursorIsToklessHookBinary(parts[sep+1]) &&
			parts[sep+2] == "cursor-hook" && parts[sep+3] == "codegraph-index"
	}
	if len(parts) != 3 {
		return false
	}
	return cursorIsToklessHookBinary(parts[0]) &&
		parts[1] == "cursor-hook" && parts[2] == "codegraph-index"
}

// HasCursorCodegraphIndexHook reports whether both required Cursor lifecycle
// events contain a tokless-owned CodeGraph hook. Tolerates bare
// "tokless", absolute paths, and stale /tmp/... paths (including
// leftover duplicates) while rejecting foreign/non-tokless commands.
func HasCursorCodegraphIndexHook() bool {
	for _, path := range cursorHooksFiles() {
		if !hasCursorCodegraphIndexHook(path) {
			return false
		}
	}
	return true
}

// HasCursorCodegraphIndexHookCanonical reports whether both required Cursor
// lifecycle events contain exactly one canonical tokless CodeGraph hook.
func HasCursorCodegraphIndexHookCanonical() bool {
	for _, path := range cursorHooksFiles() {
		want := cursorCodegraphHookCommandFor(cursorTargetBridge(path))
		raw, ok := util.ReadFileSafe(path)
		if !ok {
			return false
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
		if !ok {
			return false
		}
		for _, event := range []string{"sessionStart", "workspaceOpen"} {
			value, ok := hooks.Get(event)
			if !ok {
				return false
			}
			entries, ok := value.([]any)
			if !ok {
				return false
			}
			owned, canonical := 0, 0
			for _, entry := range entries {
				if cursorCodegraphHookEntryMatches(entry) {
					owned++
				}
				if cursorCodegraphHookEntryMatchesFor(entry, want) {
					canonical++
				}
			}
			if owned != 1 || canonical != 1 {
				return false
			}
		}
	}
	return true
}

func hasCursorCodegraphIndexHook(path string) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return false
	}
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		value, ok := hooks.Get(event)
		if !ok {
			return false
		}
		entries, ok := value.([]any)
		if !ok {
			return false
		}
		count := 0
		for _, entry := range entries {
			if cursorCodegraphHookEntryMatches(entry) {
				count++
			}
		}
		if count < 1 {
			return false
		}
	}
	return true
}

func installCursorCodegraphIndexHook(path string) bool {
	p := path
	command := cursorCodegraphHookCommandFor(cursorTargetBridge(path))
	raw, exists := util.ReadFileSafe(p)
	if exists && strings.TrimSpace(raw) != "" && hasJSONCComment(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil && exists && strings.TrimSpace(raw) != "" {
		return false
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	}
	if version, found := cfg.Get("version"); found && !cursorVersionOne(version) {
		return false
	}
	hooksValue, found := cfg.Get("hooks")
	var hooks *util.OrderedMap
	if found {
		var ok bool
		hooks, ok = hooksValue.(*util.OrderedMap)
		if !ok {
			return false
		}
	} else {
		hooks = util.NewOrderedMap()
		cfg.Set("hooks", hooks)
	}
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		v, found := hooks.Get(event)
		if found {
			if _, ok := v.([]any); !ok {
				return false
			}
		}
		entries, _ := v.([]any)
		kept := make([]any, 0, len(entries)+1)
		for _, entry := range entries {
			if !cursorCodegraphHookEntryMatches(entry) {
				kept = append(kept, entry)
			}
		}
		e := util.NewOrderedMap()
		e.Set("command", command)
		kept = append(kept, e)
		hooks.Set(event, kept)
	}
	cfg.Set("version", 1)
	next := util.StringifyJSON(cfg)
	return next == raw || util.WriteFile(p, next) == nil
}

func InstallCursorCodegraphIndexHook() bool {
	paths := cursorHooksFiles()
	snapshots := cursorFileSnapshots(paths)
	for i, path := range paths {
		if !installCursorCodegraphIndexHook(path) {
			_ = restoreCursorFiles(snapshots[:i])
			return false
		}
	}
	return true
}

func removeCursorCodegraphIndexHook(path string) bool {
	p := path
	raw, ok := util.ReadFileSafe(p)
	if !ok {
		return true
	}
	if strings.TrimSpace(raw) != "" && hasJSONCComment(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return true
	}
	changed := false
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		v, found := hooks.Get(event)
		if !found {
			continue
		}
		entries, ok := v.([]any)
		if !ok {
			return false
		}
		kept := make([]any, 0, len(entries))
		for _, entry := range entries {
			if !cursorCodegraphHookEntryMatches(entry) {
				kept = append(kept, entry)
			} else {
				changed = true
			}
		}
		if len(kept) == 0 {
			hooks.Delete(event)
		} else {
			hooks.Set(event, kept)
		}
	}
	if hooks.Len() == 0 {
		cfg.Delete("hooks")
	}
	if !changed {
		return true
	}
	return util.WriteFile(p, util.StringifyJSON(cfg)) == nil
}

func RemoveCursorCodegraphIndexHook() bool {
	paths := cursorHooksFiles()
	snapshots := cursorFileSnapshots(paths)
	for i, path := range paths {
		if !removeCursorCodegraphIndexHook(path) {
			_ = restoreCursorFiles(snapshots[:i])
			return false
		}
	}
	return true
}

func cursorOwnedProjectRulesHookEntryFor(v any, want string) bool {
	e, ok := v.(*util.OrderedMap)
	if !ok || e.Len() != 1 {
		return false
	}
	command, ok := e.Get("command")
	return ok && command == want
}

// cursorProjectRulesHookEntryMatches reports whether a hook entry is a
// Tokless-owned Cursor project-rules hook, including stale executable paths.
func cursorProjectRulesHookEntryMatches(entry any) bool {
	a, ok := entry.(*util.OrderedMap)
	if !ok || a.Len() != 1 {
		return false
	}
	command, ok := a.Get("command")
	if !ok {
		return false
	}
	cmdStr, ok := command.(string)
	if !ok {
		return false
	}
	parts := util.SplitCommand(cmdStr)
	if len(parts) == 0 {
		return false
	}
	if strings.ToLower(filepath.Base(strings.ReplaceAll(parts[0], `\`, `/`))) == "wsl.exe" {
		sep := -1
		for i := 1; i < len(parts); i++ {
			if parts[i] == "--" {
				sep = i
				break
			}
		}
		if sep < 0 || sep+3 != len(parts)-1 {
			return false
		}
		return cursorIsToklessHookBinary(parts[sep+1]) &&
			parts[sep+2] == "cursor-hook" && parts[sep+3] == "project-rules"
	}
	if len(parts) != 3 {
		return false
	}
	return cursorIsToklessHookBinary(parts[0]) &&
		parts[1] == "cursor-hook" && parts[2] == "project-rules"
}

func HasCursorProjectRulesHook() bool {
	for _, path := range cursorHooksFiles() {
		want := cursorProjectRulesHookCommandFor(cursorTargetBridge(path))
		if !hasCanonicalCursorProjectRulesHook(path, want) {
			return false
		}
	}
	return true
}

// hasCanonicalCursorProjectRulesHook requires exactly one owned project-rules
// entry per lifecycle event and requires it to match the canonical command.
func hasCanonicalCursorProjectRulesHook(path, want string) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return false
	}
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		v, ok := hooks.Get(event)
		if !ok {
			return false
		}
		entries, ok := v.([]any)
		if !ok {
			return false
		}
		owned, canonical := 0, 0
		for _, entry := range entries {
			if cursorProjectRulesHookEntryMatches(entry) {
				owned++
			}
			if cursorOwnedProjectRulesHookEntryFor(entry, want) {
				canonical++
			}
		}
		if owned != 1 || canonical != 1 {
			return false
		}
	}
	return true
}

// HasCursorProjectRulesHookOwned reports whether any Cursor hooks file holds a
// Tokless-owned project-rules hook, canonical or stale.
func HasCursorProjectRulesHookOwned() bool {
	for _, path := range cursorHooksFiles() {
		raw, ok := util.ReadFileSafe(path)
		if !ok {
			continue
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			continue
		}
		hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
		if !ok {
			continue
		}
		for _, event := range []string{"sessionStart", "workspaceOpen"} {
			v, ok := hooks.Get(event)
			if !ok {
				continue
			}
			entries, ok := v.([]any)
			if !ok {
				continue
			}
			for _, entry := range entries {
				if cursorProjectRulesHookEntryMatches(entry) {
					return true
				}
			}
		}
	}
	return false
}

func hasCursorProjectRulesHook(path string, match func(entry any) bool) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return false
	}
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		v, ok := hooks.Get(event)
		if !ok {
			return false
		}
		entries, ok := v.([]any)
		if !ok {
			return false
		}
		count := 0
		for _, entry := range entries {
			if match(entry) {
				count++
			}
		}
		if count != 1 {
			return false
		}
	}
	return true
}

func installCursorProjectRulesHook(path string) bool {
	raw, exists := util.ReadFileSafe(path)
	if exists && strings.TrimSpace(raw) != "" && hasJSONCComment(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil && exists && strings.TrimSpace(raw) != "" {
		return false
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	}
	hooksValue, found := cfg.Get("hooks")
	var hooks *util.OrderedMap
	if found {
		var ok bool
		hooks, ok = hooksValue.(*util.OrderedMap)
		if !ok {
			return false
		}
	} else {
		hooks = util.NewOrderedMap()
		cfg.Set("hooks", hooks)
	}
	command := cursorProjectRulesHookCommandFor(cursorTargetBridge(path))
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		v, found := hooks.Get(event)
		if found {
			if _, ok := v.([]any); !ok {
				return false
			}
		}
		entries, _ := v.([]any)
		kept := make([]any, 0, len(entries)+1)
		for _, entry := range entries {
			if !cursorProjectRulesHookEntryMatches(entry) {
				kept = append(kept, entry)
			}
		}
		e := util.NewOrderedMap()
		e.Set("command", command)
		kept = append(kept, e)
		hooks.Set(event, kept)
	}
	cfg.Set("version", 1)
	next := util.StringifyJSON(cfg)
	return next == raw || util.WriteFile(path, next) == nil
}

func InstallCursorProjectRulesHook() bool {
	paths := cursorHooksFiles()
	snapshots := cursorFileSnapshots(paths)
	for i, path := range paths {
		if !installCursorProjectRulesHook(path) {
			_ = restoreCursorFiles(snapshots[:i])
			return false
		}
	}
	return true
}

type CursorProjectRulesHookSnapshot struct {
	files []cursorProjectRulesHookFileSnapshot
}

type cursorProjectRulesHookFileSnapshot struct {
	path   string
	raw    string
	exists bool
}

func SnapshotCursorProjectRulesHook() (CursorProjectRulesHookSnapshot, error) {
	snapshot := CursorProjectRulesHookSnapshot{}
	for _, path := range cursorHooksFiles() {
		file := cursorProjectRulesHookFileSnapshot{path: path}
		if raw, ok := util.ReadFileSafe(path); ok {
			file.raw, file.exists = raw, true
		} else if _, err := os.Stat(path); err != nil && !os.IsNotExist(err) {
			return CursorProjectRulesHookSnapshot{}, err
		}
		snapshot.files = append(snapshot.files, file)
	}
	return snapshot, nil
}

func (snapshot CursorProjectRulesHookSnapshot) Restore() error {
	for _, file := range snapshot.files {
		if file.exists {
			if err := util.WriteFile(file.path, file.raw); err != nil {
				return err
			}
			continue
		}
		current, ok := util.ReadFileSafe(file.path)
		want := cursorProjectRulesHookCommandFor(cursorTargetBridge(file.path))
		if !ok || !hasCursorProjectRulesHook(file.path, func(entry any) bool { return cursorOwnedProjectRulesHookEntryFor(entry, want) }) {
			continue
		}
		if !removeCursorProjectRulesHook(file.path) {
			return fmt.Errorf("restore Cursor project-rules hook %s", file.path)
		}
		current, stillExists := util.ReadFileSafe(file.path)
		if stillExists && cursorProjectRulesHookScaffold(current) {
			if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func cursorProjectRulesHookScaffold(raw string) bool {
	cfg := util.TryParseJsonc(raw)
	if cfg == nil || cfg.Len() != 1 {
		return false
	}
	version, ok := cfg.Get("version")
	return ok && cursorVersionOne(version)
}

func removeCursorProjectRulesHook(path string) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return true
	}
	if strings.TrimSpace(raw) != "" && hasJSONCComment(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return true
	}
	changed := false
	for _, event := range []string{"sessionStart", "workspaceOpen"} {
		v, found := hooks.Get(event)
		if !found {
			continue
		}
		entries, ok := v.([]any)
		if !ok {
			return false
		}
		kept := make([]any, 0, len(entries))
		for _, entry := range entries {
			if cursorProjectRulesHookEntryMatches(entry) {
				changed = true
			} else {
				kept = append(kept, entry)
			}
		}
		if len(kept) == 0 {
			hooks.Delete(event)
		} else {
			hooks.Set(event, kept)
		}
	}
	if hooks.Len() == 0 {
		cfg.Delete("hooks")
	}
	if !changed {
		return true
	}
	return util.WriteFile(path, util.StringifyJSON(cfg)) == nil
}

func RemoveCursorProjectRulesHook() bool {
	paths := cursorHooksFiles()
	snapshots := cursorFileSnapshots(paths)
	for i, path := range paths {
		if !removeCursorProjectRulesHook(path) {
			_ = restoreCursorFiles(snapshots[:i])
			return false
		}
	}
	return true
}

func cursorVersionOne(v any) bool {
	return v == json.Number("1") || v == float64(1) || v == 1
}

func cursorRtkHookEntry() *util.OrderedMap {
	return cursorRtkHookEntryFor(cursorRtkHookCommand())
}
func cursorRtkHookEntryFor(command string) *util.OrderedMap {
	e := util.NewOrderedMap()
	e.Set("command", command)
	e.Set("matcher", "Shell")
	return e
}

func cursorRtkHookEntryMatches(v any) bool {
	return cursorRtkHookEntryMatchesFor(v, cursorRtkHookCommand())
}
func cursorRtkHookEntryMatchesFor(v any, want string) bool {
	e, ok := v.(*util.OrderedMap)
	if !ok || e.Len() != 2 {
		return false
	}
	command, commandOK := e.Get("command")
	matcher, matcherOK := e.Get("matcher")
	return commandOK && matcherOK && command == want && matcher == "Shell"
}

func cursorToklessLauncher(token string) bool {
	return util.IsToklessBinary(strings.Trim(token, `"'`))
}

func cursorOwnedRtkHookCommand(command string) bool {
	if command == "rtk hook cursor" {
		return true
	}
	if util.IsToklessCommand(command, "rtk-hook", "cursor") || util.IsToklessCommand(command, "rtk", "hook", "cursor") {
		return true
	}
	parts := util.SplitCommand(command)
	if len(parts) < 5 || strings.ToLower(filepath.Base(strings.ReplaceAll(parts[0], `\\`, `/`))) != "wsl.exe" {
		return false
	}
	separator := -1
	for i := 1; i < len(parts); i++ {
		if parts[i] == "--" {
			separator = i
			break
		}
	}
	return separator >= 1 && len(parts) == separator+5 && cursorToklessLauncher(parts[separator+1]) &&
		parts[separator+2] == "rtk" && parts[separator+3] == "hook" && parts[separator+4] == "cursor"
}

func cursorOwnedRtkHookEntryMatches(v any) bool {
	e, ok := v.(*util.OrderedMap)
	if !ok || e.Len() != 2 {
		return false
	}
	command, commandOK := e.Get("command")
	matcher, matcherOK := e.Get("matcher")
	commandString, stringOK := command.(string)
	return commandOK && matcherOK && stringOK && cursorOwnedRtkHookCommand(commandString) && matcher == "Shell"
}

// InstallCursorRtkHook writes Cursor's upstream RTK hook entry only.
func installCursorRtkHook(path string) bool {
	p := path
	command := cursorRtkHookCommandFor(cursorTargetBridge(path))
	raw, exists := util.ReadFileSafe(p)
	if exists && strings.TrimSpace(raw) != "" && hasJSONCComment(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil && exists && strings.TrimSpace(raw) != "" {
		return false
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	} else if version, found := cfg.Get("version"); found && !cursorVersionOne(version) {
		return false
	}
	hooksValue, found := cfg.Get("hooks")
	var hooks *util.OrderedMap
	if found {
		var ok bool
		hooks, ok = hooksValue.(*util.OrderedMap)
		if !ok {
			return false
		}
	} else {
		hooks = util.NewOrderedMap()
		cfg.Set("hooks", hooks)
	}
	v, found := hooks.Get("preToolUse")
	if found {
		if _, ok := v.([]any); !ok {
			return false
		}
	}
	entries, _ := v.([]any)
	kept := make([]any, 0, len(entries)+1)
	current := cursorRtkHookEntryFor(command)
	currentCount := 0
	for _, entry := range entries {
		if cursorRtkHookEntryMatchesFor(entry, command) {
			currentCount++
			continue
		}
		if cursorOwnedRtkHookEntryMatches(entry) {
			continue
		}
		kept = append(kept, entry)
	}
	if currentCount == 1 && len(kept)+1 == len(entries) {
		return true
	}
	kept = append(kept, current)
	// Cursor hook entries use plain JSON values so existing ordered config remains serializable.
	hooks.Set("preToolUse", kept)
	cfg.Set("version", 1)
	next := util.StringifyJSON(cfg)
	if next != raw {
		return util.WriteFile(p, next) == nil
	}
	return true
}

func InstallCursorRtkHook() bool {
	paths := cursorHooksFiles()
	snapshots := cursorFileSnapshots(paths)
	for i, path := range paths {
		if !installCursorRtkHook(path) {
			_ = restoreCursorFiles(snapshots[:i])
			return false
		}
	}
	return true
}

// RemoveCursorRtkHook removes only Cursor's exact upstream RTK hook entry.
func removeCursorRtkHook(path string) bool {
	p := path
	raw, ok := util.ReadFileSafe(p)
	if !ok {
		return true
	}
	if strings.TrimSpace(raw) != "" && hasJSONCComment(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	if version, found := cfg.Get("version"); found && !cursorVersionOne(version) {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return true
	}
	items, ok := hooks.Get("preToolUse")
	entries, ok := items.([]any)
	if !ok {
		return false
	}
	kept := make([]any, 0, len(entries))
	for _, entry := range entries {
		// Remove every tokless-owned variant, not only the exact current
		// command: a stale-path entry from before a tokless move is still
		// ours, and install already treats it that way.
		if cursorRtkHookEntryMatchesFor(entry, cursorRtkHookCommandFor(cursorTargetBridge(p))) ||
			cursorOwnedRtkHookEntryMatches(entry) {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) == len(entries) {
		return true
	}
	if len(kept) == 0 {
		hooks.Delete("preToolUse")
	} else {
		hooks.Set("preToolUse", kept)
	}
	if hooks.Len() == 0 {
		cfg.Delete("hooks")
	}
	if cfg.Len() == 0 {
		return os.Remove(p) == nil
	}
	return util.WriteFile(p, util.StringifyJSON(cfg)) == nil
}

func RemoveCursorRtkHook() bool {
	paths := cursorHooksFiles()
	snapshots := cursorFileSnapshots(paths)
	for i, path := range paths {
		if !removeCursorRtkHook(path) {
			_ = restoreCursorFiles(snapshots[:i])
			return false
		}
	}
	return true
}

func cursorPermission(path, key, want string, nested bool, remove bool) bool {
	raw, exists := util.ReadFileSafe(path)
	cfg := parseCursorPermissionConfig(raw, exists, !nested)
	if cfg == nil && exists && strings.TrimSpace(raw) != "" {
		return false
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	}
	root := cfg
	if nested {
		v, found := cfg.Get("permissions")
		if found {
			var ok bool
			root, ok = v.(*util.OrderedMap)
			if !ok {
				return false
			}
		} else {
			root = util.NewOrderedMap()
			cfg.Set("permissions", root)
		}
	}
	v, found := root.Get(key)
	items := []any{}
	if found {
		var ok bool
		items, ok = v.([]any)
		if !ok {
			return false
		}
		for _, item := range items {
			if _, ok := item.(string); !ok {
				return false
			}
		}
	}
	kept := make([]any, 0, len(items)+1)
	changed := false
	for _, item := range items {
		// Remove exactly one occurrence: Tokless added at most one grant,
		// so any duplicates are the user's and must survive unwire.
		if remove && !changed && item == want {
			changed = true
			continue
		}
		kept = append(kept, item)
	}
	if !remove {
		for _, item := range items {
			if item == want {
				return true
			}
		}
		kept = append(kept, want)
		changed = true
	}
	if !changed {
		return true
	}
	if len(kept) == 0 {
		root.Delete(key)
	} else {
		root.Set(key, kept)
	}
	if nested && root.Len() == 0 {
		cfg.Delete("permissions")
	}
	if !nested && cfg.Len() == 0 {
		return os.Remove(path) == nil
	}
	return util.WriteJSONC(path, raw, cfg) == nil
}

func parseCursorPermissionConfig(raw string, exists, allowJSONC bool) *util.OrderedMap {
	if !allowJSONC {
		var cfg util.OrderedMap
		if !exists || strings.TrimSpace(raw) == "" {
			return util.NewOrderedMap()
		}
		if strings.TrimSpace(raw)[0] != '{' {
			return nil
		}
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return nil
		}
		return &cfg
	}
	return util.TryParseJsonc(raw)
}

func ConfigureCursorRtkPermissions() bool {
	return configureCursorRtkPermissions(HasCursorRtkHook() || HasCursorRtkHookOwned())
}

// ConfigureCursorRtkPermissionsWithAdoption wires RTK permissions, treating a
// pre-existing unrecorded grant as Tokless-owned when the hook predated this wire.
func ConfigureCursorRtkPermissionsWithAdoption(adopt bool) bool {
	return configureCursorRtkPermissions(adopt)
}
func configureCursorRtkPermissions(adopt bool) bool {
	specs := make([]cursorPermissionSpec, 0, len(cursorPermissionsFiles())+1)
	for _, path := range cursorPermissionsFiles() {
		specs = append(specs, cursorPermissionSpec{path, "terminalAllowlist", "rtk", false})
	}
	for _, path := range cursorCLIConfigFiles() {
		specs = append(specs, cursorPermissionSpec{path, "allow", "Shell(rtk)", true})
	}
	return updateCursorPermissions(specs, false, adopt)
}

func ConfigureCursorMcpPermissions(toolID string) bool {
	return configureCursorMcpPermissions(toolID, CursorMcpHasAny(toolID))
}

// ConfigureCursorMcpPermissionsWithAdoption wires MCP permissions, treating a
// pre-existing unrecorded grant as Tokless-owned when the MCP entry predated this wire.
func ConfigureCursorMcpPermissionsWithAdoption(toolID string, adopt bool) bool {
	return configureCursorMcpPermissions(toolID, adopt)
}
func configureCursorMcpPermissions(toolID string, adopt bool) bool {
	specs := make([]cursorPermissionSpec, 0, len(cursorPermissionsFiles())+1)
	for _, path := range cursorPermissionsFiles() {
		specs = append(specs, cursorPermissionSpec{path, "mcpAllowlist", toolID + ":*", false})
	}
	for _, path := range cursorCLIConfigFiles() {
		specs = append(specs, cursorPermissionSpec{path, "allow", "Mcp(" + toolID + ":*)", true})
	}
	return updateCursorPermissions(specs, false, adopt)
}

func RemoveCursorMcpPermissions(toolID string) bool {
	return removeCursorMcpPermissions(toolID, CursorMcpHasAny(toolID))
}

// RemoveCursorMcpPermissionsWithAdoption unwires MCP permissions, treating an
// unrecorded grant as Tokless-owned when the MCP entry predated this unwire.
func RemoveCursorMcpPermissionsWithAdoption(toolID string, adopt bool) bool {
	return removeCursorMcpPermissions(toolID, adopt)
}
func removeCursorMcpPermissions(toolID string, adopt bool) bool {
	specs := make([]cursorPermissionSpec, 0, len(cursorPermissionsFiles())+1)
	for _, path := range cursorPermissionsFiles() {
		specs = append(specs, cursorPermissionSpec{path, "mcpAllowlist", toolID + ":*", false})
	}
	for _, path := range cursorCLIConfigFiles() {
		specs = append(specs, cursorPermissionSpec{path, "allow", "Mcp(" + toolID + ":*)", true})
	}
	return updateCursorPermissions(specs, true, adopt)
}

func HasCursorMcpPermissions(toolID string) bool {
	specs := make([]cursorPermissionSpec, 0, len(cursorPermissionsFiles())+1)
	for _, path := range cursorPermissionsFiles() {
		specs = append(specs, cursorPermissionSpec{path, "mcpAllowlist", toolID + ":*", false})
	}
	for _, path := range cursorCLIConfigFiles() {
		specs = append(specs, cursorPermissionSpec{path, "allow", "Mcp(" + toolID + ":*)", true})
	}
	return hasCursorPermissions(specs)
}

type cursorPermissionSpec struct {
	path, key, want string
	nested          bool
}

type cursorFileSnapshot struct {
	path, raw string
	exists    bool
}

func cursorFileSnapshots(paths []string) []cursorFileSnapshot {
	out := make([]cursorFileSnapshot, 0, len(paths))
	for _, path := range paths {
		raw, exists := util.ReadFileSafe(path)
		out = append(out, cursorFileSnapshot{path: path, raw: raw, exists: exists})
	}
	return out
}

func restoreCursorFiles(snapshots []cursorFileSnapshot) bool {
	ok := true
	for _, snapshot := range snapshots {
		if snapshot.exists {
			if err := util.WriteFile(snapshot.path, snapshot.raw); err != nil {
				ok = false
			}
		} else if err := os.Remove(snapshot.path); err != nil && !os.IsNotExist(err) {
			ok = false
		}
	}
	return ok
}

// cursorPermissionStash records, per permission surface, whether Tokless
// added the grant (true) or found it already present (false). Permission
// strings carry no ownership marker of their own, so without this record
// unwire cannot tell a Tokless grant from a pre-existing user grant and
// would delete the user's. Unrecorded grants are treated as the user's.
type cursorPermissionStash struct {
	Owned map[string]bool `json:"owned"`
}

func cursorPermissionStashPath() string {
	return filepath.Join(util.ToklessDataDir(), "cursor.permissions.stash.json")
}

func (spec cursorPermissionSpec) stashKey() string {
	return spec.path + "\x00" + spec.key + "\x00" + spec.want
}

func loadCursorPermissionStash() (cursorPermissionStash, bool) {
	stash := cursorPermissionStash{Owned: map[string]bool{}}
	raw, ok := util.ReadFileSafe(cursorPermissionStashPath())
	if !ok {
		return stash, !util.Exists(cursorPermissionStashPath())
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&stash); err != nil {
		return stash, false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return stash, false
	}
	if stash.Owned == nil {
		stash.Owned = map[string]bool{}
	}
	return stash, true
}

func saveCursorPermissionStash(stash cursorPermissionStash) bool {
	if len(stash.Owned) == 0 {
		err := os.Remove(cursorPermissionStashPath())
		return err == nil || os.IsNotExist(err)
	}
	raw, err := json.Marshal(stash)
	if err != nil {
		return false
	}
	return util.WriteFileMode(cursorPermissionStashPath(), string(raw)+"\n", 0o600) == nil
}

// cursorPermissionState reports whether want is present and whether the
// surface is well-formed enough to edit, mirroring cursorPermission's
// validation so callers can decide ownership before mutating anything.
func cursorPermissionState(path, key, want string, nested bool) (present, valid bool) {
	raw, exists := util.ReadFileSafe(path)
	if !exists && util.Exists(path) {
		return false, false
	}
	cfg := parseCursorPermissionConfig(raw, exists, !nested)
	if cfg == nil {
		return false, !exists || strings.TrimSpace(raw) == ""
	}
	root := cfg
	if nested {
		v, found := cfg.Get("permissions")
		if !found {
			return false, true
		}
		var ok bool
		root, ok = v.(*util.OrderedMap)
		if !ok {
			return false, false
		}
	}
	v, found := root.Get(key)
	if !found {
		return false, true
	}
	items, ok := v.([]any)
	if !ok {
		return false, false
	}
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return false, false
		}
		if s == want {
			present = true
		}
	}
	return present, true
}

func updateCursorPermissions(specs []cursorPermissionSpec, remove, adopt bool) bool {
	stash, ok := loadCursorPermissionStash()
	if !ok {
		util.L.Err("couldn't load Cursor permission stash " + cursorPermissionStashPath() + "; leaving permissions unchanged")
		return false
	}
	// Dedupe identical surfaces so decisions are made once per grant.
	unique := make([]cursorPermissionSpec, 0, len(specs))
	seenSpecs := map[string]bool{}
	for _, spec := range specs {
		if seenSpecs[spec.stashKey()] {
			continue
		}
		seenSpecs[spec.stashKey()] = true
		unique = append(unique, spec)
	}
	specs = unique
	// Once this tool has an ownership record, a newly added surface (for
	// example a bridge target enabled later) is not legacy: preserve any
	// unrecorded grant there instead of adopting it.
	for _, spec := range specs {
		if _, recorded := stash.Owned[spec.stashKey()]; recorded {
			adopt = false
			break
		}
	}

	type snapshot struct {
		path, raw string
		exists    bool
	}
	snapshots := make([]snapshot, 0, len(specs)+1)
	seen := map[string]bool{}
	for _, spec := range specs {
		if seen[spec.path] {
			continue
		}
		seen[spec.path] = true
		raw, exists := util.ReadFileSafe(spec.path)
		snapshots = append(snapshots, snapshot{spec.path, raw, exists})
	}
	stashRaw, stashExists := util.ReadFileSafe(cursorPermissionStashPath())
	snapshots = append(snapshots, snapshot{cursorPermissionStashPath(), stashRaw, stashExists})
	rollback := func() {
		for _, s := range snapshots {
			if s.exists {
				if s.path == cursorPermissionStashPath() {
					_ = util.WriteFileMode(s.path, s.raw, 0o600)
				} else {
					_ = util.WriteFile(s.path, s.raw)
				}
			} else {
				_ = os.Remove(s.path)
			}
		}
	}

	// Decide every surface before mutating any: a malformed surface must
	// leave all grants and records untouched.
	var apply []cursorPermissionSpec
	stashDirty := false
	for _, spec := range specs {
		present, valid := cursorPermissionState(spec.path, spec.key, spec.want, spec.nested)
		if !valid {
			return false
		}
		key := spec.stashKey()
		if !remove {
			if present {
				if _, recorded := stash.Owned[key]; !recorded {
					// A pre-existing Tokless artifact means this grant likely
					// came from an install that predates the ownership stash.
					stash.Owned[key] = adopt
					stashDirty = true
				}
			} else {
				stash.Owned[key] = true
				stashDirty = true
				apply = append(apply, spec)
			}
			continue
		}
		owned, recorded := stash.Owned[key]
		if !recorded {
			if adopt && present {
				apply = append(apply, spec)
			}
			continue // unrecorded grant: only legacy adoption may remove it
		}
		delete(stash.Owned, key)
		stashDirty = true
		if owned && present {
			apply = append(apply, spec)
		}
	}

	applyConfigs := func() bool {
		for _, spec := range apply {
			if !cursorPermission(spec.path, spec.key, spec.want, spec.nested, remove) {
				return false
			}
		}
		return true
	}
	// Order matters on crash: wiring writes configs before the record, so a
	// crash in between leaves an unrecorded grant; unwire preserves it unless
	// the Tokless artifact still exists and triggers legacy adoption. Unwiring
	// clears the record first so a leftover grant is preserved rather than a
	// stale record deleting a later user grant.
	if remove && stashDirty && !saveCursorPermissionStash(stash) {
		rollback()
		return false
	}
	if !applyConfigs() {
		rollback()
		return false
	}
	if !remove && stashDirty && !saveCursorPermissionStash(stash) {
		rollback()
		return false
	}
	return true
}

func hasCursorPermissions(specs []cursorPermissionSpec) bool {
	for _, spec := range specs {
		if !cursorPermissionPresent(spec.path, spec.key, spec.want, spec.nested) {
			return false
		}
	}
	return true
}

func cursorPermissionPresent(path, key, want string, nested bool) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	cfg := parseCursorPermissionConfig(raw, true, !nested)
	if cfg == nil {
		return false
	}
	root := cfg
	if nested {
		v, ok := cfg.Get("permissions")
		if !ok {
			return false
		}
		root, ok = v.(*util.OrderedMap)
		if !ok {
			return false
		}
	}
	v, ok := root.Get(key)
	if !ok {
		return false
	}
	items, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func RemoveCursorRtkPermissions() bool {
	return removeCursorRtkPermissions(HasCursorRtkHook() || HasCursorRtkHookOwned())
}

// RemoveCursorRtkPermissionsWithAdoption unwires RTK permissions, treating an
// unrecorded grant as Tokless-owned when the hook predated this unwire.
func RemoveCursorRtkPermissionsWithAdoption(adopt bool) bool {
	return removeCursorRtkPermissions(adopt)
}
func removeCursorRtkPermissions(adopt bool) bool {
	specs := make([]cursorPermissionSpec, 0, len(cursorPermissionsFiles())+1)
	for _, path := range cursorPermissionsFiles() {
		specs = append(specs, cursorPermissionSpec{path, "terminalAllowlist", "rtk", false})
	}
	for _, path := range cursorCLIConfigFiles() {
		specs = append(specs, cursorPermissionSpec{path, "allow", "Shell(rtk)", true})
	}
	return updateCursorPermissions(specs, true, adopt)
}

func HasCursorRtkPermissions() bool {
	specs := make([]cursorPermissionSpec, 0, len(cursorPermissionsFiles())+1)
	for _, path := range cursorPermissionsFiles() {
		specs = append(specs, cursorPermissionSpec{path, "terminalAllowlist", "rtk", false})
	}
	for _, path := range cursorCLIConfigFiles() {
		specs = append(specs, cursorPermissionSpec{path, "allow", "Shell(rtk)", true})
	}
	return hasCursorPermissions(specs)
}

func cursorMcpMapReadKey(cfg *util.OrderedMap, key string) (*util.OrderedMap, bool) {
	v, ok := cfg.Get(key)
	m, mok := v.(*util.OrderedMap)
	return m, ok && mok
}

func HasCursorRtkHook() bool {
	for _, path := range cursorHooksFiles() {
		want := cursorRtkHookCommandFor(cursorTargetBridge(path))
		if !hasCursorRtkHook(path, func(entry any) bool { return cursorRtkHookEntryMatchesFor(entry, want) }) {
			return false
		}
	}
	return true
}

// HasCursorRtkHookOwned reports whether any Cursor hooks file holds a tokless-owned rtk hook.
func HasCursorRtkHookOwned() bool {
	for _, path := range cursorHooksFiles() {
		if hasCursorRtkHook(path, cursorOwnedRtkHookEntryMatches) {
			return true
		}
	}
	return false
}

func hasCursorRtkHook(path string, match func(entry any) bool) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	version, ok := cfg.Get("version")
	if !ok || !cursorVersionOne(version) {
		return false
	}
	hooks, ok := cursorMcpMapReadKey(cfg, "hooks")
	if !ok {
		return false
	}
	items, ok := hooks.Get("preToolUse")
	entries, ok := items.([]any)
	if !ok {
		return false
	}
	for _, entry := range entries {
		if match(entry) {
			return true
		}
	}
	return false
}

// cursorDetectRoot is used by tests to keep probes out of the real filesystem.
var cursorDetectRoot string

func cursorRootPath(path string) string {
	if cursorDetectRoot == "" {
		return path
	}
	return filepath.Join(cursorDetectRoot, filepath.FromSlash(strings.TrimPrefix(path, "/")))
}

func cursorDesktopPaths() []string {
	switch goosForDetect {
	case "windows":
		var paths []string
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			paths = append(paths, filepath.Join(d, "Programs", "cursor", "Cursor.exe"))
		}
		if d := os.Getenv("ProgramFiles"); d != "" {
			paths = append(paths, filepath.Join(d, "cursor", "Cursor.exe"))
		}
		return paths
	case "darwin":
		return []string{cursorRootPath("/Applications/Cursor.app"), cursorRootPath("/Applications/Cursor Nightly.app")}
	case "linux":
		return []string{
			filepath.Join(util.Home(), ".local", "share", "applications", "cursor.desktop"),
			cursorRootPath("/usr/local/share/applications/cursor.desktop"),
			cursorRootPath("/usr/share/applications/cursor.desktop"),
		}
	default:
		return nil
	}
}

func cursorDesktopFileValid(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	typeApplication, nameCursor, execCursor := false, false, false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "Type=Application" {
			typeApplication = true
		}
		if strings.HasPrefix(line, "Name=") && strings.Contains(strings.ToLower(line[5:]), "cursor") {
			nameCursor = true
		}
		if strings.HasPrefix(line, "Exec=") {
			for _, token := range strings.Fields(line[5:]) {
				token = strings.Trim(token, `"'`)
				if strings.Contains(strings.ToLower(filepath.Base(token)), "cursor") {
					execCursor = true
					break
				}
			}
		}
	}
	return typeApplication && nameCursor && execCursor
}

func cursorMacAppValid(path string) bool {
	if !util.Exists(path) {
		return false
	}
	plist := filepath.Join(path, "Contents", "Info.plist")
	raw, err := os.ReadFile(plist)
	if err != nil {
		return true // App bundle path is official; plist is an optional confirmation.
	}
	return strings.Contains(string(raw), "com.todesktop.230313mzl4w4u92") ||
		strings.Contains(string(raw), "co.anysphere.cursor.nightly")
}

func cursorDesktopInstalled() bool {
	if util.WindowsCursorHomeFromWSL() != "" {
		return true
	}
	for _, p := range cursorDesktopPaths() {
		switch goosForDetect {
		case "linux":
			if cursorDesktopFileValid(p) {
				return true
			}
		case "darwin":
			if cursorMacAppValid(p) {
				return true
			}
		default:
			if util.Exists(p) {
				return true
			}
		}
	}
	return false
}
func cursorKnownBinDirs() []string {
	dirs := []string{filepath.Join(util.Home(), ".local", "bin")}
	if goosForDetect == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs,
				filepath.Join(local, "Programs", "cursor"),
				filepath.Join(local, "Programs", "Cursor", "resources", "app", "bin"),
			)
		}
		dirs = append(dirs, filepath.Join(util.Home(), ".cursor", "bin"))
	}
	return dirs
}

func cursorCLIPath() string {
	for _, name := range []string{"cursor-agent", "agent"} {
		if bin := util.FindBinary(name, cursorKnownBinDirs()); bin != "" {
			return bin
		}
	}
	return ""
}
func cursorCLIIsCursor() bool {
	bin := cursorCLIPath()
	if bin == "" {
		return false
	}
	var wg sync.WaitGroup
	var versionHit, helpHit bool
	wg.Add(2)
	go func() {
		defer wg.Done()
		versionHit = cursorProbeHasCursor(bin, "--version")
	}()
	go func() {
		defer wg.Done()
		helpHit = cursorProbeHasCursor(bin, "--help")
	}()
	wg.Wait()
	return versionHit || helpHit
}

// cursorProbeTimeout bounds the cursor-agent detection probes: the first
// binary named cursor-agent or the generic `agent` on PATH may be a foreign
// program that hangs, so detection must not block on it indefinitely.
var cursorProbeTimeout = 5 * time.Second

func cursorProbeHasCursor(bin, arg string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), cursorProbeTimeout)
	defer cancel()
	result := util.Run(bin, []string{arg}, util.RunOptions{Capture: true, Quiet: true, Ctx: ctx})
	return strings.Contains(strings.ToLower(result.Stdout+"\n"+result.Stderr), "cursor")
}

var cursor = &core.AgentManifest{ID: "cursor", Label: "Cursor", Homepage: "https://www.cursor.com", CLIBin: "agent", ConfigDir: cursorConfigDir, Detect: func() core.Detection {
	cli := cursorCLIIsCursor()
	desktop := cursorDesktopInstalled()
	config := os.Getenv("TOKLESS_TEST") == "1" && util.Exists(cursorConfigDir())
	switch {
	case cli && desktop:
		return core.Detection{Installed: true, Source: "cli+desktop"}
	case cli:
		return core.Detection{Installed: true, Source: "cli"}
	case desktop:
		return core.Detection{Installed: true, Source: "desktop"}
	case config:
		return core.Detection{Installed: true, Source: "config"}
	default:
		return core.Detection{}
	}
}}
