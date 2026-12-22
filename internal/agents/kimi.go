package agents

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// kimi is the Kimi Code harness. Its provider config is TOML; see kimi_byok.go
// for the BYOK gateway wiring.
var kimi = &core.AgentManifest{
	ID:        "kimi",
	Label:     "Kimi Code",
	Homepage:  "https://github.com/MoonshotAI/kimi-code",
	CLIBin:    "kimi",
	ConfigDir: func() string { return util.KimiPathsResolved().Dir },
	Detect: func() core.Detection {
		known := append(util.ExpectedBinDirs(), filepath.Join(util.KimiPathsResolved().Dir, "bin"))
		return detectAgent("kimi", util.KimiPathsResolved().Dir, known, nil)
	},
}

// ownedJSONMcpAdapter is the kimi/zcode MCP adapter. Ownership is decided by
// the full entry shape plus the exact run-mcp command tokless writes for the
// tool (mirroring cline/kilo), never by the command basename alone: a user
// entry that merely invokes some binary named tokless with other arguments,
// for another tool, or for another agent is foreign and is neither
// overwritten nor removed. Entries carrying keys tokless does not write
// (non-empty env, url, cwd, ...) are likewise foreign. Policy is strict
// refusal: configure and remove return an error and leave the user's entry
// untouched, so user additions are never silently dropped or overwritten.
func ownedJSONMcpAdapter(agentID string, pathFn func() string, nested string) agentMcpAdapter {
	return agentMcpAdapter{id: agentID,
		owned: func(toolID string) bool {
			cfg := loadMcpJson(pathFn())
			servers, ok := nestedChild(cfg, nested, false)
			if !ok {
				return false
			}
			v, has := servers.Get(toolID)
			return has && ownedMcpEntry(agentID, toolID, v)
		},
		configure: func(req core.McpRequest) core.McpReply {
			path := pathFn()
			if !ownedMcpExpectedCommand(agentID, req.ToolID, req.Command) {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: unrecognized Tokless MCP command; refusing to adopt or overwrite entry", req.ToolID)}
			}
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
			if current, exists := servers.Get(req.ToolID); exists && !ownedMcpEntry(agentID, req.ToolID, current) && !upstreamCodegraphEntry(req.ToolID, current) {
				return core.McpReply{File: path, Err: fmt.Errorf("mcp %s: foreign entry present; refusing to overwrite", req.ToolID)}
			}
			entry := util.NewOrderedMap()
			entry.Set("command", req.Command[0])
			entry.Set("args", req.Command[1:])
			entry.Set("type", "stdio")
			entry.Set("enable", true)
			servers.Set(req.ToolID, entry)
			err := util.WriteJSONC(path, raw, cfg)
			return core.McpReply{Changed: err == nil, File: path, Err: err}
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
			if !ownedMcpEntry(agentID, req.ToolID, current) {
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
			if !ok || len(req.Command) == 0 {
				return false
			}
			cmd, _ := m.Get("command")
			args, _ := m.Get("args")
			typ, _ := m.Get("type")
			return cmd == req.Command[0] && argsEq(args, req.Command[1:]) && (typ == "stdio" || typ == nil)
		},
	}
}

// ownedMcpExpectedCommand reports whether command is a tokless run-mcp spawn
// for toolID on agentID, in any of the server shapes McpCommand produces.
func ownedMcpExpectedCommand(agentID, toolID string, command []string) bool {
	if len(command) < 2 || !util.IsToklessBinary(command[0]) || command[1] != "run-mcp" {
		return false
	}
	switch toolID {
	case "context-mode":
		_, target, ok := util.SplitContextModeArgs(command[1:])
		return ok && kiloContextServer(target)
	case "codegraph":
		return len(command) >= 7 && command[2] == "--agent" && command[3] == agentID && kiloCodegraphServer(command[4:])
	case "projectmem":
		return len(command) >= 5 && command[2] == "--tool" && command[3] == "projectmem" && ownedProjectmemServer(command[4:])
	default:
		return false
	}
}

// ownedProjectmemServer accepts the pjm-mcp spawn and its Windows cmd shim,
// the two shapes WrapBoundedTool produces for projectmem.
func ownedProjectmemServer(command []string) bool {
	return kiloProjectmemServer(command) || kiloCmdShimServer(command, "pjm-mcp")
}

// ownedMcpEntry reports whether v is exactly a tokless-written entry for
// toolID: only the keys tokless or the harness writes, a stdio/local type,
// boolean enable flags, and an expected run-mcp command.
func ownedMcpEntry(agentID, toolID string, v any) bool {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	for _, key := range m.Keys() {
		switch key {
		case "command", "args", "type", "enable", "enabled":
		case "env":
			env, _ := m.Get(key)
			em, ok := env.(*util.OrderedMap)
			if !ok || em.Len() != 0 {
				return false
			}
		default:
			return false
		}
	}
	if typ, exists := m.Get("type"); exists && typ != "stdio" && typ != "local" {
		return false
	}
	for _, key := range []string{"enable", "enabled"} {
		if flag, exists := m.Get(key); exists {
			if _, ok := flag.(bool); !ok {
				return false
			}
		}
	}
	command, ok := ownedMcpEntryCommand(m)
	return ok && ownedMcpExpectedCommand(agentID, toolID, command)
}

// ownedMcpEntryCommand flattens an entry's command/args into one argv. The
// written shape is a string command plus args; an array command (full argv,
// args appended) is accepted for entries other tokless surfaces produced.
func ownedMcpEntryCommand(m *util.OrderedMap) ([]string, bool) {
	rawCommand, exists := m.Get("command")
	if !exists {
		return nil, false
	}
	var command []string
	switch c := rawCommand.(type) {
	case string:
		if c == "" {
			return nil, false
		}
		command = []string{c}
	case []any:
		if len(c) == 0 || !allStringsNonempty(c) {
			return nil, false
		}
		for _, part := range c {
			command = append(command, part.(string))
		}
	default:
		return nil, false
	}
	if rawArgs, exists := m.Get("args"); exists {
		args, ok := rawArgs.([]any)
		if !ok || !allStringsNonempty(args) {
			return nil, false
		}
		for _, arg := range args {
			command = append(command, arg.(string))
		}
	}
	return command, true
}

// The generic JSON adapter in mcp_adapters.go decides ownership by command
// basename alone; replace kimi's registration with the shape-checked adapter
// above. All three registration slots are updated so init order cannot
// resurrect the basename-only adapter.
func init() {
	kimiMcpAdapter = ownedJSONMcpAdapter("kimi", func() string { return util.KimiPathsResolved().McpConfig }, "mcpServers")
	agentMcpAdapters["kimi"] = kimiMcpAdapter
	kimi.Mcp = kimiMcpAdapter
}
