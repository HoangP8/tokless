package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/HoangP8/tokless/internal/core"
	headroompkg "github.com/HoangP8/tokless/internal/headroom"
	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

func RunMcp(argv []string) int {
	agent := ""
	workspace := ""
	contextMode := false
	ctxAgent := ""
	tool := ""
	for len(argv) > 0 {
		switch argv[0] {
		case "--agent", "--workspace", "--tool", util.CtxAgentFlag:
			if len(argv) < 2 || argv[1] == "" || strings.HasPrefix(argv[1], "--") {
				return 1
			}
			switch argv[0] {
			case "--agent":
				agent = argv[1]
			case "--workspace":
				workspace = argv[1]
			case "--tool":
				tool = argv[1]
			case util.CtxAgentFlag:
				ctxAgent = argv[1]
			}
			argv = argv[2:]
		case "--context-mode":
			contextMode = true
			argv = argv[1:]
		default:
			goto command
		}
	}

command:
	if contextMode && tool == "" {
		tool = "context-mode"
	}
	if tool == "headroom" {
		return 2
	}
	if len(argv) == 0 {
		return 1
	}
	util.EnsureProcessPath()
	if contextMode {
		argv = resolveContextModeArgv(argv, agent, ctxAgent, workspace)
	}
	if !contextMode && strings.Contains(argv[0], string(filepath.Separator)) {
		util.PrependProcessPath(filepath.Dir(argv[0]))
	}
	codegraphPath := codegraphMcpCommand(argv)
	if codegraphPath != "" && isCodegraphCommand(argv[0]) && !strings.Contains(argv[0], string(filepath.Separator)) && !util.CodegraphBinaryHealthy(argv[0]) {
		if p := util.ResolveCodegraphBin(); p != "" {
			argv[0] = p
		}
	}
	var background []func()
	if codegraphPath != "" {
		if root := codegraphWorkspace(workspace); root != "" {
			background = append(background, func() {
				if ok, err := tools.EnsureCodegraphIndex(root, core.RunOpts{}); err != nil {
					util.L.Err("CodeGraph index: " + err.Error())
				} else if !ok {
					util.L.Err("CodeGraph index: not ready")
				}
			})
		}
		argv = injectCodegraphPath(argv, workspace)
	}
	var projectmemEnv []string
	pmRoot := ""
	if tool == "projectmem" {
		if util.Which("pjm-mcp") == "" {
			util.L.Err("projectmem: pjm-mcp not found; install with: uv tool install projectmem")
			return 1
		}
		if root := projectmemRoot(workspace); root != "" {
			pmRoot = root
			background = append(background, func() {
				if err := tools.EnsureProjectmemProject(root); err != nil {
					util.L.Err("projectmem init: " + err.Error())
				}
				tools.RefreshProjectmemRuleFiles(root)
			})
			projectmemEnv = []string{"PROJECTMEM_ROOT=" + root}
			defer tools.RefreshProjectmemRuleFiles(root)

		}
	}
	// Kill the active MCP server tree on interrupt/termination so no orphan
	// child keeps serving after the client exits.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	defer func() {
		signal.Stop(sigCh)
		close(done)
	}()
	go func() {
		select {
		case sig := <-sigCh:
			mcpSpawnMu.Lock()
			mcpSignalSeen = true
			c := activeMcpChild.Load()
			mcpSpawnMu.Unlock()
			if c != nil {
				util.KillProcessTree(c)
			}
			var refresh func()
			if pmRoot != "" {
				refresh = func() { tools.RefreshProjectmemRuleFiles(pmRoot) }
			}
			os.Exit(projectmemSignalExit(sig, refresh))
		case <-done:
		}
	}()
	path, err := exec.LookPath(argv[0])
	if err != nil {
		util.L.Err("mcp spawn: executable not found: " + argv[0])
		return 1
	}
	startProxy := ensureProxyUp
	background = append(background, func() {
		if err := ensureProxyForAgent(agent, startProxy); err != nil {
			util.L.Err("headroom proxy: " + err.Error())
		}
	})
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "PROJECTMEM_ROOT=") {
			env = append(env, e)
		}
	}
	env = append(env, projectmemEnv...)
	var afterStart func()
	if len(background) > 0 {
		afterStart = func() {
			go func() {
				for _, f := range background {
					f()
				}
			}()
		}
	}
	return runMcpProxyAfterStart(agent, path, argv, env, tool, afterStart)
}

