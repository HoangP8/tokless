package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func McpCommand(agentID, toolID string) []string {
	spawn := util.McpSpawnForAgent(agentID, toolID)
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex(agentID, util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	}
	return append([]string{spawn.Command}, spawn.Args...)
}

// mcpEntryCommand extracts command+args from a JSON MCP entry.
func mcpEntryCommand(v any) []string {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return nil
	}
	cmd, _ := m.Get("command")
	args, _ := m.Get("args")
	var out []string
	switch c := cmd.(type) {
	case string:
		out = []string{c}
	case []any:
		for _, x := range c {
			s, ok := x.(string)
			if !ok {
				return nil
			}
			out = append(out, s)
		}
	default:
		return nil
	}
	if list, ok := args.([]any); ok {
		for _, x := range list {
			s, ok := x.(string)
			if !ok {
				return nil
			}
			out = append(out, s)
		}
	}
	return out
}

func ConfigureAmpMcp(toolID string) (bool, string, error) {
	p := util.AmpPathsResolved()
	_ = util.EnsureDir(p.Dir)
	raw, _ := util.ReadFileSafe(p.Config)
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return false, p.Config, fmt.Errorf("mcp %s: unparseable config %s", toolID, p.Config)
		}
		cfg = util.NewOrderedMap()
	}
	servers, ok := mapChild(cfg, "amp.mcpServers")
	if !ok {
		if _, exists := cfg.Get("amp.mcpServers"); exists {
			return false, p.Config, fmt.Errorf("mcp %s: amp.mcpServers is not an object", toolID)
		}
		servers = util.NewOrderedMap()
		cfg.Set("amp.mcpServers", servers)
	}
	cmd := McpCommand("amp", toolID)
	if old, ok := servers.Get(toolID); ok {
		if !ampMcpOwned(toolID) {
			return false, p.Config, fmt.Errorf("mcp %s: foreign entry present; refusing to overwrite", toolID)
		}
		// Owned: update managed keys only, preserve env/extra user keys.
		em, isMap := old.(*util.OrderedMap)
		if !isMap {
			return false, p.Config, fmt.Errorf("mcp %s: foreign entry present; refusing to overwrite", toolID)
		}
		em.Set("type", "stdio")
		em.Set("command", cmd[0])
		em.Set("args", cmd[1:])
		em.Set("disabled", false)
	} else {
		entry := util.NewOrderedMap()
		entry.Set("type", "stdio")
		entry.Set("command", cmd[0])
		entry.Set("args", cmd[1:])
		entry.Set("disabled", false)
		servers.Set(toolID, entry)
	}
	out, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false, p.Config, err
	}
	if out == raw {
		return false, p.Config, nil
	}
	return util.WriteFile(p.Config, out) == nil, p.Config, nil
}

// ConfigureAmpMcpSafe is ConfigureAmpMcp: it already surfaces errors.
func ConfigureAmpMcpSafe(toolID string) (bool, string, error) {
	return ConfigureAmpMcp(toolID)
}

func ampMcpHas(toolID string, command []string) bool {
	raw, ok := util.ReadFileSafe(util.AmpPathsResolved().Config)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	servers, ok := mapChild(cfg, "amp.mcpServers")
	if !ok {
		return false
	}
	v, ok := servers.Get(toolID)
	if !ok {
		return false
	}
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	typ, _ := m.Get("type")
	got, _ := m.Get("command")
	args, _ := m.Get("args")
	disabled, _ := m.Get("disabled")
	return typ == "stdio" && got == command[0] && disabled != true && argsEq(args, command[1:])
}

func removeAmpMcp(toolID string) bool {
	changed, _ := removeAmpMcpSafe(toolID)
	return changed
}

func removeAmpMcpSafe(toolID string) (bool, error) {
	f := util.AmpPathsResolved().Config
	raw, ok := util.ReadFileSafe(f)
	if !ok {
		return false, nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false, fmt.Errorf("mcp %s: unparseable config %s", toolID, f)
	}
	servers, ok := mapChild(cfg, "amp.mcpServers")
	if !ok {
		return false, nil
	}
	if _, ok := servers.Get(toolID); !ok {
		return false, nil
	}
	if !ampMcpOwned(toolID) {
		return false, fmt.Errorf("mcp %s: foreign entry present; refusing to remove", toolID)
	}
	servers.Delete(toolID)
	err := util.WriteJSONC(f, raw, cfg)
	return err == nil, err
}

// newMcpRequest applies options and defaults the command to the agent's canonical spawn.
func newMcpRequest(agentID, toolID string, opts ...core.McpOption) core.McpRequest {
	req := core.McpRequest{ToolID: toolID}
	for _, opt := range opts {
		opt(&req)
	}
	if req.Command == nil {
		req.Command = McpCommand(agentID, toolID)
	}
	return req
}

