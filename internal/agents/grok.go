package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func grokDir() string {
	if dir := os.Getenv("GROK_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(util.Home(), ".grok")
}

func grokConfigFile() string { return filepath.Join(grokDir(), "config.toml") }

func GrokInstructionsFile() string { return filepath.Join(grokDir(), "rules", "AGENTS.md") }

func GrokConfigFile() string { return grokConfigFile() }

var grok = &core.AgentManifest{
	ID:        "grok",
	Label:     "Grok",
	Homepage:  "https://x.ai/grok",
	CLIBin:    "grok",
	ConfigDir: func() string { return grokDir() },
	Detect: func() core.Detection {
		return detectAgent("grok", grokDir(), []string{filepath.Join(grokDir(), "bin")}, nil)
	},
}

// grokMcpStash records, per tool, whether wiring removed the tool from the
// user's root disabled_mcp_servers list, so unwire can restore that entry
// instead of silently leaving the server enabled-by-absence.
type grokMcpStash struct {
	DisabledRemoved map[string]bool `json:"disabled_removed"`
}

func grokMcpStashPath() string {
	return filepath.Join(util.ToklessDataDir(), "grok.mcp.stash.json")
}

func loadGrokMcpStash() (grokMcpStash, bool) {
	stash := grokMcpStash{DisabledRemoved: map[string]bool{}}
	raw, ok := util.ReadFileSafe(grokMcpStashPath())
	if !ok {
		if util.Exists(grokMcpStashPath()) {
			return stash, false
		}
		return stash, true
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
	if stash.DisabledRemoved == nil {
		stash.DisabledRemoved = map[string]bool{}
	}
	return stash, true
}

func saveGrokMcpStash(stash grokMcpStash) error {
	if len(stash.DisabledRemoved) == 0 {
		if err := os.Remove(grokMcpStashPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(stash)
	if err != nil {
		return err
	}
	return util.WriteFileMode(grokMcpStashPath(), string(raw)+"\n", 0o600)
}

// ConfigureGrokMcp upserts a native Grok MCP server block in config.toml.
func ConfigureGrokMcp(toolID string) (changed bool, file string, err error) {
	if toolID == "headroom" {
		return false, grokConfigFile(), fmt.Errorf("Headroom is HTTP proxy-only; MCP wiring is disabled")
	}
	stash, ok := loadGrokMcpStash()
	if !ok {
		return false, grokConfigFile(), fmt.Errorf("malformed Grok MCP stash %s; refusing to wire", grokMcpStashPath())
	}
	raw, _ := util.ReadFileSafe(grokConfigFile())
	command, args, _, _ := grokMcpFields(raw, toolID)
	if grokMcpTablePresent(raw, toolID) && !grokMcpTableOwned(raw, toolID) && !upstreamCodegraphArgv(toolID, append([]string{command}, args...)) {
		return false, grokConfigFile(), fmt.Errorf("mcp %s: foreign entry present; refusing to overwrite", toolID)
	}
	var spawn util.McpSpawn
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("grok", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	} else {
		spawn = util.McpSpawnForAgent("grok", toolID)
	}
	block := util.NewTomlBlock("mcp_servers." + toolID)
	block.Set("command", spawn.Command)
	block.Set("args", spawn.Args)
	block.Set("enabled", true)
	next := util.UpsertBlock(raw, block, true)
	enabled := grokEnableMcp(next, toolID)
	removedFromDisabled := enabled != next
	next = enabled
	if next == raw {
		return false, grokConfigFile(), nil
	}
	// Record the disabled-list removal before touching the config: a crash
	// after this point leaves a stash unwire can still honour, whereas the
	// reverse order would lose the user's disabled entry unrecorded. An
	// existing record is kept, so idempotent re-wires (tool no longer in
	// the list) never clear it.
	stashWritten := false
	if removedFromDisabled && !stash.DisabledRemoved[toolID] {
		stash.DisabledRemoved[toolID] = true
		if err := saveGrokMcpStash(stash); err != nil {
			return false, grokConfigFile(), err
		}
		stashWritten = true
	}
	if err := util.WriteFile(grokConfigFile(), next); err != nil {
		if stashWritten {
			delete(stash.DisabledRemoved, toolID)
			_ = saveGrokMcpStash(stash)
		}
		return false, grokConfigFile(), err
	}
	return true, grokConfigFile(), nil
}

func RemoveGrokMcp(toolID string) (bool, error) {
	stash, ok := loadGrokMcpStash()
	if !ok {
		return false, fmt.Errorf("malformed Grok MCP stash %s; refusing to unwire", grokMcpStashPath())
	}
	raw, ok := util.ReadFileSafe(grokConfigFile())
	if !ok {
		// The config itself is gone; there is no disabled list left to
		// restore into, so the record is moot and must not resurrect the
		// entry into a future config.
		if stash.DisabledRemoved[toolID] {
			delete(stash.DisabledRemoved, toolID)
			if err := saveGrokMcpStash(stash); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if grokMcpTablePresent(raw, toolID) && !grokMcpTableOwned(raw, toolID) {
		return false, fmt.Errorf("mcp %s: foreign entry present; refusing to remove", toolID)
	}
	next := util.RemoveBlock(raw, "mcp_servers."+toolID)
	if stash.DisabledRemoved[toolID] {
		restored, ok := grokDisableMcp(next, toolID)
		if !ok {
			return false, fmt.Errorf("cannot restore disabled_mcp_servers in %s; leaving Grok MCP wiring untouched", grokConfigFile())
		}
		next = restored
	}
	if next == raw && !stash.DisabledRemoved[toolID] {
		return false, nil
	}
	if next != raw {
		if err := util.WriteFile(grokConfigFile(), next); err != nil {
			return false, err
		}
	}
	hadRecord := stash.DisabledRemoved[toolID]
	if hadRecord {
		delete(stash.DisabledRemoved, toolID)
		if err := saveGrokMcpStash(stash); err != nil {
			// Config is already restored; a repeated unwire is idempotent
			// and retries clearing the record.
			return true, err
		}
	}
	return next != raw || hadRecord, nil
}

// grokDisableMcp re-adds toolID to the root disabled_mcp_servers list,
// creating the key when absent. It reports false when an existing root
// disabled_mcp_servers value cannot be parsed, so callers refuse rather
// than clobber it.
func grokDisableMcp(raw, toolID string) (string, bool) {
	start, end, servers, ok := grokDisabledServers(raw)
	if ok {
		for _, server := range servers {
			if server == toolID {
				return raw, true
			}
		}
		encoded, _ := json.Marshal(append(servers, toolID))
		return raw[:start] + "disabled_mcp_servers = " + string(encoded) + "\n" + raw[end:], true
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			break
		}
		if key, _, found := strings.Cut(trimmed, "="); found && strings.TrimSpace(key) == "disabled_mcp_servers" {
			return "", false
		}
	}
	encoded, _ := json.Marshal([]string{toolID})
	line := "disabled_mcp_servers = " + string(encoded) + "\n"
	if raw == "" {
		return line, true
	}
	return line + raw, true
}

// grokMcpTableOwned ignores enabled/disabled-list state: shape only. A present
// but unparseable table is foreign (fail closed).
func grokMcpTableOwned(raw, toolID string) bool {
	command, args, _, ok := grokMcpFields(raw, toolID)
	if !ok || !util.IsToklessBinary(command) {
		return false
	}
	switch toolID {
	case "codegraph":
		return grokCodegraphArgs(args)
	case "context-mode":
		return grokContextModeArgs(args)
	case "projectmem":
		return grokProjectmemArgs(args)
	}
	return false
}

func grokMcpTablePresent(raw, toolID string) bool {
	header := "mcp_servers." + toolID
	for _, line := range strings.Split(raw, "\n") {
		if table, ok := grokTomlTable(strings.TrimSpace(line)); ok && table == header {
			return true
		}
	}
	return false
}

func GrokMcpHas(toolID string) bool {
	raw, ok := util.ReadFileSafe(grokConfigFile())
	command, args, enabled, ok := grokMcpFields(raw, toolID)
	return ok && enabled && !grokMcpDisabled(raw, toolID) && util.IsToklessBinary(command) && toolID == "codegraph" &&
		grokCodegraphArgs(args)
}

// GrokContextModeMcpHas reports whether Context Mode uses Tokless's bounded MCP proxy.
func GrokContextModeMcpHas() bool {
	raw, ok := util.ReadFileSafe(grokConfigFile())
	command, args, enabled, ok := grokMcpFields(raw, "context-mode")
	return ok && enabled && !grokMcpDisabled(raw, "context-mode") && util.IsToklessBinary(command) && grokContextModeArgs(args) && util.ContextModeFlagsCurrent("grok", args)
}

// GrokProjectmemMcpHas reports whether projectmem uses Tokless's bounded MCP proxy.
func GrokProjectmemMcpHas() bool {
	raw, ok := util.ReadFileSafe(grokConfigFile())
	command, args, enabled, ok := grokMcpFields(raw, "projectmem")
	return ok && enabled && !grokMcpDisabled(raw, "projectmem") && util.IsToklessBinary(command) && grokProjectmemArgs(args)
}

func grokProjectmemArgs(args []string) bool {
	command, tail, ok := grokMcpCommand(args, []string{"run-mcp", "--tool", "projectmem"})
	return ok && len(tail) == 0 && grokCommandName(command, "pjm-mcp")
}

func grokMcpDisabled(raw, toolID string) bool {
	_, _, servers, ok := grokDisabledServers(raw)
	if !ok {
		return false
	}
	for _, server := range servers {
		if server == toolID {
			return true
		}
	}
	return false
}

func grokCodegraphArgs(args []string) bool {
	command, tail, ok := grokMcpCommand(args, []string{"run-mcp", "--agent", "grok"})
	if !ok {
		return false
	}
	if len(tail) == 2 {
		return grokCommandName(command, "codegraph") && tail[0] == "serve" && tail[1] == "--mcp"
	}
	return len(tail) == 4 && grokCommandName(command, "npx") && tail[0] == "--no-install" &&
		tail[1] == "@colbymchenry/codegraph" && tail[2] == "serve" && tail[3] == "--mcp"
}

func grokContextModeArgs(args []string) bool {
	args = util.StripContextModeFlags(args)
	command, tail, ok := grokMcpCommand(args, []string{"run-mcp", "--context-mode"})
	if !ok {
		return false
	}
	if len(tail) == 0 {
		return grokCommandName(command, "context-mode")
	}
	return len(tail) == 2 && grokCommandName(command, "npx") &&
		tail[0] == "--no-install" && tail[1] == "context-mode"
}

// grokMcpCommand accepts direct commands or Tokless's Windows cmd /c wrapper.
func grokMcpCommand(args, prefix []string) (string, []string, bool) {
	if len(args) <= len(prefix) {
		return "", nil, false
	}
	for i, want := range prefix {
		if args[i] != want {
			return "", nil, false
		}
	}
	command, tail := args[len(prefix)], args[len(prefix)+1:]
	if command == "cmd" && len(tail) >= 2 && tail[0] == "/c" {
		return tail[1], tail[2:], true
	}
	return command, tail, true
}

func grokCommandName(command, name string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, "\\", "/")))
	return base == name || base == name+".exe" || base == name+".cmd" || base == name+".bat"
}

// grokMcpFields reads command, args, and enabled from exactly one MCP TOML table.
func grokMcpFields(raw, name string) (string, []string, bool, bool) {
	header := "mcp_servers." + name
	inside, commandSet, argsSet, enabledSet := false, false, false, false
	var command string
	var args []string
	var enabled bool
	lines := strings.Split(raw, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if table, ok := grokTomlTable(trimmed); ok {
			if inside {
				break
			}
			inside = table == header
			continue
		}
		if !inside || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "command":
			if commandSet {
				return "", nil, false, false
			}
			var parsed bool
			command, parsed = grokTomlString(grokTomlValue(value))
			if !parsed {
				return "", nil, false, false
			}
			commandSet = true
		case "args":
			if argsSet {
				return "", nil, false, false
			}
			value, i = grokTomlArray(value, lines, i)
			var parsed bool
			args, parsed = grokTomlStrings(value)
			if !parsed {
				return "", nil, false, false
			}
			argsSet = true
		case "enabled":
			if enabledSet {
				return "", nil, false, false
			}
			enabled, enabledSet = grokTomlValue(value) == "true", true
		}
	}
	return command, args, enabled, inside && commandSet && argsSet
}

// grokTomlArray collects a TOML string array, including native multiline args.
func grokTomlArray(value string, lines []string, i int) (string, int) {
	value = grokTomlValue(value)
	for !strings.Contains(value, "]") && i+1 < len(lines) {
		i++
		value += "\n" + grokTomlValue(lines[i])
	}
	return value, i
}

// grokEnableMcp removes one native root disabled_mcp_servers entry.
func grokEnableMcp(raw, toolID string) string {
	start, end, servers, ok := grokDisabledServers(raw)
	if !ok {
		return raw
	}
	kept := servers[:0]
	for _, server := range servers {
		if server != toolID {
			kept = append(kept, server)
		}
	}
	if len(kept) == len(servers) {
		return raw
	}
	if len(kept) == 0 {
		return raw[:start] + raw[end:]
	}
	encoded, _ := json.Marshal(kept)
	return raw[:start] + "disabled_mcp_servers = " + string(encoded) + "\n" + raw[end:]
}

// grokDisabledServers extracts only root disabled_mcp_servers, before tables.
func grokDisabledServers(raw string) (int, int, []string, bool) {
	lines := strings.SplitAfter(raw, "\n")
	offset := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			break
		}
		key, value, found := strings.Cut(trimmed, "=")
		if !found || strings.TrimSpace(key) != "disabled_mcp_servers" {
			offset += len(line)
			continue
		}
		start, end := offset, offset+len(line)
		value = grokTomlValue(value)
		for !strings.Contains(value, "]") && i+1 < len(lines) {
			i++
			value += "\n" + grokTomlValue(lines[i])
			end += len(lines[i])
		}
		value = strings.Replace(value, ",]", "]", 1)
		value = strings.Replace(value, ",\n]", "\n]", 1)
		var servers []string
		if err := json.Unmarshal([]byte(value), &servers); err != nil {
			return 0, 0, nil, false
		}
		return start, end, servers, true
	}
	return 0, 0, nil, false
}

