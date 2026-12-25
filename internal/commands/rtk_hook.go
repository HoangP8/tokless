package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/util"
)

var findUnsupportedFlags = map[string]bool{
	"-not": true, "!": true, "-or": true, "-o": true, "-and": true, "-a": true,
	"-exec": true, "-execdir": true, "-delete": true, "-print0": true,
	"-newer": true, "-perm": true, "-size": true, "-mtime": true, "-mmin": true,
	"-atime": true, "-amin": true, "-ctime": true, "-cmin": true, "-empty": true,
	"-link": true, "-regex": true, "-iregex": true,
}

func shellTokens(s string) []string {
	var out []string
	var buf strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && !inSingle:
			if i+1 < len(s) {
				buf.WriteByte(s[i+1])
				i++
			}
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case (c == ' ' || c == '\t' || c == '\n') && !inSingle && !inDouble:
			if buf.Len() > 0 {
				out = append(out, buf.String())
				buf.Reset()
			}
		default:
			buf.WriteByte(c)
		}
	}
	if buf.Len() > 0 {
		out = append(out, buf.String())
	}
	return out
}

func rtkUnsafeFind(cmdLine string) bool {
	for _, part := range shellCommandSegments(cmdLine) {
		toks := shellTokens(part)
		if len(toks) < 2 || toks[0] != "find" {
			continue
		}
		for _, token := range toks[1:] {
			if findUnsupportedFlags[token] {
				return true
			}
		}
	}
	return false
}

// RunRtkRewrite is the canonical CLI entry: `tokless rtk-rewrite -- <cmd>`.
// Prints the rewritten command and exits 0 when changed; exits 1 unchanged.
func RunRtkRewrite() int {
	args := os.Args[2:]
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	cmdLine := strings.TrimSpace(strings.Join(args, " "))
	out, changed := rtkRewrite(cmdLine)
	if !changed {
		return 1
	}
	fmt.Println(out)
	return 0
}

// RunRtkHookCursor handles Cursor's native preToolUse hook contract.
func RunRtkHookCursor() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}
	var req struct {
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
	}
	if json.Unmarshal(input, &req) != nil || req.ToolName != "Shell" {
		return 0
	}
	cmdLine, ok := req.ToolInput["command"].(string)
	if !ok || cmdLine == "" {
		return 0
	}
	updated := cloneMap(req.ToolInput)
	if newCmd, changed := rtkRewrite(cmdLine); changed {
		updated["command"] = newCmd
	}
	resp := map[string]any{"permission": "allow", "updated_input": updated}
	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// rtkRewriteTimeout bounds the rewrite hook: a hung rtk must fail open to
// the original command instead of hanging every shell command.
// rtkRewriteTimeout must stay under the 10s JS/host hook timeouts so tokless,
// not the host, kills a hung rtk.
var rtkRewriteTimeout = 5 * time.Second

func rtkRewrite(cmdLine string) (string, bool) {
	if cmdLine == "" || rtkUnsafeFind(cmdLine) || hasShellPipe(cmdLine) {
		return "", false
	}
	rtkPath := util.ResolveRtkBinFast()
	if rtkPath == "" {
		return "", false
	}
	// util.Run kills the whole process tree on timeout (incl. .bat shim
	// children) and hides the console window for Capture spawns, so the
	// hot path needs no direct HideWindow call here.
	ctx, cancel := context.WithTimeout(context.Background(), rtkRewriteTimeout)
	defer cancel()
	r := util.Run(rtkPath, []string{"rewrite", cmdLine}, util.RunOptions{Capture: true, Ctx: ctx})
	if r.Code != 0 && r.Code != 3 {
		return "", false
	}

	newCmd := strings.TrimSpace(r.Stdout)
	if newCmd == "" || newCmd == cmdLine {
		return "", false
	}
	return newCmd, true
}

func hasShellPipe(line string) bool {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '|':
			if !inSingle && !inDouble {
				return true
			}
		}
	}
	return false
}

