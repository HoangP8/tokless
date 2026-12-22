package agents

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// --- paths ---

func droidDir() string {
	return filepath.Join(util.Home(), ".factory")
}

func droidHooksFile() string {
	return filepath.Join(droidDir(), "hooks.json")
}

func DroidRtkHooksFile() string { return droidHooksFile() }

func droidMcpFile() string {
	return filepath.Join(droidDir(), "mcp.json")
}

func droidInstructionsFile() string {
	return filepath.Join(droidDir(), "AGENTS.md")
}

// --- detection ---

func droidKnownBinDirs() []string {
	if goosForDetect == "windows" {
		dirs := []string{
			filepath.Join(util.Home(), ".factory", "bin"),
			filepath.Join(util.Home(), ".local", "bin"),
		}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "factory", "bin"))
		}
		return dirs
	}
	return []string{
		filepath.Join(util.Home(), ".factory", "bin"),
		filepath.Join(util.Home(), ".local", "bin"),
	}
}

func droidDesktopPaths() []string {
	switch goosForDetect {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return []string{filepath.Join(local, "Programs", "Factory", "Factory.exe")}
		}
		return nil
	case "darwin":
		return []string{"/Applications/Factory.app"}
	default:
		return []string{"/usr/bin/factory"}
	}
}

// --- agent manifest ---

func init() {
	core.RegisterAgent(droid)
}

var droid = &core.AgentManifest{
	ID:        "droid",
	Label:     "Factory Droid",
	Homepage:  "https://factory.ai",
	CLIBin:    "droid",
	ConfigDir: func() string { return droidDir() },
	Detect: func() core.Detection {
		return detectAgent("droid", droidDir(), droidKnownBinDirs(), droidDesktopPaths())
	},
}

// --- MCP management ---

var droidEnabledTools = map[string][]string{
	"codegraph":    CodegraphDroidToolNames,
	"context-mode": ContextModeDroidToolNames,
	"projectmem":   ProjectmemMcpToolNames,
}

func ConfigureDroidMcp(toolID string) (changed bool, file string) {
	var spawn util.McpSpawn
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("droid", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	} else {
		spawn = util.McpSpawnForAgent("droid", toolID)
	}

	f := droidMcpFile()
	_ = util.EnsureDir(filepath.Dir(f))
	raw, exists := util.ReadFileSafe(f)
	if !exists && util.Exists(f) {
		return false, f
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return false, f
		}
		cfg = util.NewOrderedMap()
	}
	servers, ok := mapChild(cfg, "mcpServers")
	if !ok {
		if _, exists := cfg.Get("mcpServers"); exists {
			return false, f
		}
		servers = util.NewOrderedMap()
		cfg.Set("mcpServers", servers)
	}

	entry := util.NewOrderedMap()
	entry.Set("command", spawn.Command)
	if len(spawn.Args) > 0 {
		entry.Set("args", spawn.Args)
	}
	if tools, ok := droidEnabledTools[toolID]; ok {
		entry.Set("enabledTools", tools)
	}

	if existing, ok := servers.Get(toolID); ok {
		em, ok := existing.(*util.OrderedMap)
		if !ok {
			return false, f
		}
		ec, _ := em.Get("command")
		ea, _ := em.Get("args")
		et, _ := em.Get("enabledTools")
		if ec == spawn.Command && argsEq(ea, spawn.Args) && enabledToolsEq(et, droidEnabledTools[toolID]) {
			return false, f
		}
		if ec != spawn.Command {
			return false, f
		}
		if !droidMcpEntryToklessShaped(em, spawn, toolID) {
			return false, f
		}
	}

	servers.Set(toolID, entry)
	next, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false, f
	}
	if next != raw {
		if err := util.WriteFile(f, next); err != nil {
			return false, f
		}
		changed = true
		file = f
	}
	return changed, file
}

// droidMcpArgsManaged accepts args an earlier install wrote, such as a target
// path from a previous Node version.
func droidMcpArgsManaged(toolID string, v any) bool {
	args, ok := ompStrings(v)
	if !ok {
		return false
	}
	switch toolID {
	case "codegraph":
		return len(args) > 3 && args[0] == "run-mcp" && args[1] == "--agent" && args[2] == "droid" && ompCodegraphTarget(args[3:])
	case "context-mode":
		_, target, ok := util.SplitContextModeArgs(args)
		return ok && ompContextModeTarget(target)
	case "projectmem":
		return len(args) == 4 && args[0] == "run-mcp" && args[1] == "--tool" && args[2] == "projectmem" && isOmpBinary(args[3], "pjm-mcp")
	}
	return false
}