func jsonMcpAdapter(id string, pathFn func() string, nested string) agentMcpAdapter {
	return agentMcpAdapter{id: id,
		owned: jsonMcpOwned(pathFn, nested),
		configure: func(req core.McpRequest) core.McpReply {
			path := pathFn()
			_ = util.EnsureDir(filepath.Dir(path))
			raw, _ := util.ReadFileSafe(path)
			cfg := util.TryParseJsonc(raw)
			if cfg == nil {
				if strings.TrimSpace(raw) != "" {
					return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: unparseable config %s", req.ToolID, path)}
				}
				cfg = util.NewOrderedMap()
			}
			servers, ok := nestedChild(cfg, nested, true)
			if !ok {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: config path %s is not an object", req.ToolID, nested)}
			}
			if current, exists := servers.Get(req.ToolID); exists && !toklessMcpEntry(current) {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: foreign entry present; refusing to overwrite", req.ToolID)}
			}
			entry := util.NewOrderedMap()
			entry.Set("command", req.Command[0])
			entry.Set("args", req.Command[1:])
			entry.Set("type", "stdio")
			entry.Set("enable", true)
			servers.Set(req.ToolID, entry)
			return core.McpReply{Changed: util.WriteJSONC(path, raw, cfg) == nil, File: path}
		},
		remove: func(req core.McpRequest) core.McpReply {
			path := pathFn()
			raw, _ := util.ReadFileSafe(path)
			cfg := util.TryParseJsonc(raw)
			if cfg == nil {
				if strings.TrimSpace(raw) != "" {
					return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: unparseable config %s", req.ToolID, path)}
				}
				return core.McpReply{File: path}
			}
			servers, ok := nestedChild(cfg, nested, false)
			if !ok {
				return core.McpReply{File: path}
			}
			current, exists := servers.Get(req.ToolID)
			if !exists {
				return core.McpReply{File: path}
			}
			if !toklessMcpEntry(current) {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: foreign entry present; refusing to remove", req.ToolID)}
			}
			servers.Delete(req.ToolID)
			err := util.WriteJSONC(path, raw, cfg)
			return core.McpReply{Changed: err == nil, File: path, Err: err}
		},
		has: func(req core.McpRequest) bool {
			path := pathFn()
			cfg := loadMcpJson(path)
			servers, ok := nestedChild(cfg, nested, false)
			if !ok {
				return false
			}
			v, ok := servers.Get(req.ToolID)
			if !ok {
				return false
			}
			if req.AnyShape {
				return true
			}
			m, ok := v.(*util.OrderedMap)
			if !ok {
				return false
			}
			cmd, _ := m.Get("command")
			args, _ := m.Get("args")
			typ, _ := m.Get("type")
			return cmd == req.Command[0] && argsEq(args, req.Command[1:]) && (typ == "stdio" || typ == nil)
		},
	}
}

// nestedChild resolves a possibly dotted config path (e.g. "mcp.servers") to
// its child object, creating intermediate objects when create is true. Non-dotted
// keys behave like mapChild.
func nestedChild(cfg *util.OrderedMap, path string, create bool) (*util.OrderedMap, bool) {
	cur := cfg
	parts := strings.Split(path, ".")
	for _, part := range parts {
		v, ok := cur.Get(part)
		if !ok {
			if !create {
				return nil, false
			}
			child := util.NewOrderedMap()
			cur.Set(part, child)
			cur = child
			continue
		}
		child, ok := v.(*util.OrderedMap)
		if !ok {
			return nil, false
		}
		cur = child
	}
	return cur, true
}

func toklessMcpEntry(v any) bool {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	command, ok := m.Get("command")
	if !ok {
		return false
	}
	var first string
	switch c := command.(type) {
	case string:
		first = c
	case []any:
		if len(c) == 0 {
			return false
		}
		s, ok := c[0].(string)
		if !ok {
			return false
		}
		first = s
	default:
		return false
	}
	return util.IsToklessBinary(first)
}

func loadMcpJson(path string) *util.OrderedMap {
	raw, _ := util.ReadFileSafe(path)
	if cfg := util.TryParseJsonc(raw); cfg != nil {
		return cfg
	}
	return util.NewOrderedMap()
}

// dshBlock locates the `- insert:` block that holds mcp-<toolID> in raw.
func dshBlock(raw, toolID string) (start, end int, ok bool) {
	id := "    - id: mcp-" + toolID + "\n"
	idx := strings.Index(raw, id)
	if idx < 0 {
		return 0, 0, false
	}
	start = strings.LastIndex(raw[:idx], "\n- insert:")
	if start < 0 {
		if !strings.HasPrefix(raw, "- insert:") {
			return 0, 0, false
		}
		start = 0
	} else {
		start++
	}
	lineEnd := idx + len(id)
	end = dshBlockEnd(raw, lineEnd)
	return start, end, true
}

