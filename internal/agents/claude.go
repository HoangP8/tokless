package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// claudeMcpDesired is the mcpServers entry tokless writes for toolID.
func claudeMcpDesired(toolID string) *util.OrderedMap {
	var spawn util.McpSpawn
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("claude", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	} else {
		spawn = util.McpSpawnForAgent("claude", toolID)
	}
	desired := util.NewOrderedMap()
	desired.Set("type", "stdio")
	desired.Set("command", spawn.Command)
	desired.Set("args", toAnySlice(spawn.Args))
	return desired
}

// ClaudeMcpOwned reports whether existing is a tokless-written stdio entry for toolID,
// whatever target path or tokless binary location it records.
func ClaudeMcpOwned(toolID string, existing any) bool {
	em, ok := existing.(*util.OrderedMap)
	if ok && toolID == "codegraph" && util.BunOnlyUnix() {
		return bareCodegraphEntry(em)
	}
	// Codegraph stays exact-only by design (see TestClaudeMcpCodegraphExactOnly).
	if !ok || (toolID != "context-mode" && toolID != "projectmem") {
		return false
	}
	if t, has := em.Get("type"); has && t != "stdio" {
		return false
	}
	cmd, _ := em.Get("command")
	args, _ := em.Get("args")
	list, _ := args.([]any)
	c, _ := cmd.(string)
	return kiloExpectedCommand(toolID, append([]string{c}, stringArgs(list)...))
}

// claudeMcpLoad parses ~/.claude.json and returns its mcpServers map (created in
// memory when absent). A non-empty reason means tokless must not rewrite the file.
func claudeMcpLoad() (raw string, cfg, servers *util.OrderedMap, reason string) {
	file := util.ClaudeCodePaths().GlobalJSON
	raw, exists := util.ReadFileSafe(file)
	if !exists && util.Exists(file) {
		return raw, nil, nil, "~/.claude.json is unreadable"
	}
	cfg = util.TryParseJsonc(raw)
	if cfg == nil && strings.TrimSpace(raw) != "" {
		return raw, nil, nil, "~/.claude.json is not valid JSON"
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	} else if strings.TrimSpace(raw) == "null" { // parses to a map with no storage
		return raw, nil, nil, "~/.claude.json is not a JSON object"
	}
	servers, ok := mapChild(cfg, "mcpServers")
	if !ok {
		if _, has := cfg.Get("mcpServers"); has {
			return raw, nil, nil, "mcpServers in ~/.claude.json is not an object"
		}
		servers = util.NewOrderedMap()
		cfg.Set("mcpServers", servers)
	}
	return raw, cfg, servers, ""
}

// ClaudeMcpRefusal returns "" when ConfigureClaudeMcp(toolID) would write or no-op,
// else a one-line reason it refuses.
func ClaudeMcpRefusal(toolID string) string {
	_, _, servers, reason := claudeMcpLoad()
	if reason != "" {
		return reason
	}
	existing, has := servers.Get(toolID)
	if !has || claudeMcpEqual(existing, claudeMcpDesired(toolID)) || ClaudeMcpOwned(toolID, existing) {
		return ""
	}
	cmd := "unknown"
	if em, ok := existing.(*util.OrderedMap); ok {
		if c, ok := em.Get("command"); ok {
			s, _ := c.(string)
			cmd = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
		}
	}
	what := "is not a tokless-managed entry"
	if util.IsToklessBinary(cmd) {
		what = "uses the tokless command with an unrecognised shape"
	}
	return "existing mcpServers." + toolID + " " + what + " (command=" + cmd + "); run `claude mcp remove " + toolID + "` (user scope) then `tokless`"
}