func droidMcpEntryToklessShaped(em *util.OrderedMap, spawn util.McpSpawn, toolID string) bool {
	_, hasTools := droidEnabledTools[toolID]
	for _, k := range em.Keys() {
		switch k {
		case "command", "args":
		case "enabledTools":
			if !hasTools {
				return false
			}
		default:
			return false
		}
	}
	if ec, _ := em.Get("command"); ec != spawn.Command {
		return false
	}
	if ea, exists := em.Get("args"); exists {
		if !argsEq(ea, spawn.Args) && !droidMcpArgsManaged(toolID, ea) {
			return false
		}
	}
	if et, exists := em.Get("enabledTools"); exists {
		arr, ok := et.([]any)
		if !ok {
			return false
		}
		for _, v := range arr {
			if _, ok := v.(string); !ok {
				return false
			}
		}
	}
	return true
}

// enabledToolsEq compares an enabledTools value read from JSONC (any) against
// the expected []string. Order-insensitive — Droid reads it as a set.
func enabledToolsEq(have any, want []string) bool {
	if want == nil {
		return have == nil
	}
	arr, ok := have.([]any)
	if !ok || len(arr) != len(want) {
		return false
	}
	got := make(map[string]bool, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok {
			return false
		}
		got[s] = true
	}
	for _, w := range want {
		if !got[w] {
			return false
		}
	}
	return true
}

// RemoveDroidMcp deletes mcpServers.<toolID> from ~/.factory/mcp.json.
func RemoveDroidMcp(toolID string) bool {
	f := droidMcpFile()
	raw, ok := util.ReadFileSafe(f)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	servers, ok := cfg.Get("mcpServers")
	if !ok {
		return false
	}
	sm, ok := servers.(*util.OrderedMap)
	if !ok {
		return false
	}
	existing, ok := sm.Get(toolID)
	if !ok {
		return false
	}
	spawn := util.McpSpawnForAgent("droid", toolID)
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("droid", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	}
	if em, ok := existing.(*util.OrderedMap); !ok || func() bool {
		command, _ := em.Get("command")
		args, _ := em.Get("args")
		// Old (pre-host-flag) args and older enabledTools lists are still tokless-owned.
		return command == spawn.Command && (argsEq(args, spawn.Args) || argsEq(args, util.StripContextModeFlags(spawn.Args)))
	}() == false {
		return false
	}
	if em, ok := existing.(*util.OrderedMap); ok {
		for _, k := range em.Keys() {
			if k != "command" && k != "args" && k != "enabledTools" {
				return false
			}
		}
	}
	sm.Delete(toolID)
	return util.WriteJSONC(f, raw, cfg) == nil
}

// DroidMcpBounded reports whether the MCP entry for toolID spawns through tokless.
func DroidMcpBounded(toolID string) bool {
	raw, ok := util.ReadFileSafe(droidMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	s, ok := cfg.Get("mcpServers")
	sm, isMap := s.(*util.OrderedMap)
	if !ok || !isMap {
		return false
	}
	v, found := sm.Get(toolID)
	em, isMap := v.(*util.OrderedMap)
	if !found || !isMap {
		return false
	}
	spawn := util.McpSpawnForAgent("droid", toolID)
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("droid", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	}
	ec, _ := em.Get("command")
	ea, _ := em.Get("args")
	et, _ := em.Get("enabledTools")
	return ec == spawn.Command && argsEq(ea, spawn.Args) && enabledToolsEq(et, droidEnabledTools[toolID])
}

// DroidProjectmemMcpBounded reports whether the projectmem MCP entry spawns through tokless.
func DroidProjectmemMcpBounded() bool {
	return DroidMcpBounded("projectmem")
}

// DroidMcpHas reports whether ~/.factory/mcp.json registers the tool.
func DroidMcpHas(toolID string) bool {
	raw, ok := util.ReadFileSafe(droidMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	if s, ok := cfg.Get("mcpServers"); ok {
		if sm, ok := s.(*util.OrderedMap); ok {
			_, found := sm.Get(toolID)
			return found
		}
	}
	return false
}

// DroidEnabledToolsMissing: an absent enabledTools list is not stale.
func DroidEnabledToolsMissing(toolID string) bool {
	raw, ok := util.ReadFileSafe(droidMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	servers, ok := mapChild(cfg, "mcpServers")
	if !ok {
		return false
	}
	v, _ := servers.Get(toolID)
	em, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	et, ok := em.Get("enabledTools")
	if !ok {
		return false
	}
	arr, ok := et.([]any)
	if !ok {
		return false
	}
	have := map[string]bool{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			have[s] = true
		}
	}
	for _, name := range droidEnabledTools[toolID] {
		if !have[name] {
			return true
		}
	}
	return false
}

// Known MCP tool names per server, used to pre-populate persistentPermissions.
var ContextModeDroidToolNames = []string{
	"ctx_search", "ctx_execute", "ctx_execute_file", "ctx_batch_execute",
	"ctx_batch", "ctx_index", "ctx_fetch_and_index",
}

var CodegraphDroidToolNames = []string{
	"codegraph_explore",
}

// ProjectmemMcpToolNames is the projectmem allowlist shared by harness permissions and the bounded proxy.
var ProjectmemMcpToolNames = []string{
	"log_issue", "record_attempt", "record_fix", "add_decision", "add_note",
}

// --- hooks management ---

// droidHooksLoad loads or creates the hooks config. Returns nil if existing file is malformed.
func droidHooksLoad() *util.OrderedMap {
	path := droidHooksFile()
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		if util.Exists(path) {
			return nil
		}
		return util.NewOrderedMap()
	}
	if strings.TrimSpace(raw) == "" {
		return util.NewOrderedMap()
	}
	return util.TryParseJsonc(raw)
}

// droidHooksSave writes the hooks config if changed.
func droidHooksSave(cfg *util.OrderedMap, raw string) bool {
	next, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false
	}
	if next != raw {
		return util.WriteFile(droidHooksFile(), next) == nil
	}
	return true
}