// dshBlockEnd ends a - insert: item at the next sibling entry or dedent,
// so sibling plugins under the same insert list are never deleted.
func dshBlockEnd(raw string, from int) int {
	rest := raw[from:]
	for off := 0; off < len(rest); {
		nl := strings.IndexByte(rest[off:], '\n')
		lineEnd := len(rest)
		if nl >= 0 {
			lineEnd = off + nl
		}
		line := rest[off:lineEnd]
		if off > 0 && (strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "    - id:")) {
			return from + off
		}
		if nl < 0 {
			break
		}
		off = lineEnd + 1
	}
	return len(raw)
}

// dshRemovalStart keeps the "- insert:" header when a sibling entry follows
// the removed item, so siblings stay under a valid insert list.
func dshRemovalStart(raw string, start, itemIdx, end int) int {
	if end < len(raw) && strings.HasPrefix(raw[end:], "    - id:") {
		if ls := strings.LastIndex(raw[:itemIdx], "\n"); ls >= start {
			return ls + 1
		}
	}
	return start
}

// dshUpstreamBlock reports whether the mcp-codegraph block is exactly what
// upstream's installer writes (bare `codegraph serve --mcp`, no other keys).
// That block cannot start without Node, so it is replaced when Bun stands in
// for Node. Any other block, including a user's own, is left alone.
func dshUpstreamBlock(raw, toolID string) bool {
	if !util.BunOnlyUnix() {
		return false
	}
	start, end, ok := dshBlock(raw, toolID)
	if !ok {
		return false
	}
	var lines []string
	for _, l := range strings.Split(raw[start:end], "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 8 || !strings.HasPrefix(lines[6], "command:") || !strings.HasPrefix(lines[7], "args:") {
		return false
	}
	fixed := []string{"- insert:", "- id: mcp-codegraph", "name: '@deepseek-ai/dsh-mcp-client'", "config:", "serverName: codegraph", "transport: stdio"}
	for i, want := range fixed {
		if lines[i] != want {
			return false
		}
	}
	// args is either inline (`["serve","--mcp"]`) or a YAML block list.
	args := strings.TrimPrefix(lines[7], "args:")
	for _, l := range lines[8:] {
		args += "," + strings.TrimPrefix(l, "- ")
	}
	args = strings.NewReplacer(" ", "", "\"", "", "'", "", "[", "", "]", "").Replace(args)
	cmd := strings.Trim(strings.TrimPrefix(lines[6], "command:"), " \"'")
	return filepath.Base(cmd) == "codegraph" && strings.TrimPrefix(args, ",") == "serve,--mcp"
}

func dshMcpAdapter() agentMcpAdapter {
	return agentMcpAdapter{id: "dsh",
		configure: func(req core.McpRequest) core.McpReply {
			path := dshPatchFile()
			cmd := req.Command
			entry := fmt.Sprintf("\n- insert:\n    - id: mcp-%s\n      name: '@deepseek-ai/dsh-mcp-client'\n      config:\n        serverName: %s\n        transport: stdio\n        command: %s\n        args: %s\n", req.ToolID, req.ToolID, yamlQuote(cmd[0]), yamlStringList(cmd[1:]))
			raw, _ := util.ReadFileSafe(path)
			if dshUpstreamBlock(raw, req.ToolID) {
				start, end, _ := dshBlock(raw, req.ToolID)
				result := raw[:start] + strings.Trim(entry, "\n") + raw[end:]
				if end == len(raw) {
					result += "\n"
				}
				err := util.WriteFile(path, result)
				return core.McpReply{Changed: err == nil, File: path, Err: err}
			}
			if strings.Contains(raw, "serverName: "+req.ToolID) {
				return core.McpReply{File: path}
			}
			if strings.Contains(raw, "id: mcp-"+req.ToolID) {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: foreign entry present; refusing to overwrite", req.ToolID)}
			}
			_ = util.EnsureDir(filepath.Dir(path))
			err := util.WriteFile(path, raw+entry)
			return core.McpReply{Changed: err == nil, File: path, Err: err}
		},
		remove: func(req core.McpRequest) core.McpReply {
			path := dshPatchFile()
			raw, _ := util.ReadFileSafe(path)
			id := "    - id: mcp-" + req.ToolID + "\n"
			idx := strings.Index(raw, id)
			if idx < 0 {
				return core.McpReply{File: path}
			}
			start := strings.LastIndex(raw[:idx], "\n- insert:")
			if start < 0 {
				if strings.HasPrefix(raw, "- insert:") {
					start = 0
				} else {
					return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: refusing to remove foreign block", req.ToolID)}
				}
			} else {
				start++
			}
			lineEnd := idx + len(id)
			end := dshBlockEnd(raw, lineEnd)
			start = dshRemovalStart(raw, start, idx, end)
			block := raw[start:end]
			if !strings.Contains(block, "id: mcp-"+req.ToolID) || !strings.Contains(block, "serverName: "+req.ToolID) || !strings.Contains(block, "dsh-mcp-client") || !strings.Contains(block, "tokless") {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: refusing to remove foreign block", req.ToolID)}
			}
			result := raw[:start] + raw[end:]
			if end == len(raw) {
				result = strings.TrimRight(result, "\r\n") + "\n"
			}
			err := util.WriteFile(path, result)
			return core.McpReply{Changed: err == nil, File: path, Err: err}
		},
		has: func(req core.McpRequest) bool {
			path := dshPatchFile()
			raw, _ := util.ReadFileSafe(path)
			return strings.Contains(raw, "serverName: "+req.ToolID) && !dshUpstreamBlock(raw, req.ToolID)
		},
	}
}