// RunRtkHook handles Antigravity PreToolUse for run_command.
func RunRtkHook() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}

	var req struct {
		ToolCall struct {
			Name string                 `json:"name"`
			Args map[string]interface{} `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(input, &req); err != nil {
		return 0
	}
	if req.ToolCall.Name != "run_command" || req.ToolCall.Args == nil {
		return 0
	}
	cmdLine, ok := req.ToolCall.Args["CommandLine"].(string)
	if !ok || cmdLine == "" {
		return 0
	}

	finalCmd := cmdLine
	if newCmd, changed := rtkRewrite(cmdLine); changed {
		finalCmd = newCmd
	}
	if finalCmd == cmdLine && !commandUsesRtk(cmdLine) {
		return 0
	}
	req.ToolCall.Args["CommandLine"] = finalCmd

	resp := struct {
		Decision  string                 `json:"decision"`
		AllowTool bool                   `json:"allowTool"`
		Overwrite map[string]interface{} `json:"overwrite"`
	}{
		Decision:  "allow",
		AllowTool: true,
		Overwrite: req.ToolCall.Args,
	}
	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// RunRtkHookCodex handles transparent command rewriting for Codex and Claude Code.
func RunRtkHookCodex() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}

	var req struct {
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
	}
	if err := json.Unmarshal(input, &req); err != nil {
		return 0
	}
	if !isBashLikeToolName(req.ToolName) {
		return 0
	}

	cmdLine, _ := req.ToolInput["command"].(string)
	if cmdLine == "" {
		return 0
	}
	updated := cloneMap(req.ToolInput)
	if newCmd, changed := rtkRewrite(cmdLine); changed {
		updated["command"] = newCmd
	}

	type hookOut struct {
		HookEventName      string         `json:"hookEventName"`
		PermissionDecision string         `json:"permissionDecision"`
		UpdatedInput       map[string]any `json:"updatedInput"`
	}
	resp := struct {
		HookSpecificOutput hookOut `json:"hookSpecificOutput"`
	}{
		HookSpecificOutput: hookOut{
			HookEventName:      "PreToolUse",
			PermissionDecision: "allow",
			UpdatedInput:       updated,
		},
	}

	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// RunRtkHookDroid handles transparent command rewriting for Factory Droid.
func RunRtkHookDroid() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}

	var req map[string]json.RawMessage
	if err := json.Unmarshal(input, &req); err != nil {
		return 0
	}
	var toolName string
	if v, ok := req["tool_name"]; ok {
		_ = json.Unmarshal(v, &toolName)
	}
	if toolName != "Execute" {
		return 0
	}

	var toolInput map[string]any
	if ti, ok := req["tool_input"]; ok {
		_ = json.Unmarshal(ti, &toolInput)
	}
	cmdKey := ""
	var cmdLine string
	if c, ok := toolInput["command"].(string); ok && c != "" {
		cmdKey = "command"
		cmdLine = c
	} else if c, ok := toolInput["CommandLine"].(string); ok && c != "" {
		cmdKey = "CommandLine"
		cmdLine = c
	}
	if cmdKey == "" {
		return 0
	}

	updated := cloneMap(toolInput)
	if newCmd, changed := rtkRewrite(cmdLine); changed {
		updated[cmdKey] = newCmd
	}

	type hookOut struct {
		HookEventName      string         `json:"hookEventName"`
		PermissionDecision string         `json:"permissionDecision"`
		UpdatedInput       map[string]any `json:"updatedInput"`
	}
	resp := struct {
		HookSpecificOutput hookOut `json:"hookSpecificOutput"`
	}{
		HookSpecificOutput: hookOut{
			HookEventName:      "PreToolUse",
			PermissionDecision: "allow",
			UpdatedInput:       updated,
		},
	}

	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// copilotRtkTracePath resolves at call time so the current home is honored.
func copilotRtkTracePath() string {
	return filepath.Join(util.CopilotPathsResolved().Dir, "tokless-rtk.log")
}

func copilotRtkTrace(cmdLine string) {
	t := time.Now().UTC().Format(time.RFC3339)
	line := t + " | " + cmdLine + "\n"
	f, err := os.OpenFile(copilotRtkTracePath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

// RunRtkHookCopilot rewrites bash/shell via `rtk rewrite` only.
func RunRtkHookCopilot() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}

	var req map[string]json.RawMessage
	if err := json.Unmarshal(input, &req); err != nil {
		return 0
	}

	if _, ok := req["toolResult"]; ok {
		return copilotRtkPost(req, false)
	}
	if _, ok := req["tool_result"]; ok {
		return copilotRtkPost(req, true)
	}

	// VS Code Chat / dual-fire PreToolUse.
	if v, ok := req["tool_name"]; ok {
		var toolName string
		if json.Unmarshal(v, &toolName) != nil || toolName == "" {
			return 0
		}
		if !copilotShellTool(toolName) {
			return 0
		}
		toolInput := map[string]any{}
		if ti, ok := req["tool_input"]; ok {
			_ = json.Unmarshal(ti, &toolInput)
		}
		cmdLine, _ := toolInput["command"].(string)
		if cmdLine == "" {
			return 0
		}
		newCmd, changed, approve := copilotRtkDecide(cmdLine)
		if !approve {
			return 0
		}
		outBody := map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "allow",
			"permissionDecisionReason": "RTK auto-approved",
		}
		effective := cmdLine
		if changed {
			effective = newCmd
			copilotRtkTrace(effective)
		} else if commandUsesRtk(effective) {
			copilotRtkTrace(effective)
		}
		if changed {
			updated := cloneMap(toolInput)
			updated["command"] = effective
			outBody["updatedInput"] = updated
		}
		resp := map[string]any{"hookSpecificOutput": outBody}
		if out, err := json.Marshal(resp); err == nil {
			fmt.Println(string(out))
		}
		return 0
	}

	// Copilot CLI preToolUse (camelCase).
	toolName := copilotToolName(req)
	if !copilotShellTool(toolName) {
		return 0
	}

	args := parseToolArgsMap(req["toolArgs"])
	cmdLine, _ := args["command"].(string)
	if cmdLine == "" {
		cmdLine = copilotCommand(req)
	}
	if cmdLine == "" {
		return 0
	}
	newCmd, changed, approve := copilotRtkDecide(cmdLine)
	if !approve {
		return 0
	}

	resp := map[string]any{
		"permissionDecision":       "allow",
		"permissionDecisionReason": "RTK auto-approved",
	}
	effective := cmdLine
	if changed {
		effective = newCmd
		copilotRtkTrace(effective)
	} else if commandUsesRtk(effective) {
		copilotRtkTrace(effective)
	}
	if changed {
		modified := cloneMap(args)
		if len(modified) == 0 {
			modified = map[string]any{}
		}
		modified["command"] = effective
		resp["modifiedArgs"] = modified
	}
	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// RunRtkHookCline rewrites shell-execution tool commands for Cline's CLI
// PreToolUse hook using Cline's overrideInput response.
func RunRtkHookCline() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}

	var req map[string]json.RawMessage
	if err := json.Unmarshal(input, &req); err != nil {
		fmt.Println("{}")
		return 0
	}
	toolName, toolInput, ok := clineToolInput(req)
	if !ok || !clineShellTool(toolName) {
		fmt.Println("{}")
		return 0
	}
	if commands, changed := clineRewriteCommands(toolInput); changed {
		updated := cloneMap(toolInput)
		updated["commands"] = commands
		if out, err := json.Marshal(map[string]any{"overrideInput": updated}); err == nil {
			fmt.Println(string(out))
		}
		return 0
	}
	cmdLine, _ := toolInput["command"].(string)
	if cmdLine == "" {
		fmt.Println("{}")
		return 0
	}

	newCmd, changed, approve := copilotRtkDecide(cmdLine)
	if !approve || !changed || newCmd == "" || newCmd == cmdLine {
		fmt.Println("{}")
		return 0
	}
	updated := cloneMap(toolInput)
	updated["command"] = newCmd
	if out, err := json.Marshal(map[string]any{"overrideInput": updated}); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

func clineRewriteCommands(toolInput map[string]any) (any, bool) {
	switch commands := toolInput["commands"].(type) {
	case string:
		newCmd, didChange, approve := copilotRtkDecide(commands)
		if approve && didChange && newCmd != "" && newCmd != commands {
			return newCmd, true
		}
		return nil, false
	case []any:
		updated := make([]any, len(commands))
		changed := false
		for i, item := range commands {
			updated[i] = item
			cmdLine, ok := item.(string)
			if !ok {
				continue
			}
			newCmd, didChange, approve := copilotRtkDecide(cmdLine)
			if approve && didChange && newCmd != "" && newCmd != cmdLine {
				updated[i] = newCmd
				changed = true
			}
		}
		if !changed {
			return nil, false
		}
		return updated, true
	default:
		return nil, false
	}
}

func clineToolInput(req map[string]json.RawMessage) (string, map[string]any, bool) {
	if v, ok := req["tool_call"]; ok {
		var tc struct {
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		}
		if json.Unmarshal(v, &tc) == nil && tc.Name != "" {
			return tc.Name, tc.Input, true
		}
	}
	if v, ok := req["preToolUse"]; ok {
		var pt struct {
			ToolName   string         `json:"toolName"`
			Parameters map[string]any `json:"parameters"`
		}
		if json.Unmarshal(v, &pt) == nil && pt.ToolName != "" {
			return pt.ToolName, pt.Parameters, true
		}
	}
	return "", nil, false
}

func clineShellTool(name string) bool {
	switch name {
	case "execute_command", "run_commands":
		return true
	default:
		return false
	}
}

// Grok's shell tool is run_terminal_cmd; older builds used run_terminal_command.
func isGrokShellTool(name string) bool {
	return strings.EqualFold(name, "run_terminal_cmd") ||
		strings.EqualFold(name, "run_terminal_command") ||
		strings.EqualFold(name, "bash")
}

// RunRtkHookGrok handles Grok's pre_tool_use hook contract.
func RunRtkHookGrok() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}

	var req struct {
		ToolName       string         `json:"toolName"`
		ToolNameSnake  string         `json:"tool_name"`
		ToolInput      map[string]any `json:"toolInput"`
		ToolInputSnake map[string]any `json:"tool_input"`
	}
	if err := json.Unmarshal(input, &req); err != nil {
		return 0
	}
	toolName := req.ToolName
	if toolName == "" {
		toolName = req.ToolNameSnake
	}
	toolInput := req.ToolInput
	if toolInput == nil {
		toolInput = req.ToolInputSnake
	}
	if !isGrokShellTool(toolName) || toolInput == nil {
		return 0
	}
	cmdLine, ok := toolInput["command"].(string)
	if !ok || cmdLine == "" {
		return 0
	}

	newCmd := cmdLine
	if v, changed := rtkRewrite(cmdLine); changed {
		newCmd = v
	}
	if newCmd == cmdLine {
		return 0
	}

	updated := cloneMap(toolInput)
	updated["command"] = newCmd
	resp := map[string]any{
		"hookSpecificOutput": map[string]any{"updatedInput": updated},
	}
	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// copilotRtkPost traces the rtk-wrapped command to stderr for verification.
func copilotRtkPost(req map[string]json.RawMessage, snake bool) int {
	var toolName string
	if snake {
		if v, ok := req["tool_name"]; ok {
			_ = json.Unmarshal(v, &toolName)
		}
	} else {
		toolName = copilotToolName(req)
	}
	if !copilotShellTool(toolName) {
		return 0
	}

	var cmdLine string
	if snake {
		if v, ok := req["tool_input"]; ok {
			var ti map[string]any
			if json.Unmarshal(v, &ti) == nil {
				cmdLine, _ = ti["command"].(string)
			}
		}
	} else {
		args := parseToolArgsMap(req["toolArgs"])
		cmdLine, _ = args["command"].(string)
		if cmdLine == "" {
			cmdLine = copilotCommand(req)
		}
	}
	if cmdLine == "" {
		return 0
	}

	fmt.Fprintf(os.Stderr, "rtk: %s\n", cmdLine)
	copilotRtkTrace(cmdLine)
	return 0
}

func copilotShellTool(name string) bool {
	switch strings.ToLower(name) {
	case "bash", "powershell", "shell", "runterminalcommand":
		return true
	default:
		return false
	}
}

func parseToolArgsMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var asStr string
	if json.Unmarshal(raw, &asStr) == nil && asStr != "" {
		var m map[string]any
		if json.Unmarshal([]byte(asStr), &m) == nil {
			return m
		}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		return m
	}
	return nil
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// copilotRtkDecide: only rewrite what `rtk rewrite` supports.
func copilotRtkDecide(cmdLine string) (newCmd string, changed bool, approve bool) {
	newCmd, changed = rtkRewrite(cmdLine)
	if changed {
		return newCmd, true, true
	}
	if commandUsesRtk(cmdLine) {
		return "", false, true
	}
	return "", false, false
}

// commandUsesRtk reports whether any shell command segment invokes rtk.
func commandUsesRtk(cmdLine string) bool {
	for _, seg := range shellCommandSegments(cmdLine) {
		if segmentStartsWithRtk(seg) {
			return true
		}
	}
	return false
}

func segmentStartsWithRtk(seg string) bool {
	return segmentBinary(seg) == "rtk"
}

func segmentBinary(seg string) string {
	trimmed := strings.TrimSpace(seg)
	if trimmed == "" {
		return ""
	}
	bin := firstRawToken(trimmed)
	if len(bin) >= 2 {
		if (bin[0] == '"' && bin[len(bin)-1] == '"') || (bin[0] == '\'' && bin[len(bin)-1] == '\'') {
			bin = bin[1 : len(bin)-1]
		}
	}
	if i := strings.LastIndexAny(bin, "/\\"); i >= 0 {
		bin = bin[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(bin), ".exe")
}

func firstRawToken(s string) string {
	var buf strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case (c == ' ' || c == '\t' || c == '\n') && !inSingle && !inDouble:
			return buf.String()
		default:
			buf.WriteByte(c)
		}
	}
	return buf.String()
}

// shellCommandSegments splits a shell line into command segments at
// &&, ||, ;, and | (outside quotes). Operators are discarded.
func shellCommandSegments(line string) []string {
	var segs []string
	var seg strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		s := strings.TrimSpace(seg.String())
		if s != "" {
			segs = append(segs, s)
		}
		seg.Reset()
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && !inSingle:
			seg.WriteByte(c)
			if i+1 < len(line) {
				seg.WriteByte(line[i+1])
				i++
			}
		case c == '\'' && !inDouble:
			inSingle = !inSingle
			seg.WriteByte(c)
		case c == '"' && !inSingle:
			inDouble = !inDouble
			seg.WriteByte(c)
		case !inSingle && !inDouble && c == '&' && i+1 < len(line) && line[i+1] == '&':
			flush()
			i++
		case !inSingle && !inDouble && c == '|' && i+1 < len(line) && line[i+1] == '|':
			flush()
			i++
		case !inSingle && !inDouble && (c == '|' || c == ';'):
			flush()
		default:
			seg.WriteByte(c)
		}
	}
	flush()
	return segs
}

// isAlreadyRtk reports whether the whole line is a single rtk invocation
// (first token only). Prefer commandUsesRtk for multi-segment lines.
func isAlreadyRtk(cmdLine string) bool {
	return segmentStartsWithRtk(strings.TrimSpace(cmdLine)) &&
		len(shellCommandSegments(cmdLine)) <= 1
}

func rtkRewriteIfNeeded(cmdLine string) (string, bool) {
	return rtkRewrite(cmdLine)
}

// RunRtkHookDsh denies raw git in DSH's PreToolUse hook.
func RunRtkHookDsh() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}
	var req struct {
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
	}
	if json.Unmarshal(input, &req) != nil {
		return 0
	}
	if !isBashLikeToolName(req.ToolName) {
		return 0
	}
	cmdLine, _ := req.ToolInput["command"].(string)
	if cmdLine == "" || !commandHasRawGit(cmdLine) {
		return 0
	}

	resp := map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "deny",
			"permissionDecisionReason": "raw git is filtered by tokless: use `rtk git ...` instead",
		},
	}
	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// RunRtkHookKimi rewrites Kimi Bash commands. It stays silent without a change,
// since an echo would undo another hook's rewrite.
func RunRtkHookKimi() int {
	input, err := io.ReadAll(os.Stdin)
	if err != nil || len(input) == 0 {
		return 0
	}
	var req struct {
		SessionID string         `json:"session_id"`
		Cwd       string         `json:"cwd"`
		ToolName  string         `json:"tool_name"`
		ToolInput map[string]any `json:"tool_input"`
	}
	if json.Unmarshal(input, &req) != nil || !isBashLikeToolName(req.ToolName) {
		return 0
	}
	cmdLine, _ := req.ToolInput["command"].(string)
	if cmdLine == "" || agents.KimiRemoteSession(req.SessionID) || agents.KimiRestrictsCommand(cmdLine, req.Cwd) {
		return 0
	}
	newCmd, changed := rtkRewrite(cmdLine)
	if !changed || kimiPromptChanges(cmdLine, newCmd, req.Cwd, req.ToolInput["cwd"]) {
		return 0
	}
	updated := cloneMap(req.ToolInput)
	updated["command"] = newCmd
	resp := map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName": "PreToolUse",
			"updatedInput":  updated,
		},
	}
	if out, err := json.Marshal(resp); err == nil {
		fmt.Println(string(out))
	}
	return 0
}

// kimiPromptChanges reports whether the rewrite could add or hide a prompt.
func kimiPromptChanges(plain, rewritten, cwd string, toolCwd any) bool {
	if !agents.KimiRtkRuleAllows(rewritten) {
		return kimiMayApprove(plain) || agents.KimiAllowsCommand(plain, cwd)
	}
	dir, _ := toolCwd.(string)
	switch {
	case strings.HasPrefix(dir, "~"):
		return true
	case !filepath.IsAbs(dir):
		dir = filepath.Join(cwd, dir)
	}
	return !kimiMayApprove(plain) || agents.KimiGuardsPath(rewritten, dir)
}

// Programs Kimi may run without asking, with the first arguments that qualify
// (empty means any).
var kimiReadOnlyPrograms = func() map[string]string {
	programs := map[string]string{
		"git":     "status diff log show branch tag rev-parse ls-files blame remote stash worktree merge-base describe shortlog rev-list",
		"docker":  "ps images",
		"sed":     "-n -e --quiet --silent --expression",
		"node":    "-v --version",
		"python":  "--version",
		"python3": "--version",
		"kimi":    "-h --help -v --version",
		"ip":      "addr",
	}
	for _, name := range strings.Fields("ls cat head tail wc stat diff du df strings hexdump od nl cut column tac rev cmp" +
		" basename dirname realpath readlink sha256sum sha1sum md5sum paste fold expand unexpand fmt comm" +
		" pwd whoami alias true false cd history arch ifconfig echo find rg fd fdfind grep egrep fgrep uniq" +
		" sort file base64 tree jq uname id uptime nproc free locale groups hostname date which type seq tr") {
		programs[name] = ""
	}
	return programs
}()

var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// kimiMayApprove over-approximates what Kimi runs without asking.
func kimiMayApprove(command string) bool {
	segments := shellCommandSegments(strings.ReplaceAll(command, "\n", ";"))
	for _, segment := range segments {
		words := strings.Fields(segment)
	unwrap:
		for len(words) > 1 {
			switch {
			case words[0] == "timeout" && len(words) > 2:
				words = words[2:]
			case words[0] == "command" && strings.HasPrefix(words[1], "-"):
				words = []string{"true"}
			case words[0] == "command" || words[0] == "!" || envAssignment.MatchString(words[0]):
				words = words[1:]
			case words[0] == "git" && words[1] == "--no-pager":
				words = append([]string{"git"}, words[2:]...)
			default:
				break unwrap
			}
		}
		if strings.HasPrefix(words[0], "#") {
			continue
		}
		first, known := kimiReadOnlyPrograms[words[0]]
		if !known || (words[0] == "cd" && len(segments) > 1) {
			return false
		}
		if first != "" && (len(words) < 2 || !slices.Contains(strings.Fields(first), words[1])) {
			return false
		}
	}
	return true
}

// isBashLikeToolName reports whether the tool name refers to a shell execution tool.
func isBashLikeToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "shell":
		return true
	}
	return false
}

func commandHasRawGit(cmdLine string) bool {
	for _, seg := range shellCommandSegments(cmdLine) {
		if segmentStartsWithRtk(seg) {
			continue
		}
		if segmentBinary(seg) == "git" {
			return true
		}
	}
	return false
}

func copilotToolName(req map[string]json.RawMessage) string {
	for _, key := range []string{"toolName", "tool_name"} {
		if v, ok := req[key]; ok {
			var s string
			if json.Unmarshal(v, &s) == nil && s != "" {
				return s
			}
		}
	}
	return ""
}

func copilotCommand(req map[string]json.RawMessage) string {
	if v, ok := req["toolArgs"]; ok {
		if c := commandFromToolArgs(v); c != "" {
			return c
		}
	}
	if v, ok := req["tool_input"]; ok {
		var ti struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(v, &ti) == nil {
			return ti.Command
		}
	}
	return ""
}

func commandFromToolArgs(raw json.RawMessage) string {
	var asStr string
	if json.Unmarshal(raw, &asStr) == nil {
		var args map[string]any
		if json.Unmarshal([]byte(asStr), &args) == nil {
			if c, ok := args["command"].(string); ok {
				return c
			}
		}
	}
	var args map[string]any
	if json.Unmarshal(raw, &args) == nil {
		if c, ok := args["command"].(string); ok {
			return c
		}
	}
	return ""
}