// droidRawHooks returns the raw file content for diff comparison.
func droidRawHooks() string {
	raw, _ := util.ReadFileSafe(droidHooksFile())
	return raw
}

// droidAddHookGroup adds or replaces one managed hook in a top-level event array.
func droidAddHookGroup(cfg *util.OrderedMap, event string, matcher string, managedArgs []string, hookCfg *util.OrderedMap) bool {
	var arr []any
	if v, ok := cfg.Get(event); ok {
		var valid bool
		arr, valid = v.([]any)
		if !valid {
			return false
		}
	}

	found := false
	out := make([]any, 0, len(arr)+1)
	for _, existing := range arr {
		em, ok := existing.(*util.OrderedMap)
		if !ok {
			return false
		}
		emMatcher, _ := em.Get("matcher")
		hv, hasHooks := em.Get("hooks")
		if !hasHooks {
			return false
		}
		ha, valid := hv.([]any)
		if !valid {
			return false
		}
		if emMatcher == matcher && len(ha) > 0 {
			kept := make([]any, 0, len(ha))
			for _, h := range ha {
				hm, ok := h.(*util.OrderedMap)
				if !ok {
					return false
				}
				c, _ := hm.Get("command")
				cs, _ := c.(string)
				if !toklessManagedCommand(cs, managedArgs...) {
					kept = append(kept, h)
					continue
				}
				if !found {
					kept = append(kept, hookCfg)
					found = true
				}
			}
			if len(kept) > 0 || len(ha) == 0 {
				em.Set("hooks", kept)
				out = append(out, em)
			}
		} else {
			out = append(out, em)
		}
	}
	if !found {
		entry := util.NewOrderedMap()
		entry.Set("matcher", matcher)
		entry.Set("hooks", []any{hookCfg})
		out = append(out, entry)
	}
	cfg.Set(event, out)
	return true
}

// droidRemoveHookGroup removes managed hooks from a top-level event.
func droidRemoveHookGroup(cfg *util.OrderedMap, event, matcher string, managedArgs ...string) {
	v, ok := cfg.Get(event)
	if !ok {
		return
	}
	arr, ok := v.([]any)
	if !ok {
		return
	}
	var kept []any
	for _, g := range arr {
		gm, ok := g.(*util.OrderedMap)
		if !ok {
			return
		}
		if matcherValue, exists := gm.Get("matcher"); exists && matcherValue != matcher {
			kept = append(kept, gm)
			continue
		}
		hv, hasHooks := gm.Get("hooks")
		if !hasHooks {
			return
		}
		ha, ok := hv.([]any)
		if !ok {
			return
		}
		keptHooks := make([]any, 0, len(ha))
		for _, h := range ha {
			hm, ok := h.(*util.OrderedMap)
			if !ok {
				return
			}
			c, _ := hm.Get("command")
			cs, _ := c.(string)
			if !toklessManagedCommand(cs, managedArgs...) {
				keptHooks = append(keptHooks, h)
			}
		}
		if len(keptHooks) > 0 || len(ha) == 0 {
			gm.Set("hooks", keptHooks)
			kept = append(kept, gm)
		}
	}
	if len(kept) == 0 {
		cfg.Delete(event)
	} else {
		cfg.Set(event, kept)
	}
}

// droidHasHook checks if a hook with the given command substring exists in the event.
func droidHasHook(event string, cmdSubstring string) bool {
	cfg := droidHooksLoad()
	if cfg == nil {
		return false
	}
	v, ok := cfg.Get(event)
	if !ok {
		return false
	}
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, g := range arr {
		gm, ok := g.(*util.OrderedMap)
		if !ok {
			continue
		}
		if hv, ok := gm.Get("hooks"); ok {
			if ha, ok := hv.([]any); ok {
				for _, h := range ha {
					if hm, ok := h.(*util.OrderedMap); ok {
						if c, ok := hm.Get("command"); ok {
							if cs, ok := c.(string); ok && strings.Contains(cs, cmdSubstring) {
								return true
							}
						}
					}
				}
			}
		}
	}
	return false
}