func yamlQuote(s string) string        { b, _ := json.Marshal(s); return string(b) }
func yamlStringList(a []string) string { b, _ := json.Marshal(a); return string(b) }

// agentMcpAdapter folds a set of package-level MCP functions into core.McpAdapter.
type agentMcpAdapter struct {
	id        string
	configure func(core.McpRequest) core.McpReply
	remove    func(core.McpRequest) core.McpReply
	has       func(core.McpRequest) bool
	owned     func(toolID string) bool
}

func (a agentMcpAdapter) ConfigureMcp(toolID string, opts ...core.McpOption) core.McpReply {
	return a.configure(newMcpRequest(a.id, toolID, opts...))
}

func (a agentMcpAdapter) RemoveMcp(toolID string, opts ...core.McpOption) core.McpReply {
	return a.remove(newMcpRequest(a.id, toolID, opts...))
}

func (a agentMcpAdapter) HasMcp(toolID string, opts ...core.McpOption) bool {
	return a.has(newMcpRequest(a.id, toolID, opts...))
}

// mcpRunArgv reports whether argv is a tokless binary that runs run-mcp.
func mcpRunArgv(argv []string) bool {
	return len(argv) >= 2 && util.IsToklessBinary(argv[0]) && argv[1] == "run-mcp"
}

// upstreamCodegraphArgv matches the command codegraph's own installer writes over tokless's entry.
func upstreamCodegraphArgv(toolID string, argv []string) bool {
	return toolID == "codegraph" && slices.Equal(argv, []string{"codegraph", "serve", "--mcp"})
}

// upstreamCodegraphEntry is upstreamCodegraphArgv for a JSON entry without user keys.
func upstreamCodegraphEntry(toolID string, v any) bool {
	m, ok := v.(*util.OrderedMap)
	if !ok || slices.ContainsFunc(m.Keys(), func(k string) bool { return k != "type" && k != "command" && k != "args" && k != "alwaysLoad" }) {
		return false
	}
	return upstreamCodegraphArgv(toolID, mcpEntryCommand(m))
}

// mcpRunEntry reports whether v is a stdio entry that runs tokless run-mcp.
// command is a string with args, or one argv array.
func mcpRunEntry(v any) bool {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	command, _ := m.Get("command")
	switch c := command.(type) {
	case string:
		args, _ := m.Get("args")
		list, _ := args.([]any)
		return mcpRunArgv(append([]string{c}, stringArgs(list)...))
	case []any:
		return mcpRunArgv(stringArgs(c))
	}
	return false
}

// mcpEntryOwnedIn reports whether toolID under servers is a tokless run-mcp entry.
func mcpEntryOwnedIn(servers *util.OrderedMap, toolID string) bool {
	if servers == nil {
		return false
	}
	v, ok := servers.Get(toolID)
	return ok && mcpRunEntry(v)
}

// jsonMcpOwned reports whether the JSON config at pathFn holds a tokless-owned entry under child.
func jsonMcpOwned(pathFn func() string, child string) func(string) bool {
	return func(toolID string) bool {
		raw, ok := util.ReadFileSafe(pathFn())
		if !ok {
			return false
		}
		cfg := util.TryParseJsonc(raw)
		if cfg == nil {
			return false
		}
		servers, ok := nestedChild(cfg, child, false)
		return ok && mcpEntryOwnedIn(servers, toolID)
	}
}

func openCodeMcpOwned(cfg *util.OrderedMap, toolID string) bool {
	if cfg == nil {
		return false
	}
	servers, ok := mapChild(cfg, "mcp")
	return ok && mcpEntryOwnedIn(servers, toolID)
}

// ampMcpOwned reads the flat "amp.mcpServers" key, which nestedChild would split.
func ampMcpOwned(toolID string) bool {
	raw, ok := util.ReadFileSafe(util.AmpPathsResolved().Config)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	servers, ok := mapChild(cfg, "amp.mcpServers")
	return ok && mcpEntryOwnedIn(servers, toolID)
}

func codexMcpOwned(toolID string) bool {
	raw, ok := util.ReadFileSafe(util.CodexPathsResolved().Config)
	if !ok {
		return false
	}
	block, ok := codexMcpBlock(raw, toolID)
	if !ok {
		return false
	}
	command, args := parseCodexMcpBlock(block)
	return mcpRunArgv(append([]string{command}, args...))
}

func grokMcpOwned(toolID string) bool {
	raw, ok := util.ReadFileSafe(grokConfigFile())
	if !ok {
		return false
	}
	command, args, _, found := grokMcpFields(raw, toolID)
	return found && mcpRunArgv(append([]string{command}, args...))
}

