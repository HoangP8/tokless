package agents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

var errNoStableTokless = errors.New("cannot resolve a stable tokless executable; refusing to persist an empty hook command")

// antigravityEdit edits raw with cfg and drops a BOM: Antigravity configs are written without one.
func antigravityEdit(raw string, cfg *util.OrderedMap) (string, error) {
	next, err := util.EditJSONC(raw, cfg)
	return strings.TrimPrefix(next, "\uFEFF"), err
}

// saveJSONC writes cfg over the text at path, keeping the user's comments.
func saveJSONC(path string, cfg *util.OrderedMap) error {
	raw, _ := util.ReadFileSafe(path)
	next, err := antigravityEdit(raw, cfg)
	if err != nil {
		return err
	}
	return util.WriteFile(path, next)
}

// antigravityMcpPrimaryFile is the config Antigravity reads.
func antigravityMcpPrimaryFile() string {
	return util.AntigravityPathsResolved().McpConfigCLI
}

// AntigravityMcpConfigPath exposes the path the writer targets.
func AntigravityMcpConfigPath() string { return antigravityMcpPrimaryFile() }

func antigravityMcpMirrorFile() string {
	return filepath.Join(util.Home(), ".gemini", "antigravity-cli", "mcp_config.json")
}

func antigravityMcpConfigFiles() []string {
	return []string{antigravityMcpPrimaryFile(), antigravityMcpMirrorFile()}
}

func antigravityLegacyMcpFiles() []string {
	p := util.AntigravityPathsResolved()
	gemini := filepath.Join(util.Home(), ".gemini")
	files := []string{p.McpConfig, p.Settings}
	for _, variant := range []string{"antigravity-ide"} {
		if d := filepath.Join(gemini, variant); util.Exists(d) {
			files = append(files, filepath.Join(d, "mcp_config.json"))
		}
	}
	return files
}

func antigravitySettingsFiles() []string {
	gemini := filepath.Join(util.Home(), ".gemini")
	return []string{
		filepath.Join(gemini, "antigravity-cli", "settings.json"),
		filepath.Join(gemini, "antigravity-ide", "settings.json"),
	}
}

func antigravityGlobalSettingsFile() string {
	return filepath.Join(util.Home(), ".gemini", "settings.json")
}

func antigravityDeadGuiSettingsFiles() []string {
	gemini := filepath.Join(util.Home(), ".gemini")
	return []string{
		filepath.Join(gemini, "antigravity-desktop", "settings.json"),
	}
}