func droidHasManagedHook(event, matcher string, canonical bool, managedArgs ...string) bool {
	cfg := droidHooksLoad()
	if cfg == nil {
		return false
	}
	v, ok := cfg.Get(event)
	if !ok {
		return false
	}
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, group := range arr {
		gm, ok := group.(*util.OrderedMap)
		if !ok {
			continue
		}
		if got, _ := gm.Get("matcher"); got != matcher {
			continue
		}
		hooks, _ := gm.Get("hooks")
		hookArr, ok := hooks.([]any)
		if !ok {
			continue
		}
		for _, hook := range hookArr {
			hm, ok := hook.(*util.OrderedMap)
			if !ok {
				continue
			}
			if typ, _ := hm.Get("type"); typ != "command" {
				continue
			}
			v, _ := hm.Get("command")
			if command, _ := v.(string); toklessHookMatches(command, canonical, managedArgs...) {
				return true
			}
		}
	}
	return false
}

// --- RTK hook ---

// InstallDroidRtkHook installs the PreToolUse hook for Execute tool.
func InstallDroidRtkHook() bool {
	command := toklessCommand("rtk-hook", "droid")
	if command == "" {
		return false
	}

	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return false
	}

	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	hookCfg.Set("command", command)

	if !droidAddHookGroup(cfg, "PreToolUse", "Execute", []string{"rtk-hook", "droid"}, hookCfg) {
		return false
	}
	return droidHooksSave(cfg, raw) && HasDroidRtkHook()
}

// RemoveDroidRtkHook removes the RTK PreToolUse hook from Droid hooks.
func RemoveDroidRtkHook() {
	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return
	}
	droidRemoveHookGroup(cfg, "PreToolUse", "Execute", "rtk-hook", "droid")
	droidHooksSave(cfg, raw)
}

// HasDroidRtkHook reports whether the RTK PreToolUse hook is installed.
func HasDroidRtkHook() bool {
	return droidHasManagedHook("PreToolUse", "Execute", false, "rtk-hook", "droid")
}

// HasDroidRtkHookCanonical reports whether the RTK hook runs the command install writes now.
func HasDroidRtkHookCanonical() bool {
	return droidHasManagedHook("PreToolUse", "Execute", true, "rtk-hook", "droid")
}

// --- CodeGraph index hook ---

func InstallDroidCodegraphIndexHook() bool {
	command := toklessCommand("index", "--auto", "droid")
	if command == "" {
		return false
	}

	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return false
	}

	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	hookCfg.Set("command", command)
	hookCfg.Set("timeout", 120)

	if !droidAddHookGroup(cfg, "SessionStart", "", []string{"index", "--auto", "droid"}, hookCfg) {
		return false
	}
	return droidHooksSave(cfg, raw) && HasDroidCodegraphIndexHook()
}

func RemoveDroidCodegraphIndexHook() {
	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return
	}
	droidRemoveHookGroup(cfg, "SessionStart", "", "index", "--auto", "droid")
	droidHooksSave(cfg, raw)
}

// HasDroidCodegraphIndexHook reports whether the codegraph SessionStart hook is installed.
func HasDroidCodegraphIndexHook() bool {
	return droidHasManagedHook("SessionStart", "", true, "index", "--auto", "droid")
}

// --- projectmem SessionStart hook ---

// InstallDroidProjectmemHook pushes project memory into each Droid session.
func InstallDroidProjectmemHook() bool {
	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return false
	}
	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	projectmemCmd := toklessCommand("projectmem-hook", "claude")
	if projectmemCmd == "" {
		return false
	}
	hookCfg.Set("command", projectmemCmd)
	hookCfg.Set("timeout", 15)
	if !droidAddHookGroup(cfg, "SessionStart", "", []string{"projectmem-hook", "claude"}, hookCfg) {
		return false
	}
	return droidHooksSave(cfg, raw) && HasDroidProjectmemHook()
}

func RemoveDroidProjectmemHook() {
	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return
	}
	droidRemoveHookGroup(cfg, "SessionStart", "", "projectmem-hook", "claude")
	droidHooksSave(cfg, raw)
}

func HasDroidProjectmemHook() bool {
	return droidHasManagedHook("SessionStart", "", true, "projectmem-hook", "claude")
}

// --- Context-Mode: MCP + AGENTS.md instruction only, no PreToolUse hook (agy pattern) ---

func RemoveDroidCtxModePreToolUse() {
	raw := droidRawHooks()
	cfg := droidHooksLoad()
	if cfg == nil {
		return
	}
	droidRemoveHookGroup(cfg, "PreToolUse", "", "ctx-hook", "droid")
	droidHooksSave(cfg, raw)
}

func HasDroidCtxModePreToolUse() bool {
	return droidHasHook("PreToolUse", "ctx-hook droid")
}

// --- helpers ---

func argsEq(a any, b []string) bool {
	arr, ok := a.([]any)
	if !ok || len(arr) != len(b) {
		return false
	}
	for i, x := range arr {
		s, ok := x.(string)
		if !ok || s != b[i] {
			return false
		}
	}
	return true
}

// --- Droid headroom HTTP proxy ---

const (
	droidProxyDisplayName  = "Headroom Proxy"
	droidProxyProviderKind = "generic-chat-completion-api"
	droidProxyMarkerKey    = "toklessManaged"
	droidProxyMarkerValue  = "headroom"
)