// cursorMcpOwned fails on any foreign entry under toolID in any target.
func cursorMcpOwned(toolID string) bool {
	found := false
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
		v, has := servers.Get(toolID)
		if !has {
			continue
		}
		if !mcpRunEntry(v) {
			return false
		}
		found = true
	}
	return found
}

func copilotMcpOwned(toolID string) bool {
	cli := jsonMcpOwned(func() string { return util.CopilotPathsResolved().McpConfig }, "mcpServers")
	if cli(toolID) {
		return true
	}
	if ProjectLocalDisabled {
		return false
	}
	return jsonMcpOwned(copilotIdeMcpFile, "servers")(toolID)
}

// --- claude ---

func claudeMcpServers() (*util.OrderedMap, bool) {
	raw, ok := util.ReadFileSafe(util.ClaudeCodePaths().GlobalJSON)
	if !ok {
		return nil, false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return nil, false
	}
	return mapChild(cfg, "mcpServers")
}

func claudeMcpPresent(toolID string) bool {
	servers, ok := claudeMcpServers()
	if !ok {
		return false
	}
	_, has := servers.Get(toolID)
	return has
}

// claudeMcpHas reports whether claude.json holds the exact command for toolID.
func claudeMcpHas(toolID string, command []string) bool {
	servers, ok := claudeMcpServers()
	if !ok || len(command) == 0 {
		return false
	}
	v, has := servers.Get(toolID)
	if !has {
		return false
	}
	em, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	cmd, _ := em.Get("command")
	args, _ := em.Get("args")
	if cmd == command[0] && argsEq(args, command[1:]) {
		return true
	}
	// Accept unwrapped codegraph (pre-Phase-2 shape) in ~/.claude.json.
	// Live config may use bare "codegraph", the resolved spawn path, or its base.
	if toolID == "codegraph" && !util.BunOnlyUnix() {
		unwrapped := util.PickMcpSpawn("codegraph", "serve", "--mcp")
		if (cmd == "codegraph" || cmd == unwrapped.Command || cmd == filepath.Base(unwrapped.Command)) && argsEq(args, unwrapped.Args) {
			return true
		}
	}
	return false
}

// --- codex ---

func codexMcpSection(toolID string) string {
	if toolID == "context-mode" {
		return "mcp_servers.context_mode"
	}
	return "mcp_servers." + toolID
}

func codexMcpBlock(raw, toolID string) (string, bool) {
	if text, ok := util.BlockText(raw, codexMcpSection(toolID)); ok {
		return text, true
	}
	if toolID == "context-mode" {
		return util.BlockText(raw, "mcp_servers.context-mode")
	}
	return "", false
}

func codexMcpPresent(toolID string) bool {
	raw, ok := util.ReadFileSafe(util.CodexPathsResolved().Config)
	if !ok {
		return false
	}
	_, has := codexMcpBlock(raw, toolID)
	return has
}

func codexMcpHas(toolID string, command []string) bool {
	raw, ok := util.ReadFileSafe(util.CodexPathsResolved().Config)
	if !ok || len(command) == 0 {
		return false
	}
	text, has := codexMcpBlock(raw, toolID)
	if !has {
		return false
	}
	cmd, args := parseCodexMcpBlock(text)
	return cmd == command[0] && argsEq(toAnySlice(args), command[1:])
}

// codexMcpRawOwned: every present block for toolID in raw is a tokless run-mcp shape.
func codexMcpRawOwned(raw, toolID string) bool {
	sections := []string{codexMcpSection(toolID)}
	if toolID == "context-mode" {
		sections = append(sections, "mcp_servers.context-mode")
	}
	for _, sec := range sections {
		text, ok := util.BlockText(raw, sec)
		if !ok {
			continue
		}
		cmd, args := parseCodexMcpBlock(text)
		if !mcpRunArgv(append([]string{cmd}, args...)) {
			return false
		}
	}
	return true
}

func removeCodexMcpBlocks(raw, toolID string) string {
	next := util.RemoveBlock(raw, codexMcpSection(toolID))
	if toolID == "context-mode" {
		next = util.RemoveBlock(next, "mcp_servers.context-mode")
	}
	return next
}

// parseCodexMcpBlock extracts the command and args fields from a TOML block.
func parseCodexMcpBlock(text string) (string, []string) {
	var command string
	var args []string
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		key, value, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = stripCodexTomlComment(strings.TrimSpace(value))
		switch key {
		case "command":
			if s, err := strconv.Unquote(value); err == nil {
				command = s
			}
		case "args":
			if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
				_ = json.Unmarshal([]byte(value), &args)
			}
		}
	}
	return command, args
}

