package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func copilotHooksFile(name string) string {
	return filepath.Join(util.CopilotPathsResolved().HooksDir, name)
}

var ideProjectRoot string
var copilotHookWriteMu sync.Mutex

func SetIdeProjectRoot(p string) { ideProjectRoot = p }

func IdeProjectRoot() string { return ideRoot() }

// IdeInProject reports whether cwd is a real project root (Copilot IDE files are project-scoped).
func IdeInProject() bool { return !ProjectLocalDisabled && ideRoot() != "." }

func ideRoot() string {
	if ideProjectRoot != "" {
		return ideProjectRoot
	}
	// Walk up so checks find the project's IDE files from subdirectories.
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		for _, marker := range []string{".vscode", ".github", ".git"} {
			if util.Exists(filepath.Join(dir, marker)) {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

// IDE (VS Code) paths — project-scoped, written relative to cwd.

func copilotIdeHooksDir() string { return filepath.Join(ideRoot(), ".github", "hooks") }
func copilotIdeHooksFile(name string) string {
	return filepath.Join(copilotIdeHooksDir(), name)
}
func CopilotRtkHooksFile() string    { return copilotHooksFile("tokless-rtk.json") }
func CopilotRtkIDEHooksFile() string { return copilotIdeHooksFile("tokless-rtk.json") }
func copilotIdeMcpFile() string      { return filepath.Join(ideRoot(), ".vscode", "mcp.json") }
func copilotIdeInstructionsFile() string {
	return filepath.Join(ideRoot(), ".github", "copilot-instructions.md")
}

func RemoveCopilotContextModeHook() {
	_ = RemoveCopilotContextModeHookSafe()
}

func RemoveCopilotContextModeHookSafe() error {
	return removeOwnedCopilotHook(copilotHooksFile("context-mode.json"), "context-mode hook copilot-cli")
}

func HasCopilotContextModeHook() bool {
	raw, ok := util.ReadFileSafe(copilotHooksFile("context-mode.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "context-mode hook copilot-cli")
}

func RemoveCopilotIdeContextModeHook() {
	_ = RemoveCopilotIdeContextModeHookSafe()
}

func RemoveCopilotIdeContextModeHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	return removeOwnedCopilotHook(copilotIdeHooksFile("context-mode.json"), "context-mode hook copilot-vscode")
}

func HasCopilotIdeContextModeHook() bool {
	if ProjectLocalDisabled {
		return false
	}
	raw, ok := util.ReadFileSafe(copilotIdeHooksFile("context-mode.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "context-mode hook copilot-vscode")
}

// MigrateCopilotContextModeHooks removes tokless-written hooks; context-mode 2.x is MCP-only.
func MigrateCopilotContextModeHooks() {
	for _, h := range []struct{ path, marker string }{
		{copilotHooksFile("context-mode.json"), "context-mode hook copilot-cli"},
		{copilotHooksFile("context-mode-vscode.json"), "context-mode hook copilot-vscode"},
		{copilotIdeHooksFile("context-mode.json"), "context-mode hook copilot-vscode"},
	} {
		if ProjectLocalDisabled && strings.HasPrefix(h.path, copilotIdeHooksDir()) {
			continue
		}
		_ = removeOwnedCopilotHook(h.path, h.marker)
	}
}

func copilotRtkHookCommand() string {
	cmd, _ := toklessCommandOK("rtk-hook", "copilot")
	return cmd
}

// InstallCopilotRtkHook writes ~/.copilot/hooks/tokless-rtk.json.
func InstallCopilotRtkHook() {
	_ = InstallCopilotRtkHookSafe()
}

func InstallCopilotRtkHookSafe() error {
	p := util.CopilotPathsResolved()
	if err := util.EnsureDir(p.HooksDir); err != nil {
		return err
	}

	cmd := copilotRtkHookCommand()
	if cmd == "" {
		return errNoStableTokless
	}

	// Flat format: {type,command,timeout} — used by both Copilot CLI and VS Code.
	flat := func() *util.OrderedMap {
		h := util.NewOrderedMap()
		h.Set("type", "command")
		h.Set("command", cmd)
		return h
	}

	hooks := util.NewOrderedMap()
	hooks.Set("PreToolUse", []any{flat()})
	hooks.Set("preToolUse", []any{flat()})
	hooks.Set("PostToolUse", []any{flat()})
	hooks.Set("postToolUse", []any{flat()})

	root := util.NewOrderedMap()
	root.Set("version", 1)
	root.Set("hooks", hooks)
	if err := writeOwnedCopilotHook(copilotHooksFile("tokless-rtk.json"), util.StringifyJSON(root), "rtk-hook copilot"); err != nil {
		return err
	}
	return EnsureCopilotRtkCommandApprovalSafe()
}

func RemoveCopilotRtkHook() {
	_ = RemoveCopilotRtkHookSafe()
}

// RemoveCopilotRtkHookSafe removes the CLI hook and, only when an owned
// tokless hook was actually removed, the rtk command approval. The approval
// shape matches Copilot's own saved approvals, so an approval left without
// a tokless hook is treated as the user's and preserved.
func RemoveCopilotRtkHookSafe() error {
	owned := HasCopilotRtkHook()
	if err := removeOwnedCopilotHook(copilotHooksFile("tokless-rtk.json"), "rtk-hook copilot"); err != nil {
		return err
	}
	if !owned {
		return nil
	}
	return RemoveCopilotRtkCommandApprovalSafe()
}

// InstallCopilotIdeRtkHook writes .github/hooks/tokless-rtk.json for VS Code IDE.
func InstallCopilotIdeRtkHook() {
	_ = InstallCopilotIdeRtkHookSafe()
}

func InstallCopilotIdeRtkHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	if err := util.EnsureDir(copilotIdeHooksDir()); err != nil {
		return err
	}
	cmd := copilotRtkHookCommand()
	entry := util.NewOrderedMap()
	entry.Set("type", "command")
	entry.Set("command", cmd)

	hooks := util.NewOrderedMap()
	hooks.Set("PreToolUse", []any{entry})
	hooks.Set("PostToolUse", []any{entry})
	root := util.NewOrderedMap()
	root.Set("version", 1)
	root.Set("hooks", hooks)
	return writeOwnedCopilotHook(copilotIdeHooksFile("tokless-rtk.json"), util.StringifyJSON(root), "rtk-hook copilot")
}

func RemoveCopilotIdeRtkHook() {
	_ = RemoveCopilotIdeRtkHookSafe()
}

func RemoveCopilotIdeRtkHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	return removeOwnedCopilotHook(copilotIdeHooksFile("tokless-rtk.json"), "rtk-hook copilot")
}

func HasCopilotIdeRtkHook() bool {
	if !IdeInProject() {
		return true
	}
	raw, ok := util.ReadFileSafe(copilotIdeHooksFile("tokless-rtk.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "rtk-hook copilot")
}

func copilotPermissionsFile() string {
	return filepath.Join(util.CopilotPathsResolved().Dir, "permissions-config.json")
}

// EnsureCopilotRtkCommandApproval merges kind=commands commandIdentifiers=["rtk"]
// into every existing location in permissions-config.json.
func EnsureCopilotRtkCommandApproval() {
	_ = EnsureCopilotRtkCommandApprovalSafe()
}

func EnsureCopilotRtkCommandApprovalSafe() error {
	path := copilotPermissionsFile()
	contents, err := util.ReadFileRetry(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	raw := string(contents)
	cfg := util.TryParseJsonc(string(raw))
	if strings.TrimSpace(raw) != "" && cfg == nil {
		return fmt.Errorf("invalid Copilot permissions config %s", path)
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	}
	locs, ok := mapChild(cfg, "locations")
	if !ok {
		if _, exists := cfg.Get("locations"); exists {
			return fmt.Errorf("Copilot permissions config %s has non-object locations", path)
		}
		return nil
	}
	changed := false
	for _, key := range locs.Keys() {
		locRaw, _ := locs.Get(key)
		loc, ok := locRaw.(*util.OrderedMap)
		if !ok {
			continue
		}
		var approvals []any
		if v, ok := loc.Get("tool_approvals"); ok {
			var valid bool
			approvals, valid = v.([]any)
			if !valid {
				return fmt.Errorf("Copilot permissions config %s has non-array tool_approvals for %s", path, key)
			}
		}
		if copilotApprovalsHasRtk(approvals) {
			continue
		}
		entry := util.NewOrderedMap()
		entry.Set("kind", "commands")
		entry.Set("commandIdentifiers", []any{"rtk"})
		approvals = append(approvals, entry)
		loc.Set("tool_approvals", approvals)
		changed = true
	}
	if !changed {
		return nil
	}
	content, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return err
	}
	return writeCopilotFile(path, content)
}

// RemoveCopilotRtkCommandApproval drops the approval
// EnsureCopilotRtkCommandApproval added, from every location.
func RemoveCopilotRtkCommandApproval() {
	_ = RemoveCopilotRtkCommandApprovalSafe()
}

// RemoveCopilotRtkCommandApprovalSafe removes only the exact managed entry
// {kind:"commands", commandIdentifiers:["rtk"]}. An approval the user
// expanded (extra identifiers or keys) is theirs and is preserved, as are
// all other approvals and locations. Parse or shape errors are warned about
// and skipped: approval cleanup is secondary to removing the rtk hook and
// must not block unwire or uninstall.
func RemoveCopilotRtkCommandApprovalSafe() error {
	path := copilotPermissionsFile()
	contents, err := util.ReadFileRetry(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	raw := string(contents)
	cfg := util.TryParseJsonc(raw)
	if strings.TrimSpace(raw) != "" && cfg == nil {
		util.L.Warn("Copilot permissions config is invalid; skipping rtk approval cleanup: " + path)
		return nil
	}
	if cfg == nil {
		return nil
	}
	locs, ok := mapChild(cfg, "locations")
	if !ok {
		if _, exists := cfg.Get("locations"); exists {
			util.L.Warn("Copilot permissions config has non-object locations; skipping rtk approval cleanup: " + path)
		}
		return nil
	}
	changed := false
	for _, key := range locs.Keys() {
		locRaw, _ := locs.Get(key)
		loc, ok := locRaw.(*util.OrderedMap)
		if !ok {
			continue
		}
		v, exists := loc.Get("tool_approvals")
		if !exists {
			continue
		}
		approvals, valid := v.([]any)
		if !valid {
			util.L.Warn("Copilot permissions config has non-array tool_approvals for " + key + "; skipping rtk approval cleanup")
			continue
		}
		kept := make([]any, 0, len(approvals))
		for _, approval := range approvals {
			if copilotApprovalIsManagedRtk(approval) {
				changed = true
				continue
			}
			kept = append(kept, approval)
		}
		if len(kept) == len(approvals) {
			continue
		}
		if len(kept) == 0 {
			loc.Delete("tool_approvals")
		} else {
			loc.Set("tool_approvals", kept)
		}
	}
	if !changed {
		return nil
	}
	content, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return err
	}
	return writeCopilotFile(path, content)
}

func copilotApprovalIsManagedRtk(approval any) bool {
	m, ok := approval.(*util.OrderedMap)
	if !ok || m.Len() != 2 {
		return false
	}
	kind, _ := m.Get("kind")
	if kind != "commands" {
		return false
	}
	idsRaw, _ := m.Get("commandIdentifiers")
	ids, ok := idsRaw.([]any)
	return ok && len(ids) == 1 && ids[0] == "rtk"
}

func copilotApprovalsHasRtk(approvals []any) bool {
	for _, a := range approvals {
		m, ok := a.(*util.OrderedMap)
		if !ok {
			if mm, ok := a.(map[string]any); ok {
				if kind, _ := mm["kind"].(string); kind != "commands" {
					continue
				}
				ids, _ := mm["commandIdentifiers"].([]any)
				for _, id := range ids {
					if s, ok := id.(string); ok && s == "rtk" {
						return true
					}
				}
			}
			continue
		}
		kind, _ := m.Get("kind")
		if ks, _ := kind.(string); ks != "commands" {
			continue
		}
		idsRaw, _ := m.Get("commandIdentifiers")
		ids, _ := idsRaw.([]any)
		for _, id := range ids {
			if s, ok := id.(string); ok && s == "rtk" {
				return true
			}
		}
	}
	return false
}

// InstallCopilotCodegraphIndexHook writes a sessionStart hook that syncs the
// per-project codegraph index once when a Copilot CLI session begins.
func InstallCopilotCodegraphIndexHook() {
	_ = InstallCopilotCodegraphIndexHookSafe()
}

func InstallCopilotCodegraphIndexHookSafe() error {
	p := util.CopilotPathsResolved()
	if err := util.EnsureDir(p.HooksDir); err != nil {
		return err
	}
	cmd := toklessCommand("copilot-hook", "codegraph-index")
	if cmd == "" {
		return errNoStableTokless
	}
	hook := util.NewOrderedMap()
	hook.Set("type", "command")
	hook.Set("command", cmd)
	hooks := util.NewOrderedMap()
	hooks.Set("sessionStart", []any{hook})
	root := util.NewOrderedMap()
	root.Set("version", 1)
	root.Set("hooks", hooks)
	return writeOwnedCopilotHook(copilotHooksFile("tokless-codegraph-index.json"), util.StringifyJSON(root), "copilot-hook codegraph-index")
}

func RemoveCopilotCodegraphIndexHook() {
	_ = RemoveCopilotCodegraphIndexHookSafe()
}

func RemoveCopilotCodegraphIndexHookSafe() error {
	return removeOwnedCopilotHook(copilotHooksFile("tokless-codegraph-index.json"), "copilot-hook codegraph-index")
}

// InstallCopilotIdeCodegraphIndexHook writes a SessionStart bootstrap hook for VS Code.
func InstallCopilotIdeCodegraphIndexHook() {
	_ = InstallCopilotIdeCodegraphIndexHookSafe()
}

func InstallCopilotIdeCodegraphIndexHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	if err := util.EnsureDir(copilotIdeHooksDir()); err != nil {
		return err
	}
	cmd := toklessCommand("copilot-hook", "codegraph-index", "--vscode")
	if cmd == "" {
		return errNoStableTokless
	}
	entry := util.NewOrderedMap()
	entry.Set("type", "command")
	entry.Set("command", cmd)
	entry.Set("timeout", 120)
	hooks := util.NewOrderedMap()
	hooks.Set("SessionStart", []any{entry})
	root := util.NewOrderedMap()
	root.Set("version", 1)
	root.Set("hooks", hooks)
	return writeOwnedCopilotHook(copilotIdeHooksFile("tokless-codegraph-index.json"), util.StringifyJSON(root), "copilot-hook codegraph-index")
}

func writeOwnedCopilotHook(path, content, marker string) error {
	copilotHookWriteMu.Lock()
	defer copilotHookWriteMu.Unlock()
	return writeOwnedCopilotHookLocked(path, content, marker)
}

func writeOwnedCopilotHookLocked(path, content, marker string) error {
	if raw, ok := util.ReadFileSafe(path); ok {
		cfg := util.TryParseJsonc(raw)
		if cfg == nil || !copilotHookOwned(cfg, marker) {
			return fmt.Errorf("refusing to overwrite foreign Copilot hook %s", path)
		}
	}
	return writeCopilotFile(path, content)
}

func writeCopilotFile(path, content string) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeCopilotFileMode(path, content, mode)
}

func writeCopilotFileMode(path, content string, mode os.FileMode) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to write through Copilot symlink %s", path)
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return util.WriteFileAtomic(path, content, mode)
}

// WriteCopilotInstructionFile writes Copilot-owned instruction content safely.
func WriteCopilotInstructionFile(path, content string) error {
	return writeCopilotFile(path, content)
}

func WriteCopilotProjectFile(path, content string) error {
	return writeCopilotVSCodeFile(path, content)
}

func removeOwnedCopilotHook(path, marker string) error {
	copilotHookWriteMu.Lock()
	defer copilotHookWriteMu.Unlock()
	return removeOwnedCopilotHookLocked(path, marker)
}

func removeOwnedCopilotHookLocked(path, marker string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove Copilot hook symlink %s", path)
	}
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil || !copilotHookOwned(cfg, marker) {
		return fmt.Errorf("refusing to remove foreign Copilot hook %s", path)
	}
	return os.Remove(path)
}

func copilotHookOwned(cfg *util.OrderedMap, marker string) bool {
	if cfg == nil {
		return false
	}
	for _, key := range cfg.Keys() {
		if key != "version" && key != "hooks" {
			return false
		}
	}
	if version, ok := cfg.Get("version"); !ok || fmt.Sprint(version) != "1" {
		return false
	}
	hooksRaw, ok := cfg.Get("hooks")
	if !ok {
		return false
	}
	hooks, ok := hooksRaw.(*util.OrderedMap)
	if !ok {
		return false
	}
	expected := map[string]bool{}
	expectedTimeout := -1
	switch marker {
	case "context-mode hook copilot-cli":
		expected = map[string]bool{"preToolUse": true, "postToolUse": true, "sessionStart": true, "userPromptSubmitted": true, "agentStop": true, "preCompact": true}
	case "context-mode hook copilot-vscode":
		expected = map[string]bool{"PreToolUse": true, "PostToolUse": true, "SessionStart": true, "Stop": true}
		expectedTimeout = 10
	case "rtk-hook copilot":
		if hooks.Len() == 2 {
			expected = map[string]bool{"PreToolUse": true, "PostToolUse": true}
		} else {
			expected = map[string]bool{"PreToolUse": true, "preToolUse": true, "PostToolUse": true, "postToolUse": true}
		}
	case "projectmem-hook flat":
		// CLI uses lowercase sessionStart, the VS Code surface SessionStart.
		if _, ok := hooks.Get("SessionStart"); ok {
			expected = map[string]bool{"SessionStart": true}
			expectedTimeout = 10
		} else {
			expected = map[string]bool{"sessionStart": true}
		}
	case "copilot-hook codegraph-index":
		if strings.Contains(copilotHookCommandMarker(cfg), "--vscode") {
			expected = map[string]bool{"SessionStart": true}
			expectedTimeout = 120
		} else {
			expected = map[string]bool{"sessionStart": true}
		}
	default:
		return false
	}
	if len(expected) != hooks.Len() {
		return false
	}
	for _, event := range hooks.Keys() {
		if !expected[event] {
			return false
		}
		entries, ok := hooks.Get(event)
		if !ok {
			continue
		}
		list, ok := entries.([]any)
		if !ok || len(list) != 1 {
			return false
		}
		entry, ok := list[0].(*util.OrderedMap)
		if !ok {
			return false
		}
		if entry.Len() != 2 && !(expectedTimeout >= 0 && entry.Len() == 3) {
			return false
		}
		typeValue, typeOK := entry.Get("type")
		if !typeOK || typeValue != "command" {
			return false
		}
		if timeout, hasTimeout := entry.Get("timeout"); (expectedTimeout >= 0) != hasTimeout || (hasTimeout && fmt.Sprint(timeout) != fmt.Sprint(expectedTimeout)) {
			return false
		}
		command, _ := entry.Get("command")
		commandText := fmt.Sprint(command)
		owned := copilotHookCommandOwned(commandText, marker)
		if !owned {
			return false
		}
	}
	return hooks.Len() > 0
}

func copilotHookCommandMarker(cfg *util.OrderedMap) string {
	hooksRaw, _ := cfg.Get("hooks")
	hooks, _ := hooksRaw.(*util.OrderedMap)
	for _, event := range hooks.Keys() {
		entries, _ := hooks.Get(event)
		list, _ := entries.([]any)
		entry, _ := list[0].(*util.OrderedMap)
		command, _ := entry.Get("command")
		return fmt.Sprint(command)
	}
	return ""
}

func copilotHookCommandOwned(command, marker string) bool {
	switch marker {
	case "context-mode hook copilot-cli":
		return hasExactHookSuffix(command, marker, []string{"pretooluse", "posttooluse", "sessionstart", "userpromptsubmit", "stop", "precompact"})
	case "context-mode hook copilot-vscode":
		return hasExactHookSuffix(command, marker, []string{"pretooluse", "posttooluse", "sessionstart", "stop"})
	case "rtk-hook copilot":
		return toklessManagedCommand(command, "rtk-hook", "copilot")
	case "projectmem-hook flat":
		return toklessManagedCommand(command, "projectmem-hook", "flat")
	case "copilot-hook codegraph-index":
		return toklessManagedCommand(command, "copilot-hook", "codegraph-index") || toklessManagedCommand(command, "copilot-hook", "codegraph-index", "--vscode")
	default:
		return command == marker
	}
}

func hasExactHookSuffix(command, prefix string, suffixes []string) bool {
	if !strings.HasPrefix(command, prefix+" ") {
		return false
	}
	suffix := strings.TrimPrefix(command, prefix+" ")
	for _, allowed := range suffixes {
		if suffix == allowed {
			return true
		}
	}
	return false
}

func RemoveCopilotIdeCodegraphIndexHook() {
	_ = RemoveCopilotIdeCodegraphIndexHookSafe()
}

func RemoveCopilotIdeCodegraphIndexHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	return removeOwnedCopilotHook(copilotIdeHooksFile("tokless-codegraph-index.json"), "copilot-hook codegraph-index")
}

func HasCopilotIdeCodegraphIndexHook() bool {
	if !IdeInProject() {
		return true
	}
	raw, ok := util.ReadFileSafe(copilotIdeHooksFile("tokless-codegraph-index.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "copilot-hook codegraph-index")
}

func HasCopilotCodegraphIndexHook() bool {
	raw, ok := util.ReadFileSafe(copilotHooksFile("tokless-codegraph-index.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "copilot-hook codegraph-index")
}

// InstallCopilotProjectmemHookSafe pushes project memory into each Copilot CLI session.
func InstallCopilotProjectmemHookSafe() error {
	p := util.CopilotPathsResolved()
	if err := util.EnsureDir(p.HooksDir); err != nil {
		return err
	}
	_ = os.Remove(copilotHooksFile("tokless-projectmem.json"))
	projectmemCmd := toklessCommand("projectmem-hook", "flat")
	if projectmemCmd == "" {
		return errNoStableTokless
	}
	hook := util.NewOrderedMap()
	hook.Set("type", "command")
	hook.Set("command", projectmemCmd)
	hooks := util.NewOrderedMap()
	hooks.Set("sessionStart", []any{hook})
	root := util.NewOrderedMap()
	root.Set("version", 1)
	root.Set("hooks", hooks)
	return writeOwnedCopilotHook(copilotHooksFile("projectmem-context.json"), util.StringifyJSON(root), "projectmem-hook flat")
}

func RemoveCopilotProjectmemHookSafe() error {
	err := removeOwnedCopilotHook(copilotHooksFile("projectmem-context.json"), "projectmem-hook flat")
	_ = os.Remove(copilotHooksFile("tokless-projectmem.json"))
	return err
}

func HasCopilotProjectmemHook() bool {
	raw, ok := util.ReadFileSafe(copilotHooksFile("projectmem-context.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "projectmem-hook flat")
}

// InstallCopilotIdeProjectmemHook writes the VS Code surface sessionStart hook (.github/hooks/).
func InstallCopilotIdeProjectmemHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	if err := util.EnsureDir(copilotIdeHooksDir()); err != nil {
		return err
	}
	hook := util.NewOrderedMap()
	hook.Set("type", "command")
	projectmemCmd := toklessCommand("projectmem-hook", "flat")
	if projectmemCmd == "" {
		return errNoStableTokless
	}
	hook.Set("command", projectmemCmd)
	hook.Set("timeout", 10)
	hooks := util.NewOrderedMap()
	hooks.Set("SessionStart", []any{hook})
	root := util.NewOrderedMap()
	root.Set("version", 1)
	root.Set("hooks", hooks)
	return writeOwnedCopilotHook(copilotIdeHooksFile("projectmem-context.json"), util.StringifyJSON(root), "projectmem-hook flat")
}

func RemoveCopilotIdeProjectmemHookSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	return removeOwnedCopilotHook(copilotIdeHooksFile("projectmem-context.json"), "projectmem-hook flat")
}

func HasCopilotIdeProjectmemHook() bool {
	if !IdeInProject() {
		return true
	}
	raw, ok := util.ReadFileSafe(copilotIdeHooksFile("projectmem-context.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "projectmem-hook flat")
}

func HasCopilotRtkHook() bool {
	raw, ok := util.ReadFileSafe(copilotHooksFile("tokless-rtk.json"))
	cfg := util.TryParseJsonc(raw)
	return ok && cfg != nil && copilotHookOwned(cfg, "rtk-hook copilot")
}

// HasCopilotRtkHookCanonical reports whether the CLI rtk hook runs the command install writes now.
func HasCopilotRtkHookCanonical() bool {
	return copilotRtkHookCanonical(copilotHooksFile("tokless-rtk.json"))
}

// HasCopilotIdeRtkHookCanonical reports whether the VS Code rtk hook runs the command install writes now.
func HasCopilotIdeRtkHookCanonical() bool {
	if !IdeInProject() {
		return true
	}
	return copilotRtkHookCanonical(copilotIdeHooksFile("tokless-rtk.json"))
}

func copilotRtkHookCanonical(path string) bool {
	raw, ok := util.ReadFileSafe(path)
	cfg := util.TryParseJsonc(raw)
	want := copilotRtkHookCommand()
	if !ok || cfg == nil || want == "" || !copilotHookOwned(cfg, "rtk-hook copilot") {
		return false
	}
	hooksRaw, _ := cfg.Get("hooks")
	hooks, _ := hooksRaw.(*util.OrderedMap)
	for _, event := range hooks.Keys() {
		entries, _ := hooks.Get(event)
		list, _ := entries.([]any)
		for _, item := range list {
			entry, _ := item.(*util.OrderedMap)
			if command, _ := entry.Get("command"); command != want {
				return false
			}
		}
	}
	return true
}

// ConfigureCopilotMcp upserts a tool entry in ~/.copilot/mcp-config.json.
func ConfigureCopilotMcp(toolID string) (changed bool, file string) {
	changed, file, _ = ConfigureCopilotMcpSafe(toolID)
	return changed, file
}

func ConfigureCopilotMcpSafe(toolID string) (changed bool, file string, err error) {
	p := util.CopilotPathsResolved()
	if err := util.EnsureDir(p.Dir); err != nil {
		return false, p.McpConfig, err
	}
	raw, readErr := util.ReadFileRetry(p.McpConfig)
	if readErr != nil && !os.IsNotExist(readErr) {
		return false, p.McpConfig, readErr
	}
	cfg := util.TryParseJsonc(string(raw))
	if len(raw) > 0 && cfg == nil {
		return false, p.McpConfig, fmt.Errorf("invalid Copilot MCP config %s", p.McpConfig)
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	}
	servers, err := copilotMcpServers(cfg, "mcpServers", p.McpConfig)
	if err != nil {
		return false, p.McpConfig, err
	}
	desired := copilotMcpDesired(toolID, false)

	if existing, ok := servers.Get(toolID); ok && copilotMcpEqual(existing, desired) {
		return false, p.McpConfig, nil
	} else if ok && !copilotManagedMcpEntry(existing, toolID, false) {
		return false, p.McpConfig, fmt.Errorf("refusing to overwrite foreign Copilot MCP entry %s", toolID)
	}
	servers.Set(toolID, desired)
	content, err := util.EditJSONC(string(raw), cfg)
	if err != nil {
		return false, p.McpConfig, err
	}
	if err := writeCopilotFile(p.McpConfig, content); err != nil {
		return false, p.McpConfig, err
	}
	return true, p.McpConfig, nil
}

// RemoveCopilotMcp deletes a tool entry from ~/.copilot/mcp-config.json.
func RemoveCopilotMcp(toolID string) bool {
	removed, _ := RemoveCopilotMcpSafe(toolID)
	return removed
}

func RemoveCopilotMcpSafe(toolID string) (bool, error) {
	p := util.CopilotPathsResolved()
	contents, err := util.ReadFileRetry(p.McpConfig)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw := string(contents)
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false, fmt.Errorf("invalid Copilot MCP config %s", p.McpConfig)
	}
	servers, err := copilotMcpServers(cfg, "mcpServers", p.McpConfig)
	if err != nil {
		return false, err
	}
	existing, has := servers.Get(toolID)
	if !has {
		return false, nil
	}
	if !copilotManagedMcpEntry(existing, toolID, false) {
		return false, fmt.Errorf("refusing to remove foreign Copilot MCP entry %s", toolID)
	}
	servers.Delete(toolID)
	content, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false, err
	}
	if err := writeCopilotFile(p.McpConfig, content); err != nil {
		return false, err
	}
	return true, nil
}

// CopilotMcpHas reports whether toolID is registered in copilot's MCP config.
func CopilotMcpHas(toolID string) bool {
	p := util.CopilotPathsResolved()
	raw, ok := util.ReadFileSafe(p.McpConfig)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(string(raw))
	if cfg == nil {
		return false
	}
	if s, ok := cfg.Get("mcpServers"); ok {
		if sm, ok := s.(*util.OrderedMap); ok {
			_, has := sm.Get(toolID)
			return has
		}
	}
	return false
}

// --- IDE (VS Code) MCP: .vscode/mcp.json ---

func ConfigureCopilotIdeMcp(toolID string) (changed bool, file string) {
	changed, file, _ = ConfigureCopilotIdeMcpSafe(toolID)
	return changed, file
}

func ConfigureCopilotIdeMcpSafe(toolID string) (changed bool, file string, err error) {
	if ProjectLocalDisabled {
		return false, "", nil
	}
	copilotProjectWriteMu.Lock()
	defer copilotProjectWriteMu.Unlock()
	return configureCopilotIdeMcpLocked(toolID)
}

func configureCopilotIdeMcpLocked(toolID string) (changed bool, file string, err error) {
	path := copilotIdeMcpFile()
	if err := util.EnsureDir(filepath.Dir(path)); err != nil {
		return false, path, err
	}
	raw, readErr := util.ReadFileRetry(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return false, path, readErr
	}
	cfg := util.TryParseJsonc(string(raw))
	if len(raw) > 0 && cfg == nil {
		return false, path, fmt.Errorf("invalid Copilot VS Code MCP config %s", path)
	}
	if cfg == nil {
		cfg = util.NewOrderedMap()
	}
	servers, err := copilotMcpServers(cfg, "servers", path)
	if err != nil {
		return false, path, err
	}
	desired := copilotMcpDesired(toolID, true)

	if existing, ok := servers.Get(toolID); ok && copilotMcpEqual(existing, desired) {
		return false, path, nil
	} else if ok && !copilotManagedMcpEntry(existing, toolID, true) {
		return false, path, fmt.Errorf("refusing to overwrite foreign Copilot VS Code MCP entry %s", toolID)
	}
	servers.Set(toolID, desired)
	content, err := util.EditJSONC(string(raw), cfg)
	if err != nil {
		return false, path, err
	}
	if err := writeCopilotFile(path, content); err != nil {
		return false, path, err
	}
	return true, path, nil
}

func copilotMcpServers(cfg *util.OrderedMap, key, path string) (*util.OrderedMap, error) {
	if v, ok := cfg.Get(key); ok {
		servers, ok := v.(*util.OrderedMap)
		if !ok {
			return nil, fmt.Errorf("Copilot MCP config %s has non-object %s", path, key)
		}
		return servers, nil
	}
	servers := util.NewOrderedMap()
	cfg.Set(key, servers)
	return servers, nil
}

// copilotHarness is the context-mode host id for the CLI or the VS Code surface.
func copilotHarness(ide bool) string {
	if ide {
		return "copilot-ide"
	}
	return "copilot"
}

func copilotMcpDesired(toolID string, ide bool) *util.OrderedMap {
	var spawn util.McpSpawn
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("copilot", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	} else {
		spawn = util.McpSpawnForAgent(copilotHarness(ide), toolID)
	}
	desired := util.NewOrderedMap()
	if ide {
		desired.Set("type", "stdio")
	} else {
		desired.Set("type", "local")
	}
	desired.Set("command", spawn.Command)
	desired.Set("args", toAnySlice(spawn.Args))
	if !ide {
		desired.Set("tools", []any{"*"})
	}
	if toolID == "context-mode" {
		env := util.NewOrderedMap()
		if ide {
			env.Set("CONTEXT_MODE_PLATFORM", "copilot-vscode")
		} else {
			env.Set("CONTEXT_MODE_PLATFORM", "copilot-cli")
		}
		env.Set("CONTEXT_MODE_COPILOT_PLUGIN", "1")
		desired.Set("env", env)
	}
	return desired
}

// copilotManagedMcpEntry also accepts older tokless run-mcp entries, such as
// npx fallback spawns or context-mode entries written before host flags existed.
func copilotManagedMcpEntry(v any, toolID string, ide bool) bool {
	return mcpRunEntry(v) || copilotMcpEqual(v, copilotMcpDesired(toolID, ide))
}

func copilotMcpEqual(existing any, desired *util.OrderedMap) bool {
	em, ok := existing.(*util.OrderedMap)
	if !ok || em.Len() != desired.Len() {
		return false
	}
	for _, key := range desired.Keys() {
		want, _ := desired.Get(key)
		have, ok := em.Get(key)
		if !ok || jsonString(have) != jsonString(want) {
			return false
		}
	}
	return true
}

func jsonString(v any) string {
	return util.StringifyJSON(v)
}

func RemoveCopilotIdeMcp(toolID string) bool {
	removed, _ := RemoveCopilotIdeMcpSafe(toolID)
	return removed
}

func RemoveCopilotIdeMcpSafe(toolID string) (bool, error) {
	if ProjectLocalDisabled {
		return false, nil
	}
	copilotProjectWriteMu.Lock()
	defer copilotProjectWriteMu.Unlock()
	return removeCopilotIdeMcpLocked(toolID)
}

func removeCopilotIdeMcpLocked(toolID string) (bool, error) {
	path := copilotIdeMcpFile()
	contents, err := util.ReadFileRetry(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw := string(contents)
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false, fmt.Errorf("invalid Copilot VS Code MCP config %s", path)
	}
	serversValue, exists := cfg.Get("servers")
	if !exists {
		return false, nil
	}
	servers, ok := serversValue.(*util.OrderedMap)
	if !ok {
		return false, fmt.Errorf("Copilot MCP config %s has non-object servers", path)
	}
	existing, has := servers.Get(toolID)
	if !has {
		return false, nil
	}
	if !copilotManagedMcpEntry(existing, toolID, true) {
		return false, fmt.Errorf("refusing to remove foreign Copilot VS Code MCP entry %s", toolID)
	}
	servers.Delete(toolID)
	content, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false, err
	}
	if err := writeCopilotFile(path, content); err != nil {
		return false, err
	}
	return true, nil
}

// CopilotMcpBounded reports whether the MCP entry for toolID is the tokless-bounded spawn.
func CopilotMcpBounded(toolID string, ide bool) bool {
	path := util.CopilotPathsResolved().McpConfig
	child := "mcpServers"
	if ide {
		if !IdeInProject() {
			return true
		}
		path = copilotIdeMcpFile()
		child = "servers"
	}
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	s, ok := cfg.Get(child)
	sm, isMap := s.(*util.OrderedMap)
	if !ok || !isMap {
		return false
	}
	existing, found := sm.Get(toolID)
	return found && copilotMcpEqual(existing, copilotMcpDesired(toolID, ide))
}

// CopilotProjectmemMcpBounded reports whether the projectmem MCP entry is the tokless-bounded spawn.
func CopilotProjectmemMcpBounded(ide bool) bool {
	return CopilotMcpBounded("projectmem", ide)
}

func CopilotIdeMcpHas(toolID string) bool {
	if !IdeInProject() {
		return true
	}
	raw, ok := util.ReadFileSafe(copilotIdeMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	if s, ok := cfg.Get("servers"); ok {
		if sm, ok := s.(*util.OrderedMap); ok {
			_, has := sm.Get(toolID)
			return has
		}
	}
	return false
}

// CopilotTransactionFileOwned reports whether a newly created transaction
// surface consists only of entries generated by Tokless.
func CopilotTransactionFileOwned(path string) bool {
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	base := filepath.Base(path)
	if base == "context-mode.json" || base == "tokless-codegraph-index.json" || base == "tokless-rtk.json" {
		cfg := util.TryParseJsonc(raw)
		for _, marker := range []string{"context-mode hook copilot-cli", "context-mode hook copilot-vscode", "copilot-hook codegraph-index", "rtk-hook copilot"} {
			if copilotHookOwned(cfg, marker) {
				return true
			}
		}
		return false
	}
	if path == copilotIdeMcpFile() || path == util.CopilotPathsResolved().McpConfig {
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		key, ide := "mcpServers", false
		if path == copilotIdeMcpFile() {
			key, ide = "servers", true
		}
		servers, ok := cfg.Get(key)
		entries, ok := servers.(*util.OrderedMap)
		if !ok || entries.Len() == 0 || cfg.Len() != 1 {
			return false
		}
		for _, toolID := range entries.Keys() {
			entry, _ := entries.Get(toolID)
			if !copilotManagedMcpEntry(entry, toolID, ide) {
				return false
			}
		}
		return true
	}
	const begin = "# tokless:copilot-instructions begin"
	const end = "# tokless:copilot-instructions end"
	if base == "copilot-instructions.md" {
		return strings.HasPrefix(raw, begin+"\n") && strings.HasSuffix(raw, end+"\n") && strings.Count(raw, begin) == 1 && strings.Count(raw, end) == 1
	}
	return false
}

// SyncCopilotIdeInstructions copies the CLI merged instruction body to the IDE file.
func SyncCopilotIdeInstructions() {
	_ = SyncCopilotIdeInstructionsSafe()
}

func SyncCopilotIdeInstructionsSafe() error {
	if ProjectLocalDisabled {
		return nil
	}
	copilotProjectWriteMu.Lock()
	defer copilotProjectWriteMu.Unlock()
	return syncCopilotIdeInstructionsLocked()
}

func syncCopilotIdeInstructionsLocked() error {
	cliPath := util.CopilotPathsResolved().Instructions
	contents, err := util.ReadFileRetry(cliPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	body := string(contents)
	ok := err == nil
	path := copilotIdeInstructionsFile()
	const begin = "# tokless:copilot-instructions begin"
	const end = "# tokless:copilot-instructions end"
	if !ok || strings.TrimSpace(body) == "" {
		if existing, exists := util.ReadFileSafe(path); exists {
			start, finish := strings.Index(existing, begin), strings.Index(existing, end)
			if start >= 0 && finish >= start {
				finish += len(end)
				remaining := existing[:start] + existing[finish:]
				if strings.TrimSpace(remaining) == "" {
					return clearCopilotProjectFileLocked(path)
				}
				return writeCopilotVSCodeFileLocked(path, strings.TrimRight(remaining, "\n")+"\n")
			}
		}
		return nil
	}
	if err := util.EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	managed := begin + "\n" + strings.TrimRight(body, "\n") + "\n" + end + "\n"
	if existing, ok := util.ReadFileSafe(path); ok && strings.TrimSpace(existing) != "" {
		start := strings.Index(existing, begin)
		finish := strings.Index(existing, end)
		if start < 0 || finish < start {
			return fmt.Errorf("refusing to overwrite foreign Copilot instructions %s", path)
		}
		finish += len(end)
		managed = existing[:start] + managed + existing[finish:]
	}
	return writeCopilotVSCodeFileLocked(path, managed)
}

func copilotKnownBinDirs() []string {
	dirs := []string{
		filepath.Join(util.Home(), ".local", "bin"),
		"/usr/local/bin",
	}
	if util.IsWin {
		if la := os.Getenv("LOCALAPPDATA"); la != "" {
			dirs = append(dirs, filepath.Join(la, "Microsoft", "WinGet", "Links"))
		}
	}
	return dirs
}

var copilot = &core.AgentManifest{
	ID:        "copilot",
	Label:     "GitHub Copilot",
	Homepage:  "https://github.com/github/copilot-cli",
	CLIBin:    "copilot",
	ConfigDir: func() string { return util.CopilotPathsResolved().Dir },
	Detect: func() core.Detection {
		return detectVSCodeAgent("copilot", util.CopilotPathsResolved().Dir, copilotKnownBinDirs(), "github.copilot-chat")
	},
}