func droidModelRoute(model *util.OrderedMap) (id, base string, headers *util.OrderedMap, ok bool) {
	provider, _ := model.Get("provider")
	if provider != droidProxyProviderKind {
		return "", "", nil, false
	}
	value, exists := model.Get("model")
	if !exists {
		return "", "", nil, false
	}
	id, ok = value.(string)
	if !ok || id == "" || id == proxyWireModel() {
		return "", "", nil, false
	}
	value, exists = model.Get("baseUrl")
	if !exists {
		return "", "", nil, false
	}
	base, ok = value.(string)
	if !ok || !isAbsoluteHTTP(base) || strings.TrimSpace(base) == "" {
		return "", "", nil, false
	}
	key, _ := model.Get("apiKey")
	if key, ok := key.(string); !ok || strings.TrimSpace(key) == "" {
		return "", "", nil, false
	}
	if value, exists := model.Get("extraHeaders"); exists {
		headers, ok = value.(*util.OrderedMap)
		if !ok || headers == nil {
			return "", "", nil, false
		}
	} else {
		headers = util.NewOrderedMap()
	}
	return id, base, headers, true
}

func droidNativeRoutes(cfg *util.OrderedMap, stash map[string]proxyRouteStashEntry) (bool, bool, []byokRouteRollback) {
	value, ok := cfg.Get("customModels")
	if !ok {
		return false, false, nil
	}
	models, ok := value.([]any)
	if !ok {
		return false, false, nil
	}
	routed := map[string]bool{}
	var registeredRoutes []byokRouteRollback
	changed, found := false, false
	seenIDs := map[string]bool{}
	for _, value := range models {
		model, ok := value.(*util.OrderedMap)
		if !ok {
			continue
		}
		id, _, _, ok := droidModelRoute(model)
		if !ok {
			continue
		}
		if seenIDs[id] {
			return false, true, nil
		}
		seenIDs[id] = true
	}
	for _, value := range models {
		model, ok := value.(*util.OrderedMap)
		if !ok {
			continue
		}
		id, base, headers, ok := droidModelRoute(model)
		if !ok {
			continue
		}
		upstream := normalizedHeadroomUpstream(base, "openai-completions")
		endpoint := ProxyEndpointFor("droid")
		if isBYOKGatewayBase(base) {
			if route, exists := util.ReadBYOKRoute("droid:" + id); exists {
				if current, exists := headers.Get("X-Tokless-Route"); exists && current == util.BYOKRouteHeader(route) {
					routed[id] = true
					found = true
					if entry := stash[id]; entry.BaseURL != "" && !sameProxyBase(base, byokGatewayBase(entry.BaseURL)) {
						model.Set("baseUrl", byokGatewayBase(entry.BaseURL))
						changed = true
					}
					continue
				}
			}
			if entry, stashed := stash[id]; stashed && entry.Upstream != "" {
				upstream = entry.Upstream
				if entry.BaseURL != "" {
					base = entry.BaseURL
				}
				if _, hasHeader := headers.Get(headroomBaseURLHeader); hasHeader {
					headers.Set(headroomBaseURLHeader, upstream)
				}
			}
		} else if current, exists := headers.Get(headroomBaseURLHeader); exists {
			currentString, currentOK := current.(string)
			if !currentOK || (currentString != upstream && !sameProxyBase(base, endpoint)) {
				continue
			}
		}
		found = true
		if sameProxyBase(base, endpoint) {
			current, exists := headers.Get(headroomBaseURLHeader)
			if !exists || current != upstream {
				continue
			}
			routed[id] = true
			continue
		}
		_, routeHeader, previousRoute, routeOK := registerBYOKRoute("droid", id, "openai-completions", upstream)
		if strings.HasPrefix(strings.ToLower(upstream), "https://") && !routeOK {
			for _, route := range registeredRoutes {
				_ = rollbackBYOKRoute("droid", route.id, route.previous)
			}
			return false, true, nil
		}
		if routeOK {
			endpoint = byokGatewayBase(base)
			registeredRoutes = append(registeredRoutes, byokRouteRollback{id: id, previous: previousRoute})
		}
		hadHeader, header := false, ""
		if current, exists := headers.Get(headroomBaseURLHeader); exists {
			currentString, currentOK := current.(string)
			if !currentOK {
				continue
			}
			hadHeader, header = true, currentString
		}
		stash[id] = proxyRouteStashEntry{File: droidSettingsFile(), Provider: id, BaseURL: base, Upstream: upstream, HadHeader: hadHeader, Header: header}
		routed[id] = true
		model.Set("baseUrl", endpoint)
		if _, exists := model.Get("extraHeaders"); !exists {
			model.Set("extraHeaders", headers)
		}
		headers.Set(headroomBaseURLHeader, upstream)
		if routeOK {
			headers.Set("X-Tokless-Route", routeHeader)
		}
		changed = true
	}
	for id := range stash {
		if !routed[id] {
			stillPresent := false
			for _, value := range models {
				model, ok := value.(*util.OrderedMap)
				if !ok {
					continue
				}
				modelID, _ := model.Get("model")
				if modelID == id {
					stillPresent = true
					break
				}
			}
			if !stillPresent {
				delete(stash, id)
			}
		}
	}
	return changed, found, registeredRoutes
}