// stripCodexTomlComment drops a trailing # comment, respecting quoted strings.
func stripCodexTomlComment(value string) string {
	inBasic, inLiteral, escaped := false, false, false
	for i := 0; i < len(value); i++ {
		c := value[i]
		if inBasic {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inBasic = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inBasic = true
		case '\'':
			inLiteral = true
		case '#':
			return strings.TrimRight(value[:i], " \t")
		}
	}
	return value
}

// --- opencode ---

func openCodeMcpConfig() *util.OrderedMap {
	raw, ok := util.ReadFileSafe(util.OpenCodePathsResolved().Config)
	if !ok {
		return nil
	}
	return util.TryParseJsonc(raw)
}

func openCodeMcpConfigV2() *util.OrderedMap {
	raw, ok := util.ReadFileSafe(util.OpenCodePathsV2().Config)
	if !ok {
		return nil
	}
	return util.TryParseJsonc(raw)
}

// --- grok ---

// grokMcpBounded reports whether the tool uses tokless's bounded MCP spawn.
func grokMcpBounded(toolID string) bool {
	switch toolID {
	case "codegraph":
		return GrokMcpHas("codegraph")
	case "context-mode":
		return GrokContextModeMcpHas()
	case "projectmem":
		return GrokProjectmemMcpHas()
	}
	return false
}

// grokMcpPresent reports whether the tool has an enabled MCP block, regardless of shape.
func grokMcpPresent(toolID string) bool {
	raw, ok := util.ReadFileSafe(grokConfigFile())
	if !ok {
		return false
	}
	_, _, enabled, ok := grokMcpFields(raw, toolID)
	return ok && enabled && !grokMcpDisabled(raw, toolID)
}

// --- adapter instances ---

var claudeMcpAdapter = agentMcpAdapter{
	id: "claude",
	owned: func(toolID string) bool {
		servers, ok := claudeMcpServers()
		return ok && mcpEntryOwnedIn(servers, toolID)
	},
	configure: func(req core.McpRequest) core.McpReply {
		changed, file := ConfigureClaudeMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveClaudeMcp(req.ToolID), File: util.ClaudeCodePaths().GlobalJSON}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return claudeMcpPresent(req.ToolID)
		}
		return claudeMcpHas(req.ToolID, req.Command)
	},
}

var opencodeMcpAdapter = agentMcpAdapter{
	id: "opencode",
	owned: func(toolID string) bool {
		return openCodeMcpOwned(openCodeMcpConfig(), toolID)
	},
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureOpenCodeMcpV1Safe(req.ToolID)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveOpenCodeMcp(req.ToolID), File: util.OpenCodePathsResolved().Config}
	},
	has: func(req core.McpRequest) bool {
		cfg := openCodeMcpConfig()
		if cfg == nil {
			return false
		}
		if req.AnyShape {
			return OpenCodeMcpHas(cfg, req.ToolID)
		}
		return OpenCodeMcpMatches(cfg, req.ToolID, req.Command)
	},
}

var opencode2McpAdapter = agentMcpAdapter{
	id: "opencode2",
	owned: func(toolID string) bool {
		return openCodeMcpOwned(openCodeMcpConfigV2(), toolID)
	},
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureOpenCodeMcpV2Safe(req.ToolID)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveOpenCodeMcpV2(req.ToolID), File: util.OpenCodePathsV2().Config}
	},
	has: func(req core.McpRequest) bool {
		cfg := openCodeMcpConfigV2()
		if cfg == nil {
			return false
		}
		if req.AnyShape {
			return OpenCodeMcpHas(cfg, req.ToolID)
		}
		return OpenCodeMcpMatches(cfg, req.ToolID, req.Command)
	},
}

var codexMcpAdapter = agentMcpAdapter{
	id:    "codex",
	owned: codexMcpOwned,
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureCodexMcpSafe(req.ToolID)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		p := util.CodexPathsResolved()
		raw, ok := util.ReadFileSafe(p.Config)
		if !ok {
			return core.McpReply{File: p.Config}
		}
		if codexMcpPresent(req.ToolID) && !codexMcpRawOwned(raw, req.ToolID) {
			return core.McpReply{File: p.Config, Err: fmt.Errorf("mcp %s: foreign entry present; refusing to remove", req.ToolID)}
		}
		next := removeCodexMcpBlocks(raw, req.ToolID)
		if next == raw {
			return core.McpReply{File: p.Config}
		}
		err := util.WriteFile(p.Config, next)
		return core.McpReply{Changed: err == nil, File: p.Config, Err: err}
	},
	has: func(req core.McpRequest) bool {
		raw, ok := util.ReadFileSafe(util.CodexPathsResolved().Config)
		if ok && !req.AnyShape && req.ToolID == "context-mode" && strings.Contains(raw, "[mcp_servers.context-mode]") {
			return false
		}
		if req.AnyShape {
			return codexMcpPresent(req.ToolID)
		}
		return codexMcpHas(req.ToolID, req.Command)
	},
}