// Test seam.
var resolveContextMode = util.ResolveContextMode

// contextModeProbeMajor runs the full configured command (cmd /c, npx, ...) with --version.
var contextModeProbeMajor = func(argv []string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := append(append([]string{}, argv[1:]...), "--version")
	r := util.Run(argv[0], args, util.RunOptions{Capture: true, Ctx: ctx})
	if r.Code != 0 {
		return 0
	}
	if m := regexp.MustCompile(`(\d+)\.\d+\.\d+`).FindStringSubmatch(r.Stdout); m != nil {
		return util.VersionMajor(m[1])
	}
	return 0
}

// contextModeServerArgs builds the upstream `server` args. ctxAgent comes from
// --ctx-agent; entries written before it existed fall back to the run-mcp agent.
// vscode needs a real workspace folder, else the server runs as gemini (spawn dir).
func contextModeServerArgs(agent, ctxAgent, workspace string) []string {
	id := ctxAgent
	if !slices.Contains(util.ContextModeAgentIDs, id) {
		id = contextModeAgentID(agent)
	}
	if workspace == "${workspaceFolder}" {
		workspace = ""
	}
	if id == "vscode" {
		if workspace == "" {
			id = "gemini"
		} else {
			return []string{"server", "--agent", id, "--workspace-folder", workspace}
		}
	}
	return []string{"server", "--agent", id}
}

// configuredContextModeArgv is the fallback: 2.x prints help on stdio without "server".
func configuredContextModeArgv(argv []string, agent, ctxAgent, workspace string) []string {
	if len(argv) == 0 || contextModeProbeMajor(argv) < 2 {
		return argv
	}
	if !contains(argv, "server") {
		argv = append(argv, "server")
	}
	if !contains(argv, "--agent") {
		argv = append(argv, contextModeServerArgs(agent, ctxAgent, workspace)[1:]...)
	}
	return argv
}

// Unknown ids map to gemini (project from the spawn dir); an empty agent under
// CLAUDE_PROJECT_DIR becomes claude-code instead.
func contextModeAgentID(agent string) string {
	if agent == "" && os.Getenv("CLAUDE_PROJECT_DIR") != "" {
		return "claude-code"
	}
	return util.ContextModeAgentFor(agent)
}

func resolveContextModeArgv(argv []string, agent, ctxAgent, workspace string) []string {
	rt, err := resolveContextMode()
	if err != nil || rt.Node == "" || rt.CLI == "" {
		if err != nil {
			util.L.Err("context-mode: " + err.Error() + "; using configured command")
		}
		return configuredContextModeArgv(argv, agent, ctxAgent, workspace)
	}
	if rt.Degraded {
		util.L.Err("context-mode: needs Node >= " + rt.MinNode + "; only ctx_doctor available")
	}
	util.EnsureNodeOnPath(rt.Node)
	out := []string{rt.Node, rt.CLI}
	if rt.Major2 {
		out = append(out, contextModeServerArgs(agent, ctxAgent, workspace)...)
	}
	return out
}

// projectmemRoot returns the project to pin, or "" so pjm-mcp >= 0.3 serves every project.
func projectmemRoot(workspace string) string {
	if root := codegraphWorkspace(workspace); root != "" {
		return root
	}
	if workspace == "" || workspace == "${workspaceFolder}" || isHomeOrAncestor(workspace) {
		return ""
	}
	if fi, err := os.Stat(workspace); err != nil || !fi.IsDir() {
		return ""
	}
	return workspace
}