// ConfigureClaudeMcp writes/updates an MCP stdio entry under ~/.claude.json.
func ConfigureClaudeMcp(toolID string) (changed bool, file string) {
	p := util.ClaudeCodePaths()
	_ = util.EnsureDir(p.Dir)
	raw, cfg, servers, reason := claudeMcpLoad()
	if reason != "" {
		return false, p.GlobalJSON
	}

	desired := claudeMcpDesired(toolID)
	existing, has := servers.Get(toolID)
	owned := ClaudeMcpOwned(toolID, existing)
	switch {
	case !has:
		servers.Set(toolID, desired)
	case claudeMcpEqual(existing, desired) || (owned && claudeMcpSpawnEqual(existing, desired)):
		AllowClaudeMcpTool(toolID)
		AllowClaudeMcpToolProjectLocal(toolID)
		return false, p.GlobalJSON
	case owned:
		em := existing.(*util.OrderedMap)
		for _, k := range []string{"command", "args"} {
			v, _ := desired.Get(k)
			em.Set(k, v)
		}
	default:
		return false, p.GlobalJSON
	}
	if err := util.WriteJSONC(p.GlobalJSON, raw, cfg); err != nil {
		return false, p.GlobalJSON
	}
	AllowClaudeMcpTool(toolID)
	AllowClaudeMcpToolProjectLocal(toolID)
	return true, p.GlobalJSON
}

// AllowClaudeMcpToolProjectLocal adds MCP permissions to project-local .claude/settings.local.json.
func AllowClaudeMcpToolProjectLocal(toolID string) {
	allowClaudeProjectLocalEntries(toolID, claudeMcpPermissionEntries(toolID)...)
}

func claudeMcpPermissionEntries(toolID string) []string {
	if toolID == "codegraph" {
		return []string{"mcp__codegraph__.*", "mcp__codegraph__codegraph_explore"}
	}
	if names := claudeMcpToolNames(toolID); len(names) > 0 {
		entries := make([]string, 0, len(names))
		for _, name := range names {
			entries = append(entries, "mcp__"+toolID+"__"+name)
		}
		return entries
	}
	return []string{"mcp__" + toolID + "__.*"}
}

func claudeMcpToolNames(toolID string) []string {
	switch toolID {
	case "context-mode":
		return []string{"ctx_search", "ctx_execute", "ctx_execute_file", "ctx_batch_execute", "ctx_batch", "ctx_index", "ctx_fetch_and_index"}
	case "codegraph":
		return []string{"codegraph_explore"}
	case "projectmem":
		return ProjectmemMcpToolNames
	}
	return nil
}

// ProjectLocalDisabled is set for an init --no-project run, for code paths that take no RunOpts:
// Claude project-local settings, the Codex project hook scan in verification, legacy Kilo project
// files, and Copilot VS Code files (.vscode/, .github/). Under it, Copilot IDE writes and removals
// are no-ops and Copilot IDE checks report the state wiring would leave, so verification skips them.
var ProjectLocalDisabled bool

// claudeProjectLocalSettings returns the project-local settings path, refusing
// symlinked directories or leaves that would escape the project.
func claudeProjectLocalSettings() (string, bool) {
	if ProjectLocalDisabled {
		return "", false
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	settingsFile, ok := util.SafeProjectPath(cwd, filepath.Join(".claude", "settings.local.json"))
	if !ok {
		return "", false
	}
	if err := util.EnsureDir(filepath.Dir(settingsFile)); err != nil {
		return "", false
	}
	return settingsFile, true
}

func allowClaudeProjectLocalEntries(toolID string, entries ...string) {
	settingsFile, ok := claudeProjectLocalSettings()
	if !ok {
		return
	}

	raw, exists := util.ReadFileSafe(settingsFile)
	if !exists && util.Exists(settingsFile) {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return
		}
		cfg = util.NewOrderedMap()
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		if _, exists := cfg.Get("permissions"); exists {
			return
		}
		perms = util.NewOrderedMap()
		cfg.Set("permissions", perms)
	}
	var allow []any
	seen := map[string]bool{}
	if v, ok := perms.Get("allow"); ok {
		a, ok := v.([]any)
		if !ok {
			return
		}
		allow = a
		for _, x := range allow {
			if s, ok := x.(string); ok {
				seen[s] = true
			}
		}
	}
	beforeWildcard := len(allow)
	if toolID == "context-mode" {
		allow = removeClaudeContextModeWildcard(allow)
	}
	wildcardRemoved := len(allow) != beforeWildcard
	before := len(allow)
	allow = removeClaudeMcpToolEntries(allow, toolID)
	removed := len(allow) != before
	seen = map[string]bool{}
	for _, x := range allow {
		if s, ok := x.(string); ok {
			seen[s] = true
		}
	}
	changed := removed || wildcardRemoved
	for _, entry := range entries {
		if seen[entry] {
			continue
		}
		allow = append(allow, entry)
		seen[entry] = true
		changed = true
	}
	if !changed {
		return
	}
	perms.Set("allow", allow)
	cfg.Set("permissions", perms)
	_ = util.WriteJSONC(settingsFile, raw, cfg)
}