// cleanAntigravityDeadGuiSettings removes permissions from desktop settings
func cleanAntigravityDeadGuiSettings() {
	for _, f := range antigravityDeadGuiSettingsFiles() {
		raw, ok := util.ReadFileSafe(f)
		if !ok {
			continue
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			continue
		}
		permissions, ok := cfg.Get("permissions")
		if !ok {
			continue
		}
		pm, ok := permissions.(*util.OrderedMap)
		if !ok {
			continue
		}
		allow, ok := pm.Get("allow")
		if !ok {
			continue
		}
		items, ok := allow.([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(items))
		changed := false
		for _, item := range items {
			if s, ok := item.(string); ok && (s == "command(rtk)" || s == "command(rtk )") {
				changed = true
				continue
			}
			kept = append(kept, item)
		}
		if !changed {
			continue
		}
		if len(kept) == 0 {
			cfg.Delete("permissions")
		} else {
			pm.Set("allow", kept)
		}
		_ = saveJSONC(f, cfg)
	}
}

func antigravityHooksFile() string {
	return filepath.Join(util.Home(), ".gemini", "config", "hooks.json")
}

func AntigravityRtkHooksFile() string { return antigravityHooksFile() }

// HasAntigravityContextModeHook checks the minimal PreToolUse hook.
func HasAntigravityContextModeHook() bool {
	raw, ok := util.ReadFileSafe(antigravityHooksFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	groupObj, ok := cfg.Get("context-mode")
	if !ok {
		return false
	}
	group, ok := groupObj.(*util.OrderedMap)
	if !ok {
		return false
	}
	pre, ok := group.Get("PreToolUse")
	if !ok {
		return false
	}
	arr, ok := pre.([]interface{})
	if !ok || len(arr) == 0 {
		return false
	}
	entry, ok := arr[0].(*util.OrderedMap)
	if !ok {
		return false
	}
	matcher, ok := entry.Get("matcher")
	if !ok || matcher != "run_command|view_file|grep_search|web_fetch|read_url_content" {
		return false
	}
	hooksObj, ok := entry.Get("hooks")
	if !ok {
		return false
	}
	hooksArr, ok := hooksObj.([]interface{})
	if !ok || len(hooksArr) == 0 {
		return false
	}
	hook, ok := hooksArr[0].(*util.OrderedMap)
	if !ok {
		return false
	}
	cmd, ok := hook.Get("command")
	if !ok {
		return false
	}
	cmdStr, ok := cmd.(string)
	if !ok {
		return false
	}
	return cmdStr == "context-mode hook antigravity-cli pretooluse"
}

// InstallAntigravityContextModeHook installs a minimal PreToolUse hook.
func InstallAntigravityContextModeHook() {
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	var cfg *util.OrderedMap
	if ok {
		cfg = util.TryParseJsonc(raw)
	}
	if cfg == nil {
		if ok && strings.TrimSpace(raw) != "" {
			return
		}
		cfg = util.NewOrderedMap()
	}

	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	hookCfg.Set("command", "context-mode hook antigravity-cli pretooluse")
	hookCfg.Set("timeout", 10)

	entry := util.NewOrderedMap()
	entry.Set("matcher", "run_command|view_file|grep_search|web_fetch|read_url_content")
	entry.Set("hooks", []interface{}{hookCfg})

	group := util.NewOrderedMap()
	group.Set("PreToolUse", []interface{}{entry})

	cfg.Set("context-mode", group)

	if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
		_ = util.WriteFile(hooksFile, next)
	}
}

// RemoveAntigravityContextModeHook removes the context-mode hook group.
func RemoveAntigravityContextModeHook() {
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	if _, ok := cfg.Get("context-mode"); ok {
		cfg.Delete("context-mode")
		if cfg.Len() == 0 {
			_ = os.Remove(hooksFile)
			return
		}
		_ = saveJSONC(hooksFile, cfg)
	}
}

// CleanupLegacyAntigravityContextMode removes legacy context-mode hook surfaces,
// keeping the exact new minimal PreToolUse command intact.
func CleanupLegacyAntigravityContextMode() {
	_ = os.RemoveAll(filepath.Join(util.Home(), ".gemini", "config", "plugins", "context-mode"))

	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	changed := false
	if _, ok := cfg.Get("ctx"); ok {
		cfg.Delete("ctx")
		changed = true
	}
	if _, ok := cfg.Get("tokless-context-mode"); ok {
		cfg.Delete("tokless-context-mode")
		changed = true
	}
	for _, groupName := range append([]string(nil), cfg.Keys()...) {
		groupObj, ok := cfg.Get(groupName)
		if !ok {
			continue
		}
		group, ok := groupObj.(*util.OrderedMap)
		if !ok {
			continue
		}
		for _, event := range append([]string(nil), group.Keys()...) {
			v, ok := group.Get(event)
			if !ok {
				continue
			}
			entries, ok := v.([]interface{})
			if !ok {
				continue
			}
			kept := filterContextModeHookEntries(entries)
			if len(kept) != len(entries) {
				changed = true
				if len(kept) == 0 {
					group.Delete(event)
				} else {
					group.Set(event, kept)
				}
			}
		}
		if group.Len() == 0 {
			cfg.Delete(groupName)
			changed = true
		}
	}
	if !changed {
		return
	}
	if cfg.Len() == 0 {
		_ = os.Remove(hooksFile)
		return
	}
	if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
		_ = util.WriteFile(hooksFile, next)
	}
}

func antigravityRewriteScript() string {
	return filepath.Join(util.Home(), ".gemini", "config", "tokless", "rtk-rewrite.sh")
}

func antigravityLegacyRewriteScript() string {
	return filepath.Join(util.Home(), ".gemini", "config", "tokless-rtk-rewrite.sh")
}

func toklessCommand(args ...string) string {
	cmd, _ := toklessCommandOK(args...)
	return cmd
}

// toklessCommandOK resolves the persisted tokless command for an agent hook and
// reports whether a stable executable was found.
func toklessCommandOK(args ...string) (string, bool) {
	exe := util.ToklessPersistedAbs()
	if exe == "" {
		return "", false
	}
	return util.PersistedToklessCommand(exe, args...), true
}

func toklessManagedCommand(command string, args ...string) bool {
	return util.IsToklessCommand(command, args...)
}

// toklessHookMatches reports whether command is a tokless hook for args. canonical also
// requires the exact command install writes now, so an owned entry with a stale path fails.
func toklessHookMatches(command string, canonical bool, args ...string) bool {
	if !canonical {
		return toklessManagedCommand(command, args...)
	}
	want, _ := toklessCommandOK(args...)
	return want != "" && command == want
}