var cursorMcpAdapter = agentMcpAdapter{
	id:    "cursor",
	owned: cursorMcpOwned,
	configure: func(req core.McpRequest) core.McpReply {
		hadMcp := CursorMcpHasAny(req.ToolID)
		hadOwned := cursorMcpOwned(req.ToolID)
		changed, file := ConfigureCursorMcp(req.ToolID)
		if ConfigureCursorMcpPermissionsWithAdoption(req.ToolID, hadMcp) {
			changed = true
		} else if !hadOwned {
			RemoveCursorMcp(req.ToolID)
		}
		return core.McpReply{Changed: changed, File: file}
	},
	remove: func(req core.McpRequest) core.McpReply {
		hadMcp := CursorMcpHasAny(req.ToolID)
		removed := RemoveCursorMcp(req.ToolID)
		if RemoveCursorMcpPermissionsWithAdoption(req.ToolID, hadMcp) {
			removed = true
		}
		return core.McpReply{Changed: removed, File: CursorMcpConfigPath()}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return CursorMcpHasAny(req.ToolID)
		}
		return CursorMcpHas(req.ToolID) && HasCursorMcpPermissions(req.ToolID)
	},
}

var antigravityMcpAdapter = agentMcpAdapter{
	id: "antigravity",
	owned: func(toolID string) bool {
		servers, ok := antigravityMcpServers()
		return ok && mcpEntryOwnedIn(servers, toolID)
	},
	configure: func(req core.McpRequest) core.McpReply {
		changed, file := ConfigureAntigravityMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file}
	},
	remove: func(req core.McpRequest) core.McpReply {
		had := AntigravityMcpHas(req.ToolID)
		err := RemoveAntigravityMcp(req.ToolID)
		return core.McpReply{Changed: had && err == nil, Err: err}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return AntigravityMcpHas(req.ToolID)
		}
		return AntigravityMcpBounded(req.ToolID)
	},
}

var copilotMcpAdapter = agentMcpAdapter{
	id:    "copilot",
	owned: copilotMcpOwned,
	configure: func(req core.McpRequest) core.McpReply {
		if req.Ide {
			changed, file, err := ConfigureCopilotIdeMcpSafe(req.ToolID)
			return core.McpReply{Changed: changed, File: file, Err: err}
		}
		cliChanged, file, cliErr := ConfigureCopilotMcpSafe(req.ToolID)
		ideChanged, ideFile, ideErr := ConfigureCopilotIdeMcpSafe(req.ToolID)
		if file == "" {
			file = ideFile
		}
		return core.McpReply{Changed: cliChanged || ideChanged, File: file, Err: errors.Join(cliErr, ideErr)}
	},
	remove: func(req core.McpRequest) core.McpReply {
		if req.Ide {
			_, err := RemoveCopilotIdeMcpSafe(req.ToolID)
			return core.McpReply{Changed: err == nil, Err: err}
		}
		cliRemoved, cliErr := RemoveCopilotMcpSafe(req.ToolID)
		ideRemoved, ideErr := RemoveCopilotIdeMcpSafe(req.ToolID)
		return core.McpReply{Changed: cliRemoved || ideRemoved, Err: errors.Join(cliErr, ideErr)}
	},
	has: func(req core.McpRequest) bool {
		if req.Ide {
			return CopilotIdeMcpHas(req.ToolID)
		}
		if req.AnyShape {
			return CopilotMcpHas(req.ToolID) && CopilotIdeMcpHas(req.ToolID)
		}
		return CopilotMcpBounded(req.ToolID, false) && CopilotMcpBounded(req.ToolID, true)
	},
}

var droidMcpAdapter = agentMcpAdapter{
	id:    "droid",
	owned: jsonMcpOwned(droidMcpFile, "mcpServers"),
	configure: func(req core.McpRequest) core.McpReply {
		changed, file := ConfigureDroidMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveDroidMcp(req.ToolID), File: droidMcpFile()}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return DroidMcpHas(req.ToolID)
		}
		return DroidMcpBounded(req.ToolID)
	},
}

var grokMcpAdapter = agentMcpAdapter{
	id:    "grok",
	owned: grokMcpOwned,
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureGrokMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		changed, err := RemoveGrokMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: grokConfigFile(), Err: err}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return grokMcpPresent(req.ToolID)
		}
		return grokMcpBounded(req.ToolID)
	},
}

var piMcpAdapter = agentMcpAdapter{
	id:    "pi",
	owned: jsonMcpOwned(piMcpFile, "mcpServers"),
	configure: func(req core.McpRequest) core.McpReply {
		if !PiRemoveMcpAdapter() {
			return core.McpReply{File: piMcpFile(), Err: errors.New("failed to remove pi-mcp-adapter")}
		}
		changed, file := ConfigurePiMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemovePiMcp(req.ToolID), File: piMcpFile()}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return PiMcpHas(req.ToolID)
		}
		return PiMcpBounded(req.ToolID)
	},
}