func droidSettingsFile() string { return filepath.Join(droidDir(), "settings.json") }

// isBYOKGatewayBase reports the tokless BYOK gateway, with or without /v1.
func isBYOKGatewayBase(base string) bool {
	gateway := util.BYOKGatewayEndpoint()
	return sameProxyBase(base, gateway) || sameProxyBase(base, gateway+"/v1")
}

// droidEntryManaged reports the reserved headroom entry, ignoring droid-rewritten id/index/noImageSupport; other extras mean foreign.
func droidEntryManaged(em, desired *util.OrderedMap) bool {
	if droidEntryShapeManaged(em, desired) {
		return true
	}
	return droidEntryShapeManaged(em, droidProxyEntryLegacy(ProxyEndpointFor("droid")))
}

func droidEntryShapeManaged(em, desired *util.OrderedMap) bool {
	normalized := util.NewOrderedMap()
	for _, k := range em.Keys() {
		switch k {
		case "id", "index", "noImageSupport":
			continue
		}
		v, _ := em.Get(k)
		normalized.Set(k, v)
	}
	return jsonEqual(normalized, desired)
}

// droidEntryMarked reports whether Tokless tagged the entry as its own.
func droidEntryMarked(em *util.OrderedMap) bool {
	value, ok := em.Get(droidProxyMarkerKey)
	return ok && value == droidProxyMarkerValue
}

// droidProxyEntry builds the customModels entry pointing at the headroom daemon.
func droidProxyEntry(endpoint string) *util.OrderedMap {
	entry := droidProxyEntryLegacy(endpoint)
	entry.Set(droidProxyMarkerKey, droidProxyMarkerValue)
	return entry
}

// droidProxyEntryLegacy builds the unmarked shape older Tokless versions wrote.
func droidProxyEntryLegacy(endpoint string) *util.OrderedMap {
	entry := util.NewOrderedMap()
	entry.Set("model", proxyWireModel())
	entry.Set("displayName", droidProxyDisplayName)
	entry.Set("baseUrl", endpoint)
	entry.Set("provider", droidProxyProviderKind)
	if k := proxyWireKey(); k != "tokless" {
		entry.Set("apiKey", k)
	}
	return entry
}

// droidHasDuplicateNativeRoutes detects ambiguous model IDs that block configure.
func droidHasDuplicateNativeRoutes(cfg *util.OrderedMap) bool {
	value, ok := cfg.Get("customModels")
	if !ok {
		return false
	}
	models, ok := value.([]any)
	if !ok {
		return false
	}
	seenIDs := map[string]bool{}
	for _, value := range models {
		model, ok := value.(*util.OrderedMap)
		if !ok {
			continue
		}
		id, _, _, ok := droidModelRoute(model)
		if !ok {
			continue
		}
		if seenIDs[id] {
			return true
		}
		seenIDs[id] = true
	}
	return false
}