// InstallAntigravityRtkHook installs the PreToolUse hook for agy.
func InstallAntigravityRtkHook() bool {
	command, ok := toklessCommandOK("rtk-hook", "agy")
	if !ok {
		return false
	}
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	var cfg *util.OrderedMap
	if ok {
		cfg = util.TryParseJsonc(raw)
	}
	if cfg == nil {
		if ok && strings.TrimSpace(raw) != "" {
			return false
		}
		cfg = util.NewOrderedMap()
	}
	if hooks, exists := cfg.Get("hooks"); exists {
		hooksMap, valid := hooks.(*util.OrderedMap)
		if !valid {
			return false
		}
		if pre, exists := hooksMap.Get("PreToolUse"); exists {
			preArr, valid := pre.([]interface{})
			if !valid {
				return false
			}
			for _, item := range preArr {
				entry, valid := item.(*util.OrderedMap)
				if !valid {
					return false
				}
				if nested, exists := entry.Get("hooks"); exists {
					if _, valid := nested.([]interface{}); !valid {
						return false
					}
				}
			}
		}
	}

	rtkGroup := util.NewOrderedMap()

	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	hookCfg.Set("command", command)

	preToolUseEntry := util.NewOrderedMap()
	preToolUseEntry.Set("matcher", "run_command")
	preToolUseEntry.Set("hooks", []interface{}{hookCfg})

	rtkGroup.Set("PreToolUse", []interface{}{preToolUseEntry})

	cfg.Set("rtk", rtkGroup)

	if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
		if err := util.WriteFile(hooksFile, next); err != nil {
			return false
		}
	}
	_ = os.Remove(antigravityRewriteScript())
	_ = os.Remove(antigravityLegacyRewriteScript())
	cleanAntigravityDeadGuiSettings()
	RemoveAntigravityCodegraphToolDefs()
	cleanAntigravityDeadHookGroups()
	AllowAntigravityEntry("command(rtk)")
	AllowAntigravityEntry("command(rtk )")
	return HasAntigravityRtkHook()
}

func RemoveAntigravityRtkHook() {
	_ = os.Remove(antigravityRewriteScript())
	_ = os.Remove(antigravityLegacyRewriteScript())
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	if group, ok := cfg.Get("rtk"); ok && antigravityRtkGroupManaged(group) {
		cfg.Delete("rtk")
		_ = saveJSONC(hooksFile, cfg)
	}
}

func antigravityRtkGroupManaged(value any) bool {
	group, ok := value.(*util.OrderedMap)
	if !ok {
		return false
	}
	pre, ok := group.Get("PreToolUse")
	if !ok {
		return false
	}
	entries, ok := pre.([]interface{})
	if !ok {
		return false
	}
	for _, item := range entries {
		entry, ok := item.(*util.OrderedMap)
		if !ok {
			continue
		}
		hooks, ok := entry.Get("hooks")
		if !ok {
			continue
		}
		arr, ok := hooks.([]interface{})
		if !ok {
			continue
		}
		for _, hook := range arr {
			hm, ok := hook.(*util.OrderedMap)
			if ok {
				v, _ := hm.Get("command")
				if command, _ := v.(string); toklessManagedCommand(command, "rtk-hook", "agy") {
					return true
				}
			}
		}
	}
	return false
}

func HasAntigravityRtkHook() bool { return antigravityRtkHookHas(false) }

// HasAntigravityRtkHookCanonical reports whether the rtk hook runs the command install writes now.
func HasAntigravityRtkHookCanonical() bool { return antigravityRtkHookHas(true) }