func grokTomlTable(line string) (string, bool) {
	line = grokTomlValue(line)
	if !strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]") {
		return "", false
	}
	return strings.TrimSpace(line[1 : len(line)-1]), true
}

func grokTomlValue(value string) string {
	quoted, escaped := false, false
	for i, r := range value {
		if r == '"' && !escaped {
			quoted = !quoted
		}
		if r == '#' && !quoted {
			return strings.TrimSpace(value[:i])
		}
		escaped = r == '\\' && !escaped
		if r != '\\' {
			escaped = false
		}
	}
	return strings.TrimSpace(value)
}

func grokTomlString(value string) (string, bool) {
	var parsed string
	if err := json.Unmarshal([]byte(value), &parsed); err != nil {
		return "", false
	}
	return parsed, true
}

func grokTomlStrings(value string) ([]string, bool) {
	var args []string
	value = strings.TrimSpace(value)
	value = strings.Replace(value, ",]", "]", 1)
	value = strings.Replace(value, ",\n]", "\n]", 1)
	if err := json.Unmarshal([]byte(value), &args); err != nil {
		return nil, false
	}
	return args, true
}

// --- rtk PreToolUse hook ---

const grokRtkHookFile = "tokless-rtk.json"
const grokCodegraphSessionHookFile = "tokless-codegraph-session.json"

type grokRtkCommandHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type grokRtkPreToolUse struct {
	Hooks []grokRtkCommandHook `json:"hooks"`
}

type grokRtkHook struct {
	Hooks struct {
		PreToolUse []grokRtkPreToolUse `json:"PreToolUse"`
	} `json:"hooks"`
}

func grokRtkHookPath() string {
	return filepath.Join(grokDir(), "hooks", grokRtkHookFile)
}

func GrokRtkHookPath() string { return grokRtkHookPath() }

func grokCodegraphSessionHookPath() string {
	return filepath.Join(grokDir(), "hooks", grokCodegraphSessionHookFile)
}

// grokHookFileOwned reports whether raw is exactly the managed hook shape:
// one event, one group, one command hook invoking tokless with args, and no
// extra fields anywhere. Anything else at the managed path is foreign user
// content and must be neither overwritten nor deleted. A stale tokless
// executable path still counts as owned so installs can refresh it.
func grokHookFileOwned(raw, event string, timeout int, args ...string) bool {
	var payload struct {
		Hooks map[string][]grokRtkPreToolUse `json:"hooks"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return false
	}
	if len(payload.Hooks) != 1 {
		return false
	}
	groups, ok := payload.Hooks[event]
	if !ok || len(groups) != 1 || len(groups[0].Hooks) != 1 {
		return false
	}
	hook := groups[0].Hooks[0]
	return hook.Type == "command" && hook.Timeout == timeout &&
		toklessManagedCommand(hook.Command, args...)
}

func writeGrokHookFile(path, content, event string, timeout int, args ...string) error {
	if raw, ok := util.ReadFileSafe(path); ok {
		if raw == content {
			return nil
		}
		if !grokHookFileOwned(raw, event, timeout, args...) {
			return fmt.Errorf("refusing to overwrite foreign Grok hook file %s", path)
		}
	} else if util.Exists(path) {
		return fmt.Errorf("refusing to overwrite unreadable Grok hook file %s", path)
	}
	return util.WriteFile(path, content)
}

func removeGrokHookFile(path, event string, timeout int, args ...string) {
	raw, ok := util.ReadFileSafe(path)
	if !ok || !grokHookFileOwned(raw, event, timeout, args...) {
		return
	}
	_ = os.Remove(path)
}

// InstallGrokRtkHook writes ~/.grok/hooks/tokless-rtk.json.
func InstallGrokRtkHook() error {
	command := toklessCommand("rtk-hook", "grok")
	if command == "" {
		return errNoStableTokless
	}
	payload := grokRtkHook{}
	payload.Hooks.PreToolUse = []grokRtkPreToolUse{{Hooks: []grokRtkCommandHook{{
		Type: "command", Command: command, Timeout: 10,
	}}}}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return writeGrokHookFile(grokRtkHookPath(), string(raw)+"\n", "PreToolUse", 10, "rtk-hook", "grok")
}

// RemoveGrokRtkHook removes ~/.grok/hooks/tokless-rtk.json when it still
// holds the managed hook; foreign content at that path is preserved.
func RemoveGrokRtkHook() {
	removeGrokHookFile(grokRtkHookPath(), "PreToolUse", 10, "rtk-hook", "grok")
}

// HasGrokRtkHook reports whether the managed rtk hook file is present.
func HasGrokRtkHook() bool { return grokRtkHookHas(false) }

// HasGrokRtkHookCanonical reports whether the managed rtk hook runs the command install writes now.
func HasGrokRtkHookCanonical() bool { return grokRtkHookHas(true) }

func grokRtkHookHas(canonical bool) bool {
	raw, ok := util.ReadFileSafe(grokRtkHookPath())
	if !ok {
		return false
	}
	var payload grokRtkHook
	if json.Unmarshal([]byte(raw), &payload) != nil || len(payload.Hooks.PreToolUse) != 1 {
		return false
	}
	hooks := payload.Hooks.PreToolUse[0].Hooks
	return len(hooks) == 1 && hooks[0].Type == "command" &&
		toklessHookMatches(hooks[0].Command, canonical, "rtk-hook", "grok") && hooks[0].Timeout == 10
}

type grokSessionStartHook struct {
	Hooks struct {
		SessionStart []grokRtkPreToolUse `json:"SessionStart"`
	} `json:"hooks"`
}

// InstallGrokCodegraphSessionHook writes the Grok SessionStart bootstrap hook.
func InstallGrokCodegraphSessionHook() error {
	command := toklessCommand("grok-hook", "session-start")
	if command == "" {
		return errNoStableTokless
	}
	payload := grokSessionStartHook{}
	payload.Hooks.SessionStart = []grokRtkPreToolUse{{Hooks: []grokRtkCommandHook{{
		Type: "command", Command: command, Timeout: 120,
	}}}}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return writeGrokHookFile(grokCodegraphSessionHookPath(), string(raw)+"\n", "SessionStart", 120, "grok-hook", "session-start")
}

// HasGrokCodegraphSessionHook validates the managed Grok SessionStart hook.
func HasGrokCodegraphSessionHook() bool {
	raw, ok := util.ReadFileSafe(grokCodegraphSessionHookPath())
	if !ok {
		return false
	}
	var payload grokSessionStartHook
	if json.Unmarshal([]byte(raw), &payload) != nil || len(payload.Hooks.SessionStart) != 1 {
		return false
	}
	hooks := payload.Hooks.SessionStart[0].Hooks
	return len(hooks) == 1 && hooks[0].Type == "command" &&
		toklessManagedCommand(hooks[0].Command, "grok-hook", "session-start") && hooks[0].Timeout == 120
}

// RemoveGrokCodegraphSessionHook removes the managed Grok SessionStart hook;
// foreign content at that path is preserved.
func RemoveGrokCodegraphSessionHook() {
	removeGrokHookFile(grokCodegraphSessionHookPath(), "SessionStart", 120, "grok-hook", "session-start")
}