// ConfigureDroidProxy appends the headroom entry to customModels in
// settings.json, pointing at the OpenAI-compatible headroom daemon endpoint.
func ConfigureDroidProxy() (changed bool, file string) {
	file = droidSettingsFile()
	if err := withProxyRouteStashLock(func() error {
		changed, file = configureDroidProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("droid proxy lock failed: " + err.Error())
	}
	return changed, file
}

func configureDroidProxyLocked() (changed bool, file string) {
	f := droidSettingsFile()
	file = f
	if !proxyRouteStashValid("droid") {
		return false, file
	}
	_ = util.EnsureDir(droidDir())
	raw, exists := util.ReadFileSafe(f)
	if !exists && util.Exists(f) {
		return false, file
	}
	if util.HasJSONCComments(raw) {
		return false, file
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if exists {
			return false, file
		}
		cfg = util.NewOrderedMap()
	}
	stash := loadProxyRouteStashLocked("droid")
	stashRaw, stashExists := util.ReadFileSafe(proxyRouteStashPath("droid"))
	prevStashLen := len(stash)
	if nativeChanged, nativeFound, registeredRoutes := droidNativeRoutes(cfg, stash); nativeFound {
		if saveProxyRouteStash("droid", stash) != nil {
			for _, route := range registeredRoutes {
				rollbackBYOKRouteLogged("droid", route.id, route.previous)
			}
			return false, file
		}
		if nativeChanged {
			endpoint := ProxyEndpointFor("droid")
			if modelsVal, ok := cfg.Get("customModels"); ok {
				if modelsArr, ok := modelsVal.([]any); ok {
					filtered := make([]any, 0, len(modelsArr))
					for _, item := range modelsArr {
						if em, ok := item.(*util.OrderedMap); ok && droidEntryManaged(em, droidProxyEntry(endpoint)) {
							continue
						}
						filtered = append(filtered, item)
					}
					if len(filtered) != len(modelsArr) {
						if len(filtered) == 0 {
							cfg.Delete("customModels")
						} else {
							cfg.Set("customModels", filtered)
						}
					}
				}
			}
			if err := util.WriteFile(f, util.StringifyJSON(cfg)); err != nil {
				restoreProxyRouteStashLogged("droid", stashRaw, stashExists)
				for _, route := range registeredRoutes {
					rollbackBYOKRouteLogged("droid", route.id, route.previous)
				}
				return false, file
			}
			return true, f
		}
		for _, route := range registeredRoutes {
			rollbackBYOKRouteLogged("droid", route.id, route.previous)
		}
		if droidHasDuplicateNativeRoutes(cfg) {
			return false, file
		}
		endpoint := ProxyEndpointFor("droid")
		if modelsVal, ok := cfg.Get("customModels"); ok {
			if modelsArr, ok := modelsVal.([]any); ok {
				filtered := make([]any, 0, len(modelsArr))
				for _, item := range modelsArr {
					if em, ok := item.(*util.OrderedMap); ok && droidEntryManaged(em, droidProxyEntry(endpoint)) {
						continue
					}
					filtered = append(filtered, item)
				}
				if len(filtered) != len(modelsArr) {
					if len(filtered) == 0 {
						cfg.Delete("customModels")
					} else {
						cfg.Set("customModels", filtered)
					}
					if err := util.WriteFile(f, util.StringifyJSON(cfg)); err != nil {
						return false, file
					}
					return true, f
				}
			}
		}
		return false, f
	} else if prevStashLen > 0 {
		if saveProxyRouteStash("droid", stash) != nil {
			return false, file
		}
		return false, f
	}
	endpoint := ProxyEndpointFor("droid")
	desired := droidProxyEntry(endpoint)
	var models []any
	if v, ok := cfg.Get("customModels"); ok {
		arr, isArr := v.([]any)
		if !isArr {
			return false, f
		}
		models = arr
	}
	upgraded := false
	owned := false
	for i, existing := range models {
		em, isMap := existing.(*util.OrderedMap)
		if !isMap {
			continue
		}
		model, _ := em.Get("model")
		display, _ := em.Get("displayName")
		if model != proxyWireModel() || display != droidProxyDisplayName {
			continue
		}
		if jsonEqual(em, desired) {
			return false, f
		}
		if droidEntryMarked(em) {
			models[i] = desired
			upgraded = true
			owned = true
			continue
		}
		baseURL, _ := em.Get("baseUrl")
		if baseURL != endpoint {
			return false, f
		}
		if !droidEntryShapeManaged(em, droidProxyEntryLegacy(endpoint)) {
			return false, f
		}
		owned = true
	}
	if upgraded {
		cfg.Set("customModels", models)
		if err := util.WriteFile(f, util.StringifyJSON(cfg)); err != nil {
			return false, f
		}
		return true, f
	}
	if owned {
		return false, f
	}
	cfg.Set("customModels", append(models, desired))
	if err := util.WriteFile(f, util.StringifyJSON(cfg)); err != nil {
		return false, f
	}
	return true, f
}

// RemoveDroidProxy drops any customModels entry pointing at our endpoint,
// keeping every other entry.
func RemoveDroidProxy() bool {
	removed := false
	if err := withProxyRouteStashLock(func() error {
		removed = removeDroidProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("droid proxy lock failed: " + err.Error())
	}
	return removed
}

func removeDroidProxyLocked() bool {
	if !proxyRouteStashValid("droid") {
		return false
	}
	f := droidSettingsFile()
	stash := loadProxyRouteStashLocked("droid")
	if len(stash) > 0 {
		raw, ok := util.ReadFileSafe(f)
		if !ok || util.HasJSONCComments(raw) {
			return false
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		value, ok := cfg.Get("customModels")
		models, modelsOK := value.([]any)
		if !ok || !modelsOK {
			return false
		}
		remaining := map[string]proxyRouteStashEntry{}
		original := raw
		changed := false
		for _, value := range models {
			model, ok := value.(*util.OrderedMap)
			if !ok {
				continue
			}
			id, base, headers, entryOK := droidModelRoute(model)
			if !entryOK {
				modelID, _ := model.Get("model")
				if modelID, ok := modelID.(string); ok {
					if entry, exists := stash[modelID]; exists {
						remaining[modelID] = entry
					}
				}
				continue
			}
			entry, exists := stash[id]
			if !exists {
				continue
			}
			_, headerOK := headers.Get(headroomBaseURLHeader)
			routeHeader, routeHeaderOK := headers.Get("X-Tokless-Route")
			matchesProxy := sameProxyBase(base, ProxyEndpointFor("droid")) && headerOK
			route, routeExists := util.ReadBYOKRoute("droid:" + id)
			matchesBYOK := routeExists && isBYOKGatewayBase(base) && routeHeaderOK && routeHeader == util.BYOKRouteHeader(route)
			if !matchesProxy && !matchesBYOK {
				remaining[id] = entry
				continue
			}
			value, exists := headers.Get(headroomBaseURLHeader)
			if exists && value != entry.Upstream {
				remaining[id] = entry
				continue
			}
			model.Set("baseUrl", entry.BaseURL)
			if entry.HadHeader {
				headers.Set(headroomBaseURLHeader, entry.Header)
			} else {
				headers.Delete(headroomBaseURLHeader)
			}
			headers.Delete("X-Tokless-Route")
			if headers.Len() == 0 {
				model.Delete("extraHeaders")
			}
			changed = true
		}
		endpoint := ProxyEndpointFor("droid")
		kept := make([]any, 0, len(models))
		droppedManaged := false
		for _, value := range models {
			em, isMap := value.(*util.OrderedMap)
			if isMap && droidEntryManaged(em, droidProxyEntry(endpoint)) {
				droppedManaged = true
				continue
			}
			kept = append(kept, value)
		}
		if droppedManaged {
			if len(kept) == 0 {
				cfg.Delete("customModels")
			} else {
				cfg.Set("customModels", kept)
			}
		}
		if (!changed && !droppedManaged) || util.WriteFile(f, util.StringifyJSON(cfg)) != nil {
			return false
		}
		var deletedRoutes []BYOKRoute
		for id := range stash {
			if _, isRouted := remaining[id]; !isRouted {
				if route, exists := util.ReadBYOKRoute("droid:" + id); exists {
					deletedRoutes = append(deletedRoutes, route)
				}
				if err := deleteBYOKRoute("droid", id); err != nil {
					restoreDeletedBYOKRoutes(deletedRoutes)
					_ = util.WriteFile(f, original)
					return false
				}
			}
		}
		if err := saveProxyRouteStash("droid", remaining); err != nil {
			restoreDeletedBYOKRoutes(deletedRoutes)
			if restoreErr := util.WriteFile(f, original); restoreErr != nil {
				util.L.Err("droid proxy rollback failed: " + restoreErr.Error())
			}
			util.L.Err("droid proxy stash update failed: " + err.Error())
			return false
		}
		return true
	}
	raw, ok := util.ReadFileSafe(f)
	if !ok {
		return false
	}
	if util.HasJSONCComments(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	v, ok := cfg.Get("customModels")
	if !ok {
		return false
	}
	models, ok := v.([]any)
	if !ok {
		return false
	}
	endpoint := ProxyEndpointFor("droid")
	kept := make([]any, 0, len(models))
	dropped := false
	for _, entry := range models {
		em, isMap := entry.(*util.OrderedMap)
		if !isMap {
			kept = append(kept, entry)
			continue
		}
		if droidEntryManaged(em, droidProxyEntry(endpoint)) {
			dropped = true
			continue
		}
		kept = append(kept, entry)
	}
	if !dropped {
		return false
	}
	if len(kept) == 0 {
		cfg.Delete("customModels")
	} else {
		cfg.Set("customModels", kept)
	}
	return util.WriteFile(f, util.StringifyJSON(cfg)) == nil
}

// DroidProxyWired reports whether any customModels entry points at the
// headroom daemon endpoint.
func DroidProxyWired() bool {
	raw, ok := util.ReadFileSafe(droidSettingsFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	if stash := loadProxyRouteStash("droid"); len(stash) > 0 {
		value, ok := cfg.Get("customModels")
		models, modelsOK := value.([]any)
		if !ok || !modelsOK {
			return false
		}
		for id, entry := range stash {
			found := false
			for _, value := range models {
				model, modelOK := value.(*util.OrderedMap)
				if !modelOK {
					continue
				}
				modelID, _ := model.Get("model")
				if modelID != id {
					continue
				}
				_, base, headers, routeOK := droidModelRoute(model)
				if !routeOK {
					break
				}
				upstream, headerOK := headers.Get(headroomBaseURLHeader)
				routeHeader, routeHeaderOK := headers.Get("X-Tokless-Route")
				matchesProxy := sameProxyBase(base, ProxyEndpointFor("droid")) && headerOK && upstream == entry.Upstream
				route, routeExists := util.ReadBYOKRoute("droid:" + id)
				matchesBYOK := routeExists && isBYOKGatewayBase(base) && routeHeaderOK && routeHeader == util.BYOKRouteHeader(route)
				if matchesProxy || matchesBYOK {
					found = true
				}
				break
			}
			if !found {
				return false
			}
		}
		return true
	}
	v, ok := cfg.Get("customModels")
	if !ok {
		return false
	}
	models, ok := v.([]any)
	if !ok {
		return false
	}
	endpoint := ProxyEndpointFor("droid")
	for _, entry := range models {
		em, isMap := entry.(*util.OrderedMap)
		if !isMap {
			continue
		}
		if droidEntryManaged(em, droidProxyEntry(endpoint)) {
			return true
		}
	}
	return false
}