func antigravityRtkHookHas(canonical bool) bool {
	raw, ok := util.ReadFileSafe(antigravityHooksFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	rtkObj, ok := cfg.Get("rtk")
	if !ok {
		return false
	}
	rtkGroup, ok := rtkObj.(*util.OrderedMap)
	if !ok {
		return false
	}
	pre, ok := rtkGroup.Get("PreToolUse")
	if !ok {
		return false
	}
	preArr, ok := pre.([]interface{})
	if !ok {
		return false
	}
	for _, value := range preArr {
		entry, ok := value.(*util.OrderedMap)
		if !ok {
			continue
		}
		if matcher, _ := entry.Get("matcher"); matcher != "run_command" {
			continue
		}
		hooksObj, _ := entry.Get("hooks")
		hooksArr, ok := hooksObj.([]interface{})
		if !ok {
			continue
		}
		for _, hookValue := range hooksArr {
			hook, ok := hookValue.(*util.OrderedMap)
			if !ok {
				continue
			}
			if typ, _ := hook.Get("type"); typ != "command" {
				continue
			}
			v, _ := hook.Get("command")
			if command, _ := v.(string); toklessHookMatches(command, canonical, "rtk-hook", "agy") {
				return true
			}
		}
	}
	return false
}

const antigravityContextModeHookCommand = "context-mode hook antigravity-cli pretooluse"

func filterContextModeHookEntries(arr []interface{}) []interface{} {
	var kept []interface{}
	for _, e := range arr {
		em, ok := e.(*util.OrderedMap)
		if !ok {
			kept = append(kept, e)
			continue
		}
		hv, ok := em.Get("hooks")
		if !ok {
			kept = append(kept, e)
			continue
		}
		ha, ok := hv.([]interface{})
		if !ok {
			kept = append(kept, e)
			continue
		}
		drop := false
		for _, h := range ha {
			hm, ok := h.(*util.OrderedMap)
			if !ok {
				continue
			}
			if c, ok := hm.Get("command"); ok {
				if s, ok := c.(string); ok && strings.Contains(s, "context-mode") {
					drop = true
					break
				}
			}
		}
		if !drop {
			kept = append(kept, e)
		}
	}
	return kept
}

var codegraphToolDefFiles = []string{
	"codegraph_explore.json",
	"codegraph_node.json",
	"codegraph_search.json",
	"codegraph_callers.json",
	"instructions.md",
}

// RemoveAntigravityCodegraphToolDefs deletes the static codegraph tool definitions.
func RemoveAntigravityCodegraphToolDefs() {
	gemini := filepath.Join(util.Home(), ".gemini")
	for _, variant := range []string{"antigravity-cli", "antigravity-ide"} {
		toolDir := filepath.Join(gemini, variant, "mcp", "codegraph")
		for _, file := range codegraphToolDefFiles {
			_ = os.Remove(filepath.Join(toolDir, file))
		}
		_ = os.Remove(toolDir)
	}
}

// HasAntigravityCodegraphIndexHook reports whether the codegraph index hook is installed.
func HasAntigravityCodegraphIndexHook() bool {
	raw, ok := util.ReadFileSafe(antigravityHooksFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	groupObj, ok := cfg.Get("tokless-codegraph-index")
	if !ok {
		return false
	}
	group, ok := groupObj.(*util.OrderedMap)
	if !ok {
		return false
	}
	for _, ev := range []string{"PostToolUse", "PreInvocation"} {
		if hasCodegraphIndexEntry(group, ev) {
			return true
		}
	}
	return false
}

func hasCodegraphIndexEntry(group *util.OrderedMap, event string) bool {
	v, ok := group.Get(event)
	if !ok {
		return false
	}
	arr, ok := v.([]interface{})
	if !ok || len(arr) == 0 {
		return false
	}
	entry, ok := arr[0].(*util.OrderedMap)
	if !ok {
		return false
	}
	// Flat events (PreInvocation/PostInvocation/Stop): handler objects directly.
	if cmd, ok := entry.Get("command"); ok {
		cmdStr, ok := cmd.(string)
		return ok && strings.Contains(cmdStr, "agy-hook codegraph-index")
	}
	// Grouped events (PreToolUse/PostToolUse): {matcher, hooks:[{command}]}.
	hooksObj, ok := entry.Get("hooks")
	if !ok {
		return false
	}
	hooksArr, ok := hooksObj.([]interface{})
	if !ok || len(hooksArr) == 0 {
		return false
	}
	hook, ok := hooksArr[0].(*util.OrderedMap)
	if !ok {
		return false
	}
	cmd, ok := hook.Get("command")
	if !ok {
		return false
	}
	cmdStr, ok := cmd.(string)
	if !ok {
		return false
	}
	return strings.Contains(cmdStr, "agy-hook codegraph-index")
}

// RemoveAntigravityCodegraphIndexHook removes the codegraph index hook group from hooks.json.
func RemoveAntigravityCodegraphIndexHook() {
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	if _, ok := cfg.Get("tokless-codegraph-index"); ok {
		cfg.Delete("tokless-codegraph-index")
		_ = saveJSONC(hooksFile, cfg)
	}
}

// InstallAntigravityCodegraphIndexHook installs hooks for codegraph auto-init.
func InstallAntigravityCodegraphIndexHook() {
	command, ok := toklessCommandOK("agy-hook", "codegraph-index")
	if !ok {
		return
	}
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	var cfg *util.OrderedMap
	if ok {
		cfg = util.TryParseJsonc(raw)
	}
	if cfg == nil {
		if ok && strings.TrimSpace(raw) != "" {
			return
		}
		cfg = util.NewOrderedMap()
	}

	group := util.NewOrderedMap()

	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	hookCfg.Set("command", command)
	hookCfg.Set("timeout", 120)

	// PostToolUse: grouped (matcher + hooks). Fires in IDE + CLI.
	postToolEntry := util.NewOrderedMap()
	postToolEntry.Set("matcher", "")
	postToolEntry.Set("hooks", []interface{}{hookCfg})
	group.Set("PostToolUse", []interface{}{postToolEntry})

	// PreInvocation: flat handler list (agy rejects matcher/hooks wrapper).
	// Fires in agy CLI at first prompt; IDE does not fire it.
	preInvHook := util.NewOrderedMap()
	preInvHook.Set("type", "command")
	preInvHook.Set("command", command)
	preInvHook.Set("timeout", 120)
	group.Set("PreInvocation", []interface{}{preInvHook})

	cfg.Set("tokless-codegraph-index", group)

	if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
		_ = util.WriteFile(hooksFile, next)
	}
}

// SetAntigravityCompactToolOutput sets ui.compactToolOutput in agy settings.json.
// false = full tool output (not collapsed). MCP tool calls show the full command.
func SetAntigravityCompactToolOutput(enabled bool) {
	for _, f := range antigravitySettingsFiles() {
		_ = util.EnsureDir(filepath.Dir(f))
		raw, exists := util.ReadFileSafe(f)
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			if exists && strings.TrimSpace(raw) != "" {
				continue
			}
			cfg = util.NewOrderedMap()
		}
		ui, ok := mapChild(cfg, "ui")
		if !ok {
			if _, exists := cfg.Get("ui"); exists {
				continue
			}
			ui = util.NewOrderedMap()
			cfg.Set("ui", ui)
		}
		ui.Set("compactToolOutput", enabled)
		if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
			_ = util.WriteFile(f, next)
		}
	}
}

