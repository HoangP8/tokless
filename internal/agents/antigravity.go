package agents

import (
	"encoding/json"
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

// --- managed hook-group shapes ---
//
// A hooks.json group name alone ("rtk", "context-mode", ...) is not proof
// tokless wrote it: a user group with the same name must survive install
// (no overwrite) and unwire (no delete). Overwrite/delete therefore require
// the exact shape tokless writes, tolerating only known legacy variance
// (empty matcher, a numeric timeout, a stale tokless executable path, a
// grouped instead of flat handler, or a subset of the group's events from
// an older install). Any extra event, entry, hook, or key is foreign.

type antigravityHookSpec struct {
	matcher string
	flat    bool // handler objects directly, not {matcher, hooks:[...]}
	command func(string) bool
	// exact is the verify form: every event present, matcher and timeout
	// exactly as written today. timeout "" with exact means no timeout key.
	exact   bool
	timeout string
	// allowMissingType is for legacy cleanup only: older hook objects may
	// omit "type". A present-but-different type is still foreign.
	allowMissingType bool
}

func antigravityExactCommand(want string) func(string) bool {
	return func(command string) bool { return want != "" && command == want }
}

func antigravityToklessCommand(args ...string) func(string) bool {
	return func(command string) bool { return toklessManagedCommand(command, args...) }
}

func antigravityKeysSubset(m *util.OrderedMap, allowed ...string) bool {
	for _, key := range m.Keys() {
		found := false
		for _, a := range allowed {
			if key == a {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func antigravityHookObjectManaged(value any, spec antigravityHookSpec) bool {
	hook, ok := value.(*util.OrderedMap)
	if !ok || !antigravityKeysSubset(hook, "type", "command", "timeout") {
		return false
	}
	if typ, hasType := hook.Get("type"); typ != "command" && (hasType || !spec.allowMissingType) {
		return false
	}
	command, _ := hook.Get("command")
	commandText, ok := command.(string)
	if !ok || spec.command == nil || !spec.command(commandText) {
		return false
	}
	timeout, hasTimeout := hook.Get("timeout")
	if spec.exact {
		if spec.timeout == "" {
			return !hasTimeout
		}
		return hasTimeout && antigravityTimeoutText(timeout) == spec.timeout
	}
	return !hasTimeout || antigravityTimeoutText(timeout) != ""
}

func antigravityTimeoutText(value any) string {
	// TryParseJsonc decodes numbers as json.Number.
	if v, ok := value.(json.Number); ok {
		return v.String()
	}
	return ""
}

func antigravityGroupedEntryManaged(value any, spec antigravityHookSpec) bool {
	entry, ok := value.(*util.OrderedMap)
	if !ok || !antigravityKeysSubset(entry, "matcher", "hooks") {
		return false
	}
	matcher, hasMatcher := entry.Get("matcher")
	if spec.exact {
		if !hasMatcher || matcher != spec.matcher {
			return false
		}
	} else if hasMatcher && matcher != spec.matcher && matcher != "" {
		return false
	}
	hooks, hasHooks := entry.Get("hooks")
	if !hasHooks {
		return false
	}
	arr, ok := hooks.([]interface{})
	return ok && len(arr) == 1 && antigravityHookObjectManaged(arr[0], spec)
}

func antigravityEventManaged(value any, spec antigravityHookSpec) bool {
	arr, ok := value.([]interface{})
	if !ok || len(arr) != 1 {
		return false
	}
	if spec.flat {
		if antigravityHookObjectManaged(arr[0], spec) {
			return true
		}
		// Legacy installs wrote flat events grouped; verify (exact) must not.
		return !spec.exact && antigravityGroupedEntryManaged(arr[0], spec)
	}
	return antigravityGroupedEntryManaged(arr[0], spec)
}

func antigravityGroupManaged(value any, events map[string]antigravityHookSpec, exact bool) bool {
	group, ok := value.(*util.OrderedMap)
	if !ok {
		return false
	}
	eventCount := 0
	for _, key := range group.Keys() {
		v, _ := group.Get(key)
		if key == "enabled" {
			if _, ok := v.(bool); !ok {
				return false
			}
			continue
		}
		if v == nil {
			// Older installs wrote null placeholders for unused events.
			continue
		}
		spec, ok := events[key]
		if !ok {
			return false
		}
		eventCount++
		if !antigravityEventManaged(v, spec) {
			return false
		}
	}
	if eventCount == 0 || (exact && eventCount != len(events)) {
		return false
	}
	return true
}

func antigravityGroupEnabled(value any) (any, bool) {
	group, ok := value.(*util.OrderedMap)
	if !ok {
		return nil, false
	}
	enabled, ok := group.Get("enabled")
	if !ok {
		return nil, false
	}
	if _, ok := enabled.(bool); !ok {
		return nil, false
	}
	return enabled, true
}

func antigravityCopyEnabled(dst *util.OrderedMap, existing ...any) {
	for _, v := range existing {
		if enabled, ok := antigravityGroupEnabled(v); ok {
			dst.Set("enabled", enabled)
			return
		}
	}
}

// antigravityGroupEmpty reports whether a group has nothing left except an
// optional boolean enabled key and legacy null event placeholders.
func antigravityGroupEmpty(group *util.OrderedMap) bool {
	for _, key := range group.Keys() {
		v, _ := group.Get(key)
		if v == nil {
			continue
		}
		if key == "enabled" {
			if _, ok := v.(bool); ok {
				continue
			}
		}
		return false
	}
	return true
}

// filterAntigravityGroupEvents surgically strips managed hooks from every
// event in group, deleting emptied events. It reports whether anything changed.
func filterAntigravityGroupEvents(group *util.OrderedMap, dropCommand func(string) bool) bool {
	changed := false
	for _, event := range append([]string(nil), group.Keys()...) {
		if event == "enabled" {
			continue
		}
		v, ok := group.Get(event)
		if !ok || v == nil {
			continue
		}
		entries, ok := v.([]interface{})
		if !ok {
			continue
		}
		kept, entriesChanged := filterAntigravityHookEntries(entries, dropCommand)
		if !entriesChanged {
			continue
		}
		changed = true
		if len(kept) == 0 {
			group.Delete(event)
		} else {
			group.Set(event, kept)
		}
	}
	return changed
}

// removeAntigravityHookGroup strips only hooks matching dropCommand from the
// named group. Foreign hooks and events survive; the group itself is removed
// only when nothing but enabled/null placeholders would remain.
func removeAntigravityHookGroup(cfg *util.OrderedMap, name string, dropCommand func(string) bool) bool {
	value, ok := cfg.Get(name)
	if !ok {
		return false
	}
	group, ok := value.(*util.OrderedMap)
	if !ok {
		return false
	}
	if !filterAntigravityGroupEvents(group, dropCommand) {
		return false
	}
	if antigravityGroupEmpty(group) {
		cfg.Delete(name)
	}
	return true
}

const antigravityContextModeMatcher = "run_command|view_file|grep_search|web_fetch|read_url_content"

func antigravityContextModeGroupManaged(value any) bool {
	return antigravityGroupManaged(value, map[string]antigravityHookSpec{
		"PreToolUse": {matcher: antigravityContextModeMatcher, command: antigravityExactCommand(antigravityContextModeHookCommand)},
	}, false)
}

func antigravityRtkCommandManaged(command string) bool {
	if toklessManagedCommand(command, "rtk-hook", "agy") {
		return true
	}
	// Legacy rewrite-script hook, only at the tokless-owned paths.
	fields := util.SplitCommand(strings.TrimSpace(command))
	if len(fields) != 1 {
		return false
	}
	path := strings.ReplaceAll(strings.Trim(fields[0], `"'`), "\\", "/")
	return strings.HasSuffix(path, "/.gemini/config/tokless/rtk-rewrite.sh") ||
		strings.HasSuffix(path, "/.gemini/config/tokless-rtk-rewrite.sh")
}

func antigravityRtkGroupManaged(value any) bool {
	return antigravityGroupManaged(value, map[string]antigravityHookSpec{
		"PreToolUse": {matcher: "run_command", command: antigravityRtkCommandManaged},
	}, false)
}

func antigravityCodegraphCommandManaged(command string) bool {
	return toklessManagedCommand(command, "agy-hook", "codegraph-index") ||
		toklessManagedCommand(command, "agy-hook", "codegraph-index", "--sync")
}

func antigravityCodegraphGroupManaged(value any) bool {
	spec := antigravityHookSpec{command: antigravityCodegraphCommandManaged}
	flat := spec
	flat.flat = true
	return antigravityGroupManaged(value, map[string]antigravityHookSpec{
		"PostToolUse":   spec,
		"PreInvocation": flat,
	}, false)
}

func antigravityProjectmemCommandManaged(command string) bool {
	return toklessManagedCommand(command, "projectmem-hook", "agy")
}

func antigravityProjectmemGroupManaged(value any) bool {
	return antigravityGroupManaged(value, map[string]antigravityHookSpec{
		"SessionStart": {flat: true, command: antigravityProjectmemCommandManaged},
	}, false)
}

// antigravityLegacyContextModeCommand matches only the exact legacy
// context-mode hook invocations tokless used to write for Antigravity, not
// any command merely mentioning context-mode.
func antigravityLegacyContextModeCommand(command string) bool {
	if i := strings.Index(command, " --script "); i > 0 {
		if strings.TrimSpace(command[i+len(" --script "):]) == "" {
			return false
		}
		command = command[:i]
	}
	fields := util.SplitCommand(strings.TrimSpace(command))
	platforms := map[string]bool{
		"antigravity-cli": true, "antigravity": true, "agy": true, "gemini-cli": true,
	}
	if len(fields) == 4 && fields[0] == "context-mode" && fields[1] == "hook" {
		return platforms[fields[2]]
	}
	if len(fields) == 4 && fields[1] == "context-mode-hook" && platforms[fields[2]] {
		return util.IsToklessBinary(strings.Trim(fields[0], `"'`))
	}
	return false
}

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
	group, ok := cfg.Get("context-mode")
	return ok && antigravityGroupManaged(group, map[string]antigravityHookSpec{
		"PreToolUse": {matcher: antigravityContextModeMatcher, command: antigravityExactCommand(antigravityContextModeHookCommand), exact: true, timeout: "10"},
	}, true)
}

// InstallAntigravityContextModeHook installs a minimal PreToolUse hook. A
// foreign group already named "context-mode" is preserved, not overwritten.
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
	var enabled any
	hasEnabled := false
	if existing, exists := cfg.Get("context-mode"); exists {
		if !antigravityContextModeGroupManaged(existing) {
			return
		}
		enabled, hasEnabled = antigravityGroupEnabled(existing)
	}

	hookCfg := util.NewOrderedMap()
	hookCfg.Set("type", "command")
	hookCfg.Set("command", antigravityContextModeHookCommand)
	hookCfg.Set("timeout", 10)

	entry := util.NewOrderedMap()
	entry.Set("matcher", antigravityContextModeMatcher)
	entry.Set("hooks", []interface{}{hookCfg})

	group := util.NewOrderedMap()
	if hasEnabled {
		group.Set("enabled", enabled)
	}
	group.Set("PreToolUse", []interface{}{entry})

	cfg.Set("context-mode", group)

	if next, err := antigravityEdit(raw, cfg); err == nil && next != raw {
		_ = util.WriteFile(hooksFile, next)
	}
}

// RemoveAntigravityContextModeHook removes the context-mode hook group only
// when it still has the managed shape; a foreign group is preserved.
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
	if group, ok := cfg.Get("context-mode"); ok && antigravityContextModeGroupManaged(group) {
		cfg.Delete("context-mode")
		if cfg.Len() == 0 {
			_ = os.Remove(hooksFile)
			return
		}
		_ = saveJSONC(hooksFile, cfg)
	}
}

// removeLegacyAntigravityContextModePluginDir removes the legacy plugin dir
// only when it holds nothing but a hooks.json whose commands are all legacy
// context-mode invocations; a user plugin of the same name is preserved.
func removeLegacyAntigravityContextModePluginDir() {
	dir := filepath.Join(util.Home(), ".gemini", "config", "plugins", "context-mode")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "hooks.json" || entries[0].IsDir() {
		return
	}
	raw, ok := util.ReadFileSafe(filepath.Join(dir, "hooks.json"))
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	commands := antigravityCollectCommands(cfg)
	if len(commands) == 0 {
		return
	}
	for _, command := range commands {
		if !antigravityLegacyContextModeCommand(command) {
			return
		}
	}
	_ = os.RemoveAll(dir)
}

// antigravityCollectCommands returns every "command" string in a parsed
// hooks structure, at any nesting depth.
func antigravityCollectCommands(value any) []string {
	var commands []string
	switch v := value.(type) {
	case *util.OrderedMap:
		for _, key := range v.Keys() {
			child, _ := v.Get(key)
			if key == "command" {
				if s, ok := child.(string); ok {
					commands = append(commands, s)
				}
				continue
			}
			commands = append(commands, antigravityCollectCommands(child)...)
		}
	case []interface{}:
		for _, item := range v {
			commands = append(commands, antigravityCollectCommands(item)...)
		}
	}
	return commands
}

// antigravityLegacyContextModeGroupManaged reports whether a legacy-named
// group ("ctx", "tokless-context-mode") consists solely of legacy
// context-mode hooks, including the empty-hooks shape older installs left.
func antigravityLegacyContextModeGroupManaged(name string, value any) bool {
	group, ok := value.(*util.OrderedMap)
	if !ok {
		return false
	}
	eventCount := 0
	for _, event := range group.Keys() {
		v, _ := group.Get(event)
		if event == "enabled" {
			if _, ok := v.(bool); !ok {
				return false
			}
			continue
		}
		if v == nil {
			// Older installs wrote null placeholders for unused events.
			continue
		}
		eventCount++
		entries, ok := v.([]interface{})
		if !ok || len(entries) == 0 {
			return false
		}
		for _, item := range entries {
			entry, ok := item.(*util.OrderedMap)
			if !ok {
				return false
			}
			if hooksValue, hasHooks := entry.Get("hooks"); hasHooks {
				if !antigravityKeysSubset(entry, "matcher", "hooks") {
					return false
				}
				hooks, ok := hooksValue.([]interface{})
				if !ok {
					return false
				}
				if len(hooks) == 0 {
					matcher, _ := entry.Get("matcher")
					if name != "tokless-context-mode" || event != "PreToolUse" || matcher != "" || len(entries) != 1 || eventCount != 1 {
						return false
					}
					continue
				}
				for _, hook := range hooks {
					if !antigravityHookObjectManaged(hook, antigravityHookSpec{command: antigravityLegacyContextModeCommand, allowMissingType: true}) {
						return false
					}
				}
				continue
			}
			if !antigravityHookObjectManaged(entry, antigravityHookSpec{command: antigravityLegacyContextModeCommand, allowMissingType: true}) {
				return false
			}
		}
	}
	return eventCount > 0
}

// CleanupLegacyAntigravityContextMode removes legacy context-mode hook
// surfaces. Only exact legacy invocations are removed, surgically: foreign
// hooks sharing an entry or group, and commands merely mentioning
// context-mode, are preserved.
//
// It intentionally scans every group, not only legacy group names: old tokless
// releases wrote context-mode hooks under "ctx", "tokless-context-mode", and
// "context-mode", and users sometimes copied them elsewhere. Only exact legacy
// context-mode invocations are removed, so unrelated foreign hooks survive.
func CleanupLegacyAntigravityContextMode() {
	removeLegacyAntigravityContextModePluginDir()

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
	for _, groupName := range append([]string(nil), cfg.Keys()...) {
		groupObj, ok := cfg.Get(groupName)
		if !ok {
			continue
		}
		if (groupName == "ctx" || groupName == "tokless-context-mode") &&
			antigravityLegacyContextModeGroupManaged(groupName, groupObj) {
			cfg.Delete(groupName)
			changed = true
			continue
		}
		group, ok := groupObj.(*util.OrderedMap)
		if !ok {
			continue
		}
		groupChanged := false
		for _, event := range append([]string(nil), group.Keys()...) {
			v, ok := group.Get(event)
			if !ok {
				continue
			}
			entries, ok := v.([]interface{})
			if !ok {
				continue
			}
			kept, entriesChanged := filterContextModeHookEntries(entries)
			if entriesChanged {
				changed = true
				groupChanged = true
				if len(kept) == 0 {
					group.Delete(event)
				} else {
					group.Set(event, kept)
				}
			}
		}
		if groupChanged && antigravityGroupEmpty(group) {
			cfg.Delete(groupName)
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

	var existingRtk any
	if existing, exists := cfg.Get("rtk"); exists {
		if !antigravityRtkGroupManaged(existing) {
			util.L.Warn("Antigravity " + hooksFile + `: group "rtk" is not managed by tokless; leaving it unchanged`)
			return false
		}
		existingRtk = existing
	}

	rtkGroup := util.NewOrderedMap()
	antigravityCopyEnabled(rtkGroup, existingRtk)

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
	// Legacy script cleanup is independent of hooks.json parseability.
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
	if removeAntigravityHookGroup(cfg, "rtk", antigravityRtkCommandManaged) {
		_ = saveJSONC(hooksFile, cfg)
	}
}

// HasAntigravityRtkHook reports loose presence: the rtk group holds any
// tokless rtk handler, even if mixed with foreign hooks or events.
func HasAntigravityRtkHook() bool {
	raw, ok := util.ReadFileSafe(antigravityHooksFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	group, ok := cfg.Get("rtk")
	return ok && antigravityRtkGroupHasCommand(group)
}

func antigravityRtkGroupHasCommand(value any) bool {
	for _, command := range antigravityCollectCommands(value) {
		if antigravityRtkCommandManaged(command) {
			return true
		}
	}
	return false
}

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
	command := antigravityRtkCommandManaged
	if canonical {
		want, ok := toklessCommandOK("rtk-hook", "agy")
		if !ok {
			return false
		}
		command = antigravityExactCommand(want)
	}
	return antigravityGroupManaged(rtkObj, map[string]antigravityHookSpec{
		"PreToolUse": {matcher: "run_command", command: command, exact: true},
	}, true)
}

const antigravityContextModeHookCommand = "context-mode hook antigravity-cli pretooluse"

// filterAntigravityHookEntries surgically removes only hooks whose command
// matches dropCommand, preserving foreign hooks sharing an entry and
// foreign entries sharing an event. An entry is dropped only when it held
// nothing but removed hooks; a flat handler is dropped only when it has no
// keys beyond the managed hook shape.
func filterAntigravityHookEntries(arr []interface{}, dropCommand func(string) bool) ([]interface{}, bool) {
	var kept []interface{}
	changed := false
	for _, e := range arr {
		em, ok := e.(*util.OrderedMap)
		if !ok {
			kept = append(kept, e)
			continue
		}
		hv, hasHooks := em.Get("hooks")
		if !hasHooks {
			// Flat handler object.
			if antigravityHookObjectManaged(em, antigravityHookSpec{command: dropCommand, allowMissingType: true}) {
				changed = true
				continue
			}
			kept = append(kept, e)
			continue
		}
		ha, ok := hv.([]interface{})
		if !ok {
			kept = append(kept, e)
			continue
		}
		var keptHooks []interface{}
		removed := false
		for _, h := range ha {
			if antigravityHookObjectManaged(h, antigravityHookSpec{command: dropCommand, allowMissingType: true}) {
				removed = true
				continue
			}
			keptHooks = append(keptHooks, h)
		}
		if !removed {
			kept = append(kept, e)
			continue
		}
		changed = true
		if len(keptHooks) == 0 && antigravityKeysSubset(em, "matcher", "hooks") {
			continue
		}
		if keptHooks == nil {
			keptHooks = []interface{}{}
		}
		em.Set("hooks", keptHooks)
		kept = append(kept, e)
	}
	return kept, changed
}

func filterContextModeHookEntries(arr []interface{}) ([]interface{}, bool) {
	return filterAntigravityHookEntries(arr, antigravityLegacyContextModeCommand)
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

// HasAntigravityCodegraphIndexHook reports whether the codegraph index hook
// is installed exactly as written: both events, current command.
func HasAntigravityCodegraphIndexHook() bool {
	raw, ok := util.ReadFileSafe(antigravityHooksFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	group, ok := cfg.Get("tokless-codegraph-index")
	if !ok {
		return false
	}
	command := antigravityExactCommand(toklessCommand("agy-hook", "codegraph-index"))
	return antigravityGroupManaged(group, map[string]antigravityHookSpec{
		"PostToolUse":   {matcher: "", command: command, exact: true, timeout: "120"},
		"PreInvocation": {flat: true, command: command, exact: true, timeout: "120"},
	}, true)
}

// RemoveAntigravityCodegraphIndexHook surgically removes codegraph index
// hooks from hooks.json, preserving foreign hooks and events in the group.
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
	if removeAntigravityHookGroup(cfg, "tokless-codegraph-index", antigravityCodegraphCommandManaged) {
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

	var existingGroup any
	if existing, exists := cfg.Get("tokless-codegraph-index"); exists {
		if !antigravityCodegraphGroupManaged(existing) {
			util.L.Warn("Antigravity " + hooksFile + `: group "tokless-codegraph-index" is not managed by tokless; leaving it unchanged`)
			return
		}
		existingGroup = existing
	}

	group := util.NewOrderedMap()
	antigravityCopyEnabled(group, existingGroup)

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
		return antigravityRtkGroupHasCommand(group)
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

// cleanAntigravityDeadHookGroups removes dead flat PreToolUse groups only
// when every command in the group is a tokless-managed invocation; a
// foreign group that merely carries hook_event_name is preserved.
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
		if hookEvent, has := gm.Get("hook_event_name"); !has || hookEvent != "PreToolUse" {
			continue
		}
		commands := antigravityCollectCommands(gm)
		if len(commands) == 0 {
			continue
		}
		managed := true
		for _, command := range commands {
			if !antigravityDeadHookCommand(command) {
				managed = false
				break
			}
		}
		if managed {
			cfg.Delete(name)
			changed = true
		}
	}
	if changed {
		_ = saveJSONC(hooksFile, cfg)
	}
}

func antigravityDeadHookCommand(command string) bool {
	return antigravityRtkCommandManaged(command) ||
		antigravityLegacyContextModeCommand(command) ||
		antigravityCodegraphCommandManaged(command) ||
		antigravityProjectmemCommandManaged(command)
}

// CleanupDeadIdeHooks removes stale codegraph-index hooks from flat settings.json files
// and the grouped hooks.json.
func CleanupDeadIdeHooks() {
	gemini := filepath.Join(util.Home(), ".gemini")
	// ~/.gemini/settings.json is shared with Gemini CLI; only remove tokless
	// codegraph residue there so upstream context-mode hooks survive. The
	// antigravity-specific settings files are ours to scrub of legacy
	// context-mode hooks tokless used to write.
	sharedGemini := filepath.Join(gemini, "settings.json")
	for _, p := range []string{
		sharedGemini,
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
			filter := filterAntigravityDeadEntries
			if p == sharedGemini {
				filter = filterCodegraphIndexEntries
			}
			kept, entriesChanged := filter(entries)
			if entriesChanged {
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

// filterCodegraphIndexEntries removes only exact stale codegraph invocations,
// not any command mentioning them, and preserves foreign hooks sharing an entry.
func filterCodegraphIndexEntries(arr []interface{}) ([]interface{}, bool) {
	return filterAntigravityHookEntries(arr, antigravityCodegraphCommandManaged)
}

// filterAntigravityDeadEntries removes exact stale codegraph and legacy
// context-mode invocations from antigravity-owned settings files.
func filterAntigravityDeadEntries(arr []interface{}) ([]interface{}, bool) {
	return filterAntigravityHookEntries(arr, func(command string) bool {
		return antigravityCodegraphCommandManaged(command) ||
			antigravityLegacyContextModeCommand(command)
	})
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

// InstallAntigravityProjectmemHook pushes project memory into each agy
// session. Foreign groups under either the current or legacy name are
// preserved and refuse the install rather than being overwritten/deleted.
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
	var existingGroups []any
	for _, name := range []string{antigravityProjectmemGroup, "tokless-projectmem"} {
		if existing, exists := cfg.Get(name); exists {
			if !antigravityProjectmemGroupManaged(existing) {
				util.L.Warn("Antigravity " + hooksFile + `: group "` + name + `" is not managed by tokless; leaving it unchanged`)
				return false
			}
			existingGroups = append(existingGroups, existing)
		}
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
	antigravityCopyEnabled(group, existingGroups...)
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
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	group, ok := cfg.Get(antigravityProjectmemGroup)
	return ok && antigravityGroupManaged(group, map[string]antigravityHookSpec{
		"SessionStart": {flat: true, command: antigravityExactCommand(toklessCommand("projectmem-hook", "agy")), exact: true, timeout: "15"},
	}, true)
}

// RemoveAntigravityProjectmemHook surgically removes projectmem hooks from
// the current and legacy groups, preserving foreign hooks and events.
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
	changed := false
	for _, name := range []string{antigravityProjectmemGroup, "tokless-projectmem"} {
		if removeAntigravityHookGroup(cfg, name, antigravityProjectmemCommandManaged) {
			changed = true
		}
	}
	if changed {
		_ = saveJSONC(hooksFile, cfg)
	}
}