var ompMcpAdapter = agentMcpAdapter{
	id:    "omp",
	owned: jsonMcpOwned(ompMcpFile, "mcpServers"),
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureOmpMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveOmpMcp(req.ToolID), File: ompMcpFile()}
	},
	has: func(req core.McpRequest) bool {
		return OmpMcpHas(req.ToolID)
	},
}

var kiloMcpAdapter = agentMcpAdapter{
	id:    "kilo",
	owned: jsonMcpOwned(func() string { return util.KiloPathsResolved().Config }, "mcp"),
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureKiloMcpSafe(req.ToolID, req.Command)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveKiloMcp(req.ToolID), File: util.KiloPathsResolved().Config}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return KiloMcpConfigured(req.ToolID)
		}
		return KiloMcpMatches(req.ToolID, req.Command)
	},
}

var clineMcpAdapter = agentMcpAdapter{
	id:    "cline",
	owned: jsonMcpOwned(func() string { return util.ClinePathsResolved().McpConfig }, "mcpServers"),
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureClineMcpSafe(req.ToolID, req.Command)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		return core.McpReply{Changed: RemoveClineMcp(req.ToolID), File: util.ClinePathsResolved().McpConfig}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			return ClineMcpConfigured(req.ToolID)
		}
		return ClineMcpMatches(req.ToolID, req.Command)
	},
}

var ampMcpAdapter = agentMcpAdapter{
	id:    "amp",
	owned: ampMcpOwned,
	configure: func(req core.McpRequest) core.McpReply {
		changed, file, err := ConfigureAmpMcp(req.ToolID)
		return core.McpReply{Changed: changed, File: file, Err: err}
	},
	remove: func(req core.McpRequest) core.McpReply {
		changed, err := removeAmpMcpSafe(req.ToolID)
		return core.McpReply{Changed: changed, File: util.AmpPathsResolved().Config, Err: err}
	},
	has: func(req core.McpRequest) bool {
		if req.AnyShape {
			raw, _ := util.ReadFileSafe(util.AmpPathsResolved().Config)
			cfg := util.TryParseJsonc(raw)
			if cfg == nil {
				return false
			}
			m, ok := mapChild(cfg, "amp.mcpServers")
			if !ok {
				return false
			}
			_, ok = m.Get(req.ToolID)
			return ok
		}
		return ampMcpHas(req.ToolID, req.Command)
	},
}

var kimiMcpAdapter = jsonMcpAdapter("kimi", func() string { return util.KimiPathsResolved().McpConfig }, "mcpServers")
var zcodeMcpAdapter = jsonMcpAdapter("zcode", func() string { return util.ZcodePathsResolved().McpConfig }, "mcp.servers")
var dshMcpAdapterValue = dshMcpAdapter()

// agentMcpAdapters maps every agent ID to its MCP adapter, independent of
// registry state so tool dispatch works before agents.Register runs.
var agentMcpAdapters = map[string]core.McpAdapter{
	"amp":         ampMcpAdapter,
	"kimi":        kimiMcpAdapter,
	"dsh":         dshMcpAdapterValue,
	"zcode":       zcodeMcpAdapter,
	"claude":      claudeMcpAdapter,
	"opencode":    opencodeMcpAdapter,
	"opencode2":   opencode2McpAdapter,
	"codex":       codexMcpAdapter,
	"cursor":      cursorMcpAdapter,
	"antigravity": antigravityMcpAdapter,
	"copilot":     copilotMcpAdapter,
	"droid":       droidMcpAdapter,
	"grok":        grokMcpAdapter,
	"pi":          piMcpAdapter,
	"omp":         ompMcpAdapter,
	"kilo":        kiloMcpAdapter,
	"cline":       clineMcpAdapter,
}

// McpAdapterFor returns the MCP adapter for an agent ID, or nil when unknown.
func McpAdapterFor(id string) core.McpAdapter { return agentMcpAdapters[id] }

// McpOwned reports whether agentID holds a tokless-owned toolID MCP entry. Foreign entries never match.
func McpOwned(agentID, toolID string) bool {
	a, ok := agentMcpAdapters[agentID].(agentMcpAdapter)
	return ok && a.owned != nil && a.owned(toolID)
}

func init() {
	amp.Mcp = ampMcpAdapter
	kimi.Mcp = kimiMcpAdapter
	dsh.Mcp = dshMcpAdapterValue
	zcode.Mcp = zcodeMcpAdapter
	claude.Mcp = claudeMcpAdapter
	opencode.Mcp = opencodeMcpAdapter
	opencode2.Mcp = opencode2McpAdapter
	codex.Mcp = codexMcpAdapter
	cursor.Mcp = cursorMcpAdapter
	antigravity.Mcp = antigravityMcpAdapter
	copilot.Mcp = copilotMcpAdapter
	droid.Mcp = droidMcpAdapter
	grok.Mcp = grokMcpAdapter
	pi.Mcp = piMcpAdapter
	omp.Mcp = ompMcpAdapter
	kilo.Mcp = kiloMcpAdapter
	cline.Mcp = clineMcpAdapter
}