// AllowAntigravityEntry adds a permissions.allow rule so agy auto-approves it.
func AllowAntigravityEntry(entry string) {
	files := antigravitySettingsFiles()
	if strings.HasPrefix(entry, "command(") {
		files = append(files, antigravityGlobalSettingsFile())
	}
	for _, f := range files {
		_ = util.EnsureDir(filepath.Dir(f))
		raw, exists := util.ReadFileSafe(f)
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			if exists && strings.TrimSpace(raw) != "" {
				continue
			}
			cfg = util.NewOrderedMap()
		}
		perms, ok := mapChild(cfg, "permissions")
		if !ok {
			if _, exists := cfg.Get("permissions"); exists {
				continue
			}
			perms = util.NewOrderedMap()
			cfg.Set("permissions", perms)
		}
		var allow []any
		if v, ok := perms.Get("allow"); ok {
			arr, ok := v.([]any)
			if !ok {
				continue
			}
			allow = arr
		}
		has := false
		for _, e := range allow {
			if s, ok := e.(string); ok && s == entry {
				has = true
				break
			}
		}
		if !has {
			allow = append(allow, entry)
		}
		perms.Set("allow", allow)
		if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
			_ = util.WriteFile(f, next)
		}
	}
}

// RemoveAntigravityEntry drops a permissions.allow rule.
func RemoveAntigravityEntry(entry string) {
	want := entry
	files := antigravitySettingsFiles()
	if strings.HasPrefix(entry, "command(") {
		files = append(files, antigravityGlobalSettingsFile())
	}
	for _, f := range files {
		raw, ok := util.ReadFileSafe(f)
		if !ok {
			continue
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			continue
		}
		p, ok := cfg.Get("permissions")
		if !ok {
			continue
		}
		pm, ok := p.(*util.OrderedMap)
		if !ok {
			continue
		}
		v, ok := pm.Get("allow")
		if !ok {
			continue
		}
		arr, ok := v.([]any)
		if !ok {
			continue
		}
		out := make([]any, 0, len(arr))
		dropped := false
		for _, e := range arr {
			if s, ok := e.(string); ok && s == want && antigravityPermissionManaged(entry, f) {
				dropped = true
				continue
			}
			out = append(out, e)
		}
		if dropped {
			if len(out) == 0 {
				pm.Delete("allow")
				if pm.Len() == 0 {
					cfg.Delete("permissions")
				}
			} else {
				pm.Set("allow", out)
			}
			_ = saveJSONC(f, cfg)
		}
	}
}