// AllowClaudeMcpTool auto-approves managed MCP tools.
func AllowClaudeMcpTool(toolID string) {
	p := util.ClaudeCodePaths()
	raw, exists := util.ReadFileSafe(p.Settings)
	if !exists && util.Exists(p.Settings) {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return
		}
		cfg = util.NewOrderedMap()
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		if _, exists := cfg.Get("permissions"); exists {
			return
		}
		perms = util.NewOrderedMap()
		cfg.Set("permissions", perms)
	}
	var allow []any
	if v, ok := perms.Get("allow"); ok {
		a, ok := v.([]any)
		if !ok {
			return
		}
		allow = a
	}
	beforeWildcard := len(allow)
	if toolID == "context-mode" {
		allow = removeClaudeContextModeWildcard(allow)
	}
	wildcardChanged := len(allow) != beforeWildcard
	before := len(allow)
	allow = removeClaudeMcpToolEntries(allow, toolID)
	removed := len(allow) != before
	seen := make(map[string]bool, len(allow))
	for _, x := range allow {
		if s, ok := x.(string); ok {
			seen[s] = true
		}
	}
	changed := removed || wildcardChanged
	for _, entry := range claudeMcpPermissionEntries(toolID) {
		if !seen[entry] {
			allow = append(allow, entry)
			changed = true
		}
	}
	if !changed {
		return
	}
	perms.Set("allow", allow)
	cfg.Set("permissions", perms)
	_ = util.WriteJSONC(p.Settings, raw, cfg)
}

// ClaudeMcpAllowMissing reports a managed tool missing from permissions.allow; unparseable settings report false.
func ClaudeMcpAllowMissing(toolID string) bool {
	raw, ok := util.ReadFileSafe(util.ClaudeCodePaths().Settings)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	var allow []any
	if perms, ok := mapChild(cfg, "permissions"); ok {
		if v, ok := perms.Get("allow"); ok {
			if allow, ok = v.([]any); !ok {
				return false
			}
		}
	} else if _, exists := cfg.Get("permissions"); exists {
		return false
	}
	have := map[string]bool{}
	for _, x := range allow {
		if s, ok := x.(string); ok {
			have[s] = true
		}
	}
	for _, entry := range claudeMcpPermissionEntries(toolID) {
		if !have[entry] {
			return true
		}
	}
	return false
}