// ensureProxyForAgent silently starts the headroom daemon when an MCP server is
// being booted for an agent tokless wires to the proxy.
var ensureProxyUp = headroompkg.EnsureProxyUp

func ensureProxyForAgent(agent string, start func() error) error {
	if agent == "" || proxyInstructions(agent) != nil {
		return nil
	}
	for _, id := range ProxyAgentIDs() {
		if agent == id {
			return start()
		}
	}
	return nil
}

func codegraphWorkspace(workspace string) string {
	if workspace == "${workspaceFolder}" {
		workspace = ""
	}
	if workspace == "" {
		var err error
		workspace, err = os.Getwd()
		if err != nil {
			return ""
		}
	}
	root := findProjectDir(workspace)
	if !looksLikeProject(root) {
		return ""
	}
	return root
}

// codegraphMcpCommand returns CodeGraph executable for direct and cmd /c forms.
func codegraphMcpCommand(argv []string) string {
	if len(argv) > 0 && isCodegraphCommand(argv[0]) {
		return argv[0]
	}
	if isCodegraphNpxCommand(argv) {
		return argv[0]
	}
	if len(argv) < 3 {
		return ""
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(argv[0], "\\", "/")))
	if (base == "cmd" || base == "cmd.exe") && strings.EqualFold(argv[1], "/c") && (isCodegraphCommand(argv[2]) || isCodegraphNpxCommand(argv[2:])) {
		return argv[2]
	}
	return ""
}

func isCodegraphNpxCommand(argv []string) bool {
	if len(argv) < 3 {
		return false
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(argv[0], "\\", "/")))
	return (base == "npx" || base == "npx.cmd" || base == "npx.exe") && argv[1] == "--no-install" && argv[2] == "@colbymchenry/codegraph"
}

// injectCodegraphPath pins the CodeGraph project root with --path when the MCP
// transport's cwd is not the project.
func injectCodegraphPath(argv []string, workspace ...string) []string {
	for _, a := range argv {
		if a == "--path" || strings.HasPrefix(a, "--path=") || a == "-p" || strings.HasPrefix(a, "-p/") {
			return argv
		}
	}
	dir := ""
	if len(workspace) > 0 {
		dir = workspace[0]
	}
	if dir == "${workspaceFolder}" {
		dir = ""
	}
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return argv
		}
	}
	dir = findProjectDir(dir)
	if !looksLikeProject(dir) {
		return argv
	}
	out := make([]string, 0, len(argv)+2)
	out = append(out, argv...)
	return append(out, "--path", dir)
}

func isCodegraphCommand(p string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(p, "\\", "/")))
	return base == "codegraph" || base == "codegraph.cmd" || base == "codegraph.exe" || base == "codegraph.bat"
}

// RunProjectmemHook prints session-start project state in each agent's hook format.
func RunProjectmemHook(format string) int {
	input, _ := io.ReadAll(os.Stdin)
	text := tools.ProjectmemSessionText(resolveHookProjectDirFromInput(input))
	if text == "" {
		return 0
	}
	switch format {
	case "claude":
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": "SessionStart", "additionalContext": text,
		}})
		fmt.Println(string(out))
	case "agy":
		out, _ := json.Marshal(map[string]any{"injectSteps": []any{map[string]any{
			"systemMessage": map[string]any{"systemMessage": text},
		}}})
		fmt.Println(string(out))
	case "flat":
		out, _ := json.Marshal(map[string]any{"additionalContext": text})
		fmt.Println(string(out))
	default:
		fmt.Println(text)
	}
	return 0
}

// projectmemSignalExit refreshes projectmem rule files on termination
// and returns the exit code the process must report: the conventional
// 128+signal (130 for SIGINT, 143 for SIGTERM), never 0. Reporting a
// signal termination as success hid shutdowns from supervisors and
// skipped the proxied server's own exit-code propagation.
func projectmemSignalExit(sig os.Signal, refresh func()) int {
	if refresh != nil {
		refresh()
	}
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 1
}