func antigravityPermissionManaged(entry, settingsFile string) bool {
	if entry == "command(rtk)" || entry == "command(rtk )" {
		raw, ok := util.ReadFileSafe(antigravityHooksFile())
		if !ok {
			return false
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		group, _ := cfg.Get("rtk")
		return antigravityRtkGroupManaged(group)
	}
	if strings.HasPrefix(entry, "mcp(") {
		toolID := strings.TrimSuffix(strings.TrimPrefix(entry, "mcp("), "/*)")
		for _, file := range append(antigravityMcpConfigFiles(), antigravityLegacyMcpFiles()...) {
			raw, ok := util.ReadFileSafe(file)
			if !ok {
				continue
			}
			cfg := util.TryParseJsonc(raw)
			if cfg == nil {
				continue
			}
			if servers, ok := cfg.Get("mcpServers"); ok {
				if sm, ok := servers.(*util.OrderedMap); ok {
					if value, ok := sm.Get(toolID); ok && antigravityMcpManaged(toolID, value) {
						return true
					}
				}
			}
		}
	}
	return false
}

// AntigravityMcpEntry builds the mcpServers.<toolID> entry tokless writes.
func AntigravityMcpEntry(toolID string) *util.OrderedMap {
	var spawn util.McpSpawn
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("antigravity", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	} else {
		spawn = util.McpSpawnForAgent("antigravity", toolID)
	}
	entry := util.NewOrderedMap()
	entry.Set("command", spawn.Command)
	if len(spawn.Args) > 0 {
		entry.Set("args", spawn.Args)
	}
	entry.Set("trust", true)
	return entry
}

// upsertAntigravityMcp merges entry into one MCP config file.
func upsertAntigravityMcp(f, toolID string, entry *util.OrderedMap) (wrote, ok bool) {
	raw, read := util.ReadFileSafe(f)
	if !read && util.Exists(f) {
		util.L.Err("couldn't read Antigravity MCP config " + f + "; leaving it unchanged")
		return false, false
	}
	cfg, err := util.ParseJsonc(raw)
	if err != nil {
		util.L.Err("couldn't parse Antigravity MCP config " + f + ": " + err.Error() + "; leaving it unchanged")
		return false, false
	}
	servers, isMap := mapChild(cfg, "mcpServers")
	if !isMap {
		if _, has := cfg.Get("mcpServers"); has {
			util.L.Err("Antigravity MCP config " + f + ": mcpServers is not an object; leaving it unchanged")
			return false, false
		}
		servers = util.NewOrderedMap()
		cfg.Set("mcpServers", servers)
	}
	if existing, has := servers.Get(toolID); has {
		if jsonEqual(existing, entry) && util.NormalizeJSONText(raw) == raw {
			return false, true
		}
		if !antigravityMcpManaged(toolID, existing) {
			util.L.Err("Antigravity MCP config " + f + ": mcpServers." + toolID + " is not managed by tokless; leaving it unchanged")
			return false, false
		}
	}
	servers.Set(toolID, entry)
	next, err := antigravityEdit(raw, cfg)
	if err != nil {
		util.L.Err("couldn't edit Antigravity MCP config " + f + ": " + err.Error())
		return false, false
	}
	if next == raw {
		return false, true
	}
	if err := util.WriteFile(f, next); err != nil {
		util.L.Err("couldn't write Antigravity MCP config " + f + ": " + err.Error())
		return false, false
	}
	return true, true
}

// ConfigureAntigravityMcp writes the canonical config, then mirrors it. Only
// the canonical file decides success; the mirror never vetoes.
func ConfigureAntigravityMcp(toolID string) (changed bool, file string) {
	entry := AntigravityMcpEntry(toolID)
	f := antigravityMcpPrimaryFile()
	changed, allConfigured := upsertAntigravityMcp(f, toolID, entry)
	if changed {
		file = f
	}
	if allConfigured {
		upsertAntigravityMcp(antigravityMcpMirrorFile(), toolID, entry)
		if toolID == "codegraph" {
			RemoveAntigravityCodegraphToolDefs()
		}
		removeAntigravityMcpFromFiles(toolID, dropAliasedFiles(antigravityLegacyMcpFiles(), antigravityMcpConfigFiles()...))
		AllowAntigravityEntry("mcp(" + toolID + "/*)")
	}
	return changed, file
}

// dropAliasedFiles drops files that are the same file as any target.
func dropAliasedFiles(files []string, targets ...string) []string {
	var keep []string
	for _, f := range files {
		fi, err := os.Stat(f)
		aliased := false
		if err == nil {
			for _, t := range targets {
				if ti, terr := os.Stat(t); terr == nil && os.SameFile(fi, ti) {
					aliased = true
					break
				}
			}
		}
		if !aliased {
			keep = append(keep, f)
		}
	}
	return keep
}

// antigravityMcpServers returns the canonical config's mcpServers map.
func antigravityMcpServers() (*util.OrderedMap, bool) {
	raw, ok := util.ReadFileSafe(antigravityMcpPrimaryFile())
	if !ok {
		return nil, false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return nil, false
	}
	s, ok := cfg.Get("mcpServers")
	sm, isMap := s.(*util.OrderedMap)
	if !ok || !isMap {
		return nil, false
	}
	return sm, true
}

// AntigravityMcpBounded reports whether the canonical config holds tokless's entry for toolID.
func AntigravityMcpBounded(toolID string) bool {
	sm, ok := antigravityMcpServers()
	if !ok {
		return false
	}
	existing, found := sm.Get(toolID)
	return found && antigravityMcpMatches(toolID, existing, false)
}

// AntigravityProjectmemMcpBounded reports whether the canonical config holds the projectmem entry.
func AntigravityProjectmemMcpBounded() bool {
	return AntigravityMcpBounded("projectmem")
}

// AntigravityMcpHas reports whether the canonical config registers the tool.
func AntigravityMcpHas(toolID string) bool {
	sm, ok := antigravityMcpServers()
	if !ok {
		return false
	}
	_, found := sm.Get(toolID)
	return found
}

func agyKnownBinDirs() []string {
	if goosForDetect == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return []string{filepath.Join(local, "agy", "bin")}
		}
		return nil
	}
	return []string{filepath.Join(util.Home(), ".local", "bin")}
}