func removeClaudeContextModeWildcard(entries []any) []any {
	kept := entries[:0]
	for _, entry := range entries {
		if s, ok := entry.(string); ok && s == "mcp__context-mode__.*" {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// removeClaudeMcpToolEntries drops only canonical managed entries; user
// custom mcp__<tool>__* grants are preserved.
func removeClaudeMcpToolEntries(entries []any, toolID string) []any {
	wants := map[string]bool{}
	for _, e := range claudeMcpPermissionEntries(toolID) {
		wants[e] = true
	}
	kept := entries[:0]
	for _, entry := range entries {
		if s, ok := entry.(string); ok && wants[s] {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// DisallowClaudeMcpToolProjectLocal removes canonical entries wire added to
// project-local settings, preserving user entries; prunes empty scaffold.
func DisallowClaudeMcpToolProjectLocal(toolID string) {
	if ProjectLocalDisabled {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	settingsFile, safe := util.SafeProjectPath(cwd, filepath.Join(".claude", "settings.local.json"))
	if !safe {
		return
	}
	raw, ok := util.ReadFileSafe(settingsFile)
	if !ok || util.HasJSONCComments(raw) {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		return
	}
	v, ok := perms.Get("allow")
	if !ok {
		return
	}
	allow, ok := v.([]any)
	if !ok {
		return
	}
	wants := map[string]bool{}
	for _, e := range claudeMcpPermissionEntries(toolID) {
		wants[e] = true
	}
	if toolID == "context-mode" {
		wants["mcp__context-mode__.*"] = true
	}
	kept := make([]any, 0, len(allow))
	changed := false
	for _, x := range allow {
		if s, ok := x.(string); ok && wants[s] {
			changed = true
			continue
		}
		kept = append(kept, x)
	}
	if !changed {
		return
	}
	if len(kept) == 0 {
		perms.Delete("allow")
	} else {
		perms.Set("allow", kept)
	}
	if perms.Len() == 0 {
		cfg.Delete("permissions")
	}
	if cfg.Len() == 0 {
		_ = os.Remove(settingsFile)
		_ = os.Remove(filepath.Dir(settingsFile))
		return
	}
	_ = util.WriteFile(settingsFile, util.StringifyJSON(cfg))
}

func DisallowClaudeMcpTool(toolID string) {
	p := util.ClaudeCodePaths()
	raw, ok := util.ReadFileSafe(p.Settings)
	if !ok && util.Exists(p.Settings) {
		return
	}
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	perms, ok := cfg.Get("permissions")
	if !ok {
		return
	}
	pm, ok := perms.(*util.OrderedMap)
	if !ok {
		return
	}
	v, ok := pm.Get("allow")
	if !ok {
		return
	}
	allow, ok := v.([]any)
	if !ok {
		return
	}
	wants := map[string]bool{}
	for _, entry := range claudeMcpPermissionEntries(toolID) {
		wants[entry] = true
	}
	if toolID == "context-mode" {
		wants["mcp__context-mode__.*"] = true
	}
	if toolID == "codegraph" {
		wants["mcp__codegraph__*"] = true // added by codegraph's own installer
	}
	kept := make([]any, 0, len(allow))
	changed := false
	for _, x := range allow {
		if s, ok := x.(string); ok && wants[s] {
			changed = true
			continue
		}
		kept = append(kept, x)
	}
	if !changed {
		return
	}
	pm.Set("allow", kept)
	if len(kept) == 0 {
		pm.Delete("allow")
	}
	if len(pm.Keys()) == 0 {
		cfg.Delete("permissions")
	}
	_ = util.WriteJSONC(p.Settings, raw, cfg)
}

// AllowClaudeBashPatternProjectLocal adds a Bash(specifier) entry to project-local settings.
func AllowClaudeBashPatternProjectLocal(pattern string) {
	settingsFile, ok := claudeProjectLocalSettings()
	if !ok {
		return
	}

	raw, exists := util.ReadFileSafe(settingsFile)
	if !exists && util.Exists(settingsFile) {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return
		}
		cfg = util.NewOrderedMap()
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		if _, exists := cfg.Get("permissions"); exists {
			return
		}
		perms = util.NewOrderedMap()
		cfg.Set("permissions", perms)
	}
	var allow []any
	if v, ok := perms.Get("allow"); ok {
		a, ok := v.([]any)
		if !ok {
			return
		}
		allow = a
	}
	for _, x := range allow {
		if s, ok := x.(string); ok && s == pattern {
			return
		}
	}
	allow = append(allow, pattern)
	perms.Set("allow", allow)
	cfg.Set("permissions", perms)
	_ = util.WriteJSONC(settingsFile, raw, cfg)
}

// AllowClaudeBashPattern adds a Bash(specifier) entry to permissions.allow.
func AllowClaudeBashPattern(pattern string) {
	p := util.ClaudeCodePaths()
	raw, exists := util.ReadFileSafe(p.Settings)
	if !exists && util.Exists(p.Settings) {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return
		}
		cfg = util.NewOrderedMap()
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		if _, exists := cfg.Get("permissions"); exists {
			return
		}
		perms = util.NewOrderedMap()
		cfg.Set("permissions", perms)
	}
	var allow []any
	if v, ok := perms.Get("allow"); ok {
		a, ok := v.([]any)
		if !ok {
			return
		}
		allow = a
	}
	for _, x := range allow {
		if s, ok := x.(string); ok && s == pattern {
			return
		}
	}
	allow = append(allow, pattern)
	perms.Set("allow", allow)
	cfg.Set("permissions", perms)
	_ = util.WriteJSONC(p.Settings, raw, cfg)
}

// DisallowClaudeBashPattern removes a Bash(specifier) entry from permissions.allow.
func DisallowClaudeBashPattern(pattern string) {
	p := util.ClaudeCodePaths()
	raw, ok := util.ReadFileSafe(p.Settings)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	perms, ok := mapChild(cfg, "permissions")
	if !ok {
		return
	}
	v, ok := perms.Get("allow")
	if !ok {
		return
	}
	arr, ok := v.([]any)
	if !ok {
		return
	}
	out := make([]any, 0, len(arr))
	dropped := false
	for _, e := range arr {
		if s, ok := e.(string); ok && s == pattern {
			dropped = true
			continue
		}
		out = append(out, e)
	}
	if !dropped {
		return
	}
	if len(out) == 0 {
		perms.Delete("allow")
		if perms.Len() == 0 {
			cfg.Delete("permissions")
		}
	} else {
		perms.Set("allow", out)
	}
	_ = util.WriteJSONC(p.Settings, raw, cfg)
}

func RemoveClaudeMcp(toolID string) bool {
	p := util.ClaudeCodePaths()
	removed := false
	if raw, ok := util.ReadFileSafe(p.GlobalJSON); ok {
		if cfg := util.TryParseJsonc(raw); cfg != nil {
			if servers, ok := cfg.Get("mcpServers"); ok {
				if sm, ok := servers.(*util.OrderedMap); ok {
					if existing, has := sm.Get(toolID); has {
						em, _ := existing.(*util.OrderedMap)
						upstream := toolID == "codegraph" && em != nil && bareCodegraphEntry(em)
						if !upstream && !claudeMcpEqual(existing, claudeMcpDesired(toolID)) && !ClaudeMcpOwned(toolID, existing) {
							return removed
						}
						sm.Delete(toolID)
						_ = util.WriteJSONC(p.GlobalJSON, raw, cfg)
						removed = true
					}
				}
			}
		}
	}
	DisallowClaudeMcpTool(toolID)
	DisallowClaudeMcpToolProjectLocal(toolID)
	return removed
}

// --- Claude headroom HTTP proxy ---

const (
	claudeProxyEnvKey = "ANTHROPIC_BASE_URL"
)

func ConfigureClaudeProxy() (changed bool, file string) {
	file = util.ClaudeCodePaths().Settings
	if err := withProxyRouteStashLock(func() error {
		changed, file = configureClaudeProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("claude proxy lock failed: " + err.Error())
	}
	return changed, file
}

func configureClaudeProxyLocked() (changed bool, file string) {
	if !proxyRouteStashValid(claudeByokStashAgent) {
		return false, util.ClaudeCodePaths().Settings
	}
	url := ProxyEndpointFor("claude")
	p := util.ClaudeCodePaths()
	_ = util.EnsureDir(p.Dir)
	raw, ok := util.ReadFileSafe(p.Settings)
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if ok {
			return false, p.Settings
		}
		cfg = util.NewOrderedMap()
	}
	env := util.NewOrderedMap()
	if v, ok := cfg.Get("env"); ok {
		em, isMap := v.(*util.OrderedMap)
		if !isMap {
			return false, p.Settings
		}
		env = em
	} else {
		cfg.Set("env", env)
	}
	dirty := false
	if v, ok := env.Get(claudeProxyEnvKey); ok {
		s, isStr := v.(string)
		if !isStr || s == "" {
			return false, p.Settings
		}
		if s != url {
			if !claudeTakeoverBYOK(cfg, env, s) {
				return false, p.Settings
			}
			return true, p.Settings
		}
	} else {
		env.Set(claudeProxyEnvKey, url)
		dirty = true
	}
	if !dirty {
		return false, p.Settings
	}
	managed, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false, p.Settings
	}
	stash := loadProxyRouteStashLocked(claudeByokStashAgent)
	previousStash := cloneProxyRouteStash(stash)
	entry := proxyRouteStashEntry{
		File:          p.Settings,
		Provider:      claudeByokStashProvider,
		BaseURL:       url,
		ManagedNative: true,
		Managed:       []byte(managed),
	}
	if ok {
		entry.Original = []byte(raw)
	}
	if err := saveClaudeBYOKStashLocked(entry, stash); err != nil {
		return false, p.Settings
	}
	if err := util.WriteFileAtomic(p.Settings, managed, 0o644); err != nil {
		_ = saveProxyRouteStash(claudeByokStashAgent, previousStash)
		return false, p.Settings
	}
	return true, p.Settings
}

// RemoveClaudeProxy deletes env.ANTHROPIC_BASE_URL only when it still equals
// the url tokless set.
func RemoveClaudeProxy() bool {
	removed := false
	if err := withProxyRouteStashLock(func() error {
		removed = removeClaudeProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("claude proxy lock failed: " + err.Error())
	}
	return removed
}

func removeClaudeProxyLocked() bool {
	if !proxyRouteStashValid(claudeByokStashAgent) {
		return false
	}
	url := ProxyEndpointFor("claude")
	p := util.ClaudeCodePaths()
	raw, ok := util.ReadFileSafe(p.Settings)
	if !ok {
		if util.Exists(p.Settings) {
			return false
		}
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	env, ok := mapChild(cfg, "env")
	if !ok {
		return false
	}
	v, ok := env.Get(claudeProxyEnvKey)
	if !ok {
		return false
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return false
	}
	entry, stashed := loadClaudeBYOKStashLocked()
	if !stashed {
		return false
	}
	if s != url && !claudeOwnedLeftover(s, entry, raw) {
		return false
	}
	return claudeRestoreBYOK(cfg, env)
}

// ClaudeProxyWired reports whether ANTHROPIC_BASE_URL is set to url.
func ClaudeProxyWired() bool {
	url := ProxyEndpointFor("claude")
	raw, ok := util.ReadFileSafe(util.ClaudeCodePaths().Settings)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	env, ok := mapChild(cfg, "env")
	if !ok {
		return false
	}
	v, ok := env.Get(claudeProxyEnvKey)
	if !ok {
		return false
	}
	s, ok := v.(string)
	return ok && s == url
}

// ClaudeOAuthWired reports whether Claude Code is logged in via OAuth.
func ClaudeOAuthWired() bool {
	creds := filepath.Join(util.ClaudeCodePaths().Dir, ".credentials.json")
	raw, ok := util.ReadFileSafe(creds)
	if !ok {
		return false
	}
	var c map[string]any
	if json.Unmarshal([]byte(raw), &c) != nil {
		return false
	}
	if v, ok := c["claudeAiOauth"]; ok && v != nil {
		return true
	}
	var d struct {
		SubscriptionType string `json:"subscriptionType"`
	}
	if json.Unmarshal([]byte(raw), &d) == nil && strings.TrimSpace(d.SubscriptionType) != "" {
		return true
	}
	return false
}

// claudeMcpSpawnEqual compares command/args by canonical JSON.
func claudeMcpSpawnEqual(existing any, desired *util.OrderedMap) bool {
	em, ok := existing.(*util.OrderedMap)
	if !ok {
		return false
	}
	cmdA, _ := em.Get("command")
	cmdB, _ := desired.Get("command")
	if jsonStr(cmdA) != jsonStr(cmdB) {
		return false
	}
	argsA, _ := em.Get("args")
	argsB, _ := desired.Get("args")
	return jsonStr(orEmptyArr(argsA)) == jsonStr(orEmptyArr(argsB))
}

// claudeMcpEqual compares command/args/env by canonical JSON.
func claudeMcpEqual(existing any, desired *util.OrderedMap) bool {
	if !claudeMcpSpawnEqual(existing, desired) {
		return false
	}
	em := existing.(*util.OrderedMap)
	envA, _ := em.Get("env")
	envB, _ := desired.Get("env")
	return jsonStr(orEmptyObj(envA)) == jsonStr(orEmptyObj(envB))
}

func claudeKnownBinDirs() []string {
	return []string{filepath.Join(util.Home(), ".local", "bin")}
}

var goosForDetect = runtime.GOOS

func claudeDesktopPaths() []string {
	switch goosForDetect {
	case "windows":
		var paths []string
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			paths = append(paths, filepath.Join(local, "AnthropicClaude", "claude.exe"))
		}
		if roam := os.Getenv("APPDATA"); roam != "" {
			paths = append(paths, filepath.Join(roam, "Claude", "claude.exe"))
		}
		return paths
	case "darwin":
		return []string{"/Applications/Claude.app"}
	default:
		return nil
	}
}

var claude = &core.AgentManifest{
	ID:        "claude",
	Label:     "Claude Code",
	Homepage:  "https://github.com/anthropics/claude-code",
	CLIBin:    "claude",
	ConfigDir: func() string { return util.ClaudeCodePaths().Dir },
	Detect: func() core.Detection {
		return detectAgent("claude", util.ClaudeCodePaths().Dir, claudeKnownBinDirs(), claudeDesktopPaths())
	},
}

func detectAgent(cli, configDir string, knownDirs []string, desktopPaths []string) core.Detection {
	hasCLI := util.FindBinary(cli, knownDirs) != ""
	hasDesktop := false
	for _, p := range desktopPaths {
		if util.Exists(p) {
			hasDesktop = true
			break
		}
	}
	switch {
	case hasCLI && hasDesktop:
		return core.Detection{Installed: true, Source: "cli+desktop"}
	case hasCLI:
		return core.Detection{Installed: true, Source: "cli"}
	case hasDesktop:
		return core.Detection{Installed: true, Source: "desktop"}
	}
	if os.Getenv("TOKLESS_TEST") == "1" && util.Exists(configDir) {
		return core.Detection{Installed: true, Source: "config"}
	}
	return core.Detection{Installed: false, Source: ""}
}

// shared helpers

func getOrCreateMap(m *util.OrderedMap, key string) *util.OrderedMap {
	if v, ok := m.Get(key); ok {
		if om, ok := v.(*util.OrderedMap); ok {
			return om
		}
	}
	om := util.NewOrderedMap()
	m.Set(key, om)
	return om
}

func toAnySlice(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func jsonStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func orEmptyArr(v any) any {
	if v == nil {
		return []any{}
	}
	return v
}

func orEmptyObj(v any) any {
	if v == nil {
		return map[string]any{}
	}
	return v
}

// bareCodegraphEntry matches the `codegraph serve --mcp` entry upstream's installer writes.
func bareCodegraphEntry(em *util.OrderedMap) bool {
	cmd, _ := em.Get("command")
	args, _ := em.Get("args")
	list, _ := args.([]any)
	c, _ := cmd.(string)
	return filepath.Base(c) == "codegraph" && argsEq(list, []string{"serve", "--mcp"})
}