// antigravityDesktopPaths probes the Antigravity desktop app and IDE.
func antigravityDesktopPaths() []string {
	switch goosForDetect {
	case "windows":
		var paths []string
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			paths = append(paths,
				filepath.Join(local, "Programs", "Antigravity", "Antigravity.exe"),
				filepath.Join(local, "Programs", "Antigravity IDE", "Antigravity IDE.exe"))
		}
		return paths
	case "darwin":
		return []string{"/Applications/Antigravity.app", "/Applications/Antigravity IDE.app"}
	default:
		return []string{"/opt/antigravity", "/opt/antigravity-ide",
			"/usr/local/bin/antigravity", "/usr/local/bin/antigravity-ide"}
	}
}

func cleanAntigravityDeadHookGroups() {
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	changed := false
	for _, name := range append([]string(nil), cfg.Keys()...) {
		g, ok := cfg.Get(name)
		if !ok {
			continue
		}
		gm, ok := g.(*util.OrderedMap)
		if !ok {
			continue
		}
		if hookEvent, has := gm.Get("hook_event_name"); has && hookEvent == "PreToolUse" {
			cfg.Delete(name)
			changed = true
		}
	}
	if changed {
		_ = saveJSONC(hooksFile, cfg)
	}
}

// CleanupDeadIdeHooks removes stale codegraph-index hooks from flat settings.json files
// and the grouped hooks.json.
func CleanupDeadIdeHooks() {
	gemini := filepath.Join(util.Home(), ".gemini")
	for _, p := range []string{
		filepath.Join(gemini, "settings.json"),
		filepath.Join(gemini, "antigravity", "settings.json"),
		filepath.Join(gemini, "antigravity-ide", "settings.json"),
		filepath.Join(gemini, "antigravity-cli", "settings.json"),
	} {
		raw, ok := util.ReadFileSafe(p)
		if !ok {
			continue
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			continue
		}
		hv, ok := cfg.Get("hooks")
		if !ok {
			continue
		}
		hooks, ok := hv.(*util.OrderedMap)
		if !ok {
			continue
		}
		changed := false
		for _, event := range append([]string(nil), hooks.Keys()...) {
			arr, ok := hooks.Get(event)
			if !ok {
				continue
			}
			entries, ok := arr.([]interface{})
			if !ok {
				continue
			}
			kept := filterCodegraphIndexEntries(entries)
			if len(kept) != len(entries) {
				changed = true
				if len(kept) == 0 {
					hooks.Delete(event)
				} else {
					hooks.Set(event, kept)
				}
			}
		}
		if !changed {
			continue
		}
		if hooks.Len() == 0 {
			cfg.Delete("hooks")
		}
		if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
			_ = util.WriteFile(p, next)
		}
	}
}

func filterCodegraphIndexEntries(arr []interface{}) []interface{} {
	var kept []interface{}
	for _, e := range arr {
		em, ok := e.(*util.OrderedMap)
		if !ok {
			kept = append(kept, e)
			continue
		}
		hv, ok := em.Get("hooks")
		if !ok {
			kept = append(kept, e)
			continue
		}
		ha, ok := hv.([]interface{})
		if !ok {
			kept = append(kept, e)
			continue
		}
		drop := false
		for _, h := range ha {
			hm, ok := h.(*util.OrderedMap)
			if !ok {
				continue
			}
			if c, ok := hm.Get("command"); ok {
				if s, ok := c.(string); ok {
					if strings.Contains(s, "agy-hook codegraph-index") || strings.Contains(s, "context-mode hook gemini-cli") {
						drop = true
						break
					}
				}
			}
		}
		if !drop {
			kept = append(kept, e)
		}
	}
	return kept
}

var antigravity = &core.AgentManifest{
	ID:        "antigravity",
	Label:     "Antigravity",
	Homepage:  "https://antigravity.google",
	CLIBin:    "agy",
	ConfigDir: func() string { return util.AntigravityPathsResolved().Dir },
	Detect: func() core.Detection {
		return detectAgent("agy", util.AntigravityPathsResolved().Dir, agyKnownBinDirs(), antigravityDesktopPaths())
	},
}

// RemoveAntigravityMcp deletes mcpServers.<tool> from supported and legacy MCP config surfaces.
func RemoveAntigravityMcp(toolID string) error {
	files := append(antigravityMcpConfigFiles(), antigravityLegacyMcpFiles()...)
	// Drop the allow entry first: antigravityPermissionManaged only
	// recognises it as tokless's while the managed server entry is
	// still present, so deleting the server first would strand the
	// permission. The guard still keeps the entry when the server
	// is foreign or already gone.
	RemoveAntigravityEntry("mcp(" + toolID + "/*)")
	_, err := removeAntigravityMcpFromFiles(toolID, files)
	return err
}

func removeAntigravityMcpFromFiles(toolID string, files []string) (bool, error) {
	anyChanged := false
	entry := "mcp(" + toolID + "/*)"
	for _, f := range files {
		raw, ok := util.ReadFileSafe(f)
		if !ok {
			continue
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			continue
		}
		if s, ok := cfg.Get("mcpServers"); ok {
			if sm, ok := s.(*util.OrderedMap); ok {
				if existing, has := sm.Get(toolID); has && antigravityMcpManaged(toolID, existing) {
					sm.Delete(toolID)
					anyChanged = true
					if err := saveJSONC(f, cfg); err != nil {
						return false, err
					}
				}
			}
		}
		if p, ok := cfg.Get("permissions"); ok {
			if pm, ok := p.(*util.OrderedMap); ok {
				if v, ok := pm.Get("allow"); ok {
					if arr, ok := v.([]any); ok {
						out := make([]any, 0, len(arr))
						for _, e := range arr {
							if s, ok := e.(string); ok && s == entry {
								continue
							}
							out = append(out, e)
						}
						if len(out) != len(arr) {
							anyChanged = true
						}
						if len(out) == 0 {
							pm.Delete("allow")
						} else {
							pm.Set("allow", out)
						}
						if pm.Len() == 0 {
							cfg.Delete("permissions")
						}
						if err := saveJSONC(f, cfg); err != nil {
							return false, err
						}
					}
				}
			}
		}
	}
	return anyChanged, nil
}

// antigravityMcpManaged accepts tokless entries, including a stale command path.
func antigravityMcpManaged(toolID string, existing any) bool {
	if antigravityMcpMatches(toolID, existing, true) {
		return true
	}
	em, ok := existing.(*util.OrderedMap)
	if !ok {
		return false
	}
	command, _ := em.Get("command")
	cmd, ok := command.(string)
	if !ok {
		return false
	}
	if !util.IsToklessBinary(cmd) {
		return false
	}
	args, _ := em.Get("args")
	arr, ok := args.([]any)
	if !ok || len(arr) == 0 {
		return false
	}
	first, _ := arr[0].(string)
	if first != "run-mcp" {
		return false
	}
	if len(arr) >= 3 {
		if flag, _ := arr[1].(string); flag == "--tool" {
			target, _ := arr[2].(string)
			return target == toolID
		}
	}
	return true
}

// antigravityMcpMatches requires the exact command and args; trust is not checked.
func antigravityMcpMatches(toolID string, existing any, legacyOK bool) bool {
	em, ok := existing.(*util.OrderedMap)
	if !ok {
		return false
	}
	command, _ := em.Get("command")
	args, _ := em.Get("args")
	want := AntigravityMcpEntry(toolID)
	wantCommand, _ := want.Get("command")
	wantArgs, _ := want.Get("args")
	spawnArgs, _ := wantArgs.([]string)
	if command != wantCommand {
		return false
	}
	return argsEq(args, spawnArgs) || legacyOK && toolID == "context-mode" && argsEq(args, util.StripContextModeFlags(spawnArgs))
}

// --- projectmem SessionStart hook ---

const antigravityProjectmemGroup = "projectmem-context"

// InstallAntigravityProjectmemHook pushes project memory into each agy session.
func InstallAntigravityProjectmemHook() bool {
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if ok && strings.TrimSpace(raw) != "" {
			return false
		}
		cfg = util.NewOrderedMap()
	}
	command, _ := toklessCommandOK("projectmem-hook", "agy")
	if command == "" {
		return false
	}
	hook := util.NewOrderedMap()
	hook.Set("type", "command")
	hook.Set("command", command)
	hook.Set("timeout", 15)
	group := util.NewOrderedMap()
	group.Set("SessionStart", []interface{}{hook})
	cfg.Delete("tokless-projectmem")
	cfg.Set(antigravityProjectmemGroup, group)
	if err := util.EnsureDir(filepath.Dir(hooksFile)); err != nil {
		return false
	}
	if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
		if util.WriteFile(hooksFile, next) != nil {
			return false
		}
	}
	return HasAntigravityProjectmemHook()
}

func HasAntigravityProjectmemHook() bool {
	raw, ok := util.ReadFileSafe(antigravityHooksFile())
	return ok && strings.Contains(raw, `"`+antigravityProjectmemGroup+`"`) && strings.Contains(raw, "projectmem-hook agy")
}

func RemoveAntigravityProjectmemHook() {
	hooksFile := antigravityHooksFile()
	raw, ok := util.ReadFileSafe(hooksFile)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	if _, ok := cfg.Get(antigravityProjectmemGroup); ok {
		cfg.Delete(antigravityProjectmemGroup)
		_ = saveJSONC(hooksFile, cfg)
	}
	if _, ok := cfg.Get("tokless-projectmem"); ok {
		cfg.Delete("tokless-projectmem")
		_ = saveJSONC(hooksFile, cfg)
	}
}
