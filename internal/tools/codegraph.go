package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// How long a caller waits for a build. A slower build keeps running.
var codegraphIndexTimeout = 60 * time.Second

func codegraphEnsureInstalled(opts core.RunOpts) (bool, error) {
	if isTest() {
		return true, nil
	}
	opts.Reportf("checking", 0.1)
	if util.ResolveCodegraphBin() != "" && !opts.Upgrade {
		opts.Reportf("already installed", 1)
		return true, nil
	}
	if opts.DryRun {
		util.L.Sub("[dry-run] would install @colbymchenry/codegraph globally")
		return true, nil
	}
	opts.Reportf("npm install -g", 0.4)
	_, ok, _ := util.NpmGlobalInstall("@colbymchenry/codegraph", "latest")
	ok = ok && util.ResolveCodegraphBin() != ""
	if ok {
		opts.Reportf("ready", 1)
	}
	return ok, nil
}

var (
	realInstallOnce  sync.Once
	realInstallRes   bool
	codegraphIndexMu sync.Mutex
)

// codegraphRealInstall runs `codegraph install --target <agent>` per call.
// codegraphUpstreamInstall is a seam over codegraphRealInstall for tests.
var codegraphUpstreamInstall = codegraphRealInstall

func codegraphRealInstall(opts core.RunOpts, agent string) bool {
	if opts.DryRun {
		util.L.Sub("[dry-run] would run: codegraph install --yes")
		return true
	}
	bin := util.ResolveCodegraphBin()
	if bin == "" {
		return false
	}
	helpCtx, helpCancel := context.WithTimeout(context.Background(), 30*time.Second)
	helpCmd, helpArgs := codegraphRunCommand(bin, "install", "--help")
	help := util.Run(helpCmd, helpArgs, util.RunOptions{Capture: true, Ctx: helpCtx})
	helpCancel()
	hasYes := strings.Contains(help.Stdout, "--yes") || strings.Contains(help.Stderr, "--yes")
	hasTarget := strings.Contains(help.Stdout, "--target") || strings.Contains(help.Stderr, "--target")
	args := []string{"install"}
	if hasYes {
		args = append(args, "--yes")
	}
	if hasTarget {
		target := agent
		if target == "antigravity" {
			target = "gemini"
		}
		if target == "" {
			target = "all"
		}
		args = append(args, "--target", target)
	}
	instCtx, instCancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer instCancel()
	instCmd, instArgs := codegraphRunCommand(bin, args...)
	return util.Run(instCmd, instArgs, util.RunOptions{Capture: true, Ctx: instCtx}).Code == 0
}

// codegraphUserConfigs reads the user configs codegraph's installer may rewrite for agent.
func codegraphUserConfigs(agent string) map[string]string {
	var paths []string
	switch agent {
	case "claude":
		paths = []string{util.ClaudeCodePaths().Settings}
	case "opencode":
		paths = []string{util.OpenCodePathsResolved().Config}
	}
	texts := make(map[string]string, len(paths))
	for _, p := range paths {
		texts[p], _ = util.ReadFileSafe(p)
	}
	return texts
}

// codegraphKeepUserConfigs puts back the user keys and comments codegraph's installer dropped.
func codegraphKeepUserConfigs(before map[string]string) {
	for path, text := range before {
		if err := codegraphKeepUserConfig(path, text); err != nil {
			util.L.Err("keep " + path + ": " + err.Error())
		}
	}
}

// codegraphKeepUserConfig restores one config the installer rewrote. If the file
// still has every user key and item, the installer's file is applied as is. If
// not, and before is not strict JSON, the user's values and items are kept, codegraph's
// own hooks are replaced by the installer's, and the comments stay.
func codegraphKeepUserConfig(path, before string) error {
	now, ok := util.ReadFileSafe(path)
	if !ok || now == before || strings.TrimSpace(before) == "" {
		return nil
	}
	old, err := util.ParseJsonc(before)
	if err != nil {
		return err
	}
	cur, err := util.ParseJsonc(now)
	if err != nil {
		return err
	}
	user := codegraphStrip(old).(*util.OrderedMap)
	if !json.Valid([]byte(before)) && codegraphLost(user, cur) {
		cur = codegraphMergeMaps(user, cur)
	}
	out, err := util.EditJSONC(before, cur)
	if err != nil {
		return err
	}
	return util.WriteFile(path, out)
}

// codegraphStrip returns v without codegraph's own hooks. A group left with no hooks is dropped.
func codegraphStrip(v any) any {
	switch t := v.(type) {
	case *util.OrderedMap:
		res := util.NewOrderedMap()
		for _, k := range t.Keys() {
			cv, _ := t.Get(k)
			res.Set(k, codegraphStrip(cv))
		}
		return res
	case []any:
		out := []any{}
		for _, item := range t {
			if codegraphOwnedHook(item) || codegraphOwnedGroup(item) {
				continue
			}
			out = append(out, codegraphStrip(item))
		}
		return out
	}
	return v
}

// codegraphOwnedHook reports whether v is a hook whose command is codegraph.
func codegraphOwnedHook(v any) bool {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	cmd, _ := m.Get("command")
	s, _ := cmd.(string)
	f := strings.Fields(s)
	return len(f) > 0 && strings.TrimSuffix(filepath.Base(f[0]), filepath.Ext(f[0])) == "codegraph"
}

// codegraphOwnedGroup reports whether v is a group whose hooks are all codegraph's.
func codegraphOwnedGroup(v any) bool {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	hooks, _ := m.Get("hooks")
	arr, _ := hooks.([]any)
	return len(arr) > 0 && !slices.ContainsFunc(arr, func(h any) bool { return !codegraphOwnedHook(h) })
}

// codegraphLost reports whether cur drops a key, or an array item, that old has.
func codegraphLost(old, cur any) bool {
	switch o := old.(type) {
	case *util.OrderedMap:
		c, ok := cur.(*util.OrderedMap)
		if !ok {
			return true
		}
		for _, k := range o.Keys() {
			ov, _ := o.Get(k)
			cv, ok := c.Get(k)
			if !ok || codegraphLost(ov, cv) {
				return true
			}
		}
	case []any:
		c, ok := cur.([]any)
		if !ok {
			return true
		}
		for _, item := range o {
			i := slices.IndexFunc(c, func(x any) bool { return codegraphSameItem(item, x) })
			if i < 0 || codegraphLost(item, c[i]) {
				return true
			}
		}
	}
	return false
}

// codegraphMergeTrees returns old with what cur adds. Old scalars win.
func codegraphMergeTrees(old, cur any) any {
	switch o := old.(type) {
	case *util.OrderedMap:
		if c, ok := cur.(*util.OrderedMap); ok {
			return codegraphMergeMaps(o, c)
		}
	case []any:
		if c, ok := cur.([]any); ok {
			return codegraphMergeArrays(o, c)
		}
	}
	return old
}

func codegraphMergeMaps(old, cur *util.OrderedMap) *util.OrderedMap {
	res := util.NewOrderedMap()
	for _, k := range old.Keys() {
		ov, _ := old.Get(k)
		if cv, ok := cur.Get(k); ok {
			if _, arr := cv.([]any); arr && k == "command" {
				ov = cv // a command array is one value: upstream wins, no stale words
			} else {
				ov = codegraphMergeTrees(ov, cv)
			}
		}
		res.Set(k, ov)
	}
	for _, k := range cur.Keys() {
		if _, ok := old.Get(k); !ok {
			cv, _ := cur.Get(k)
			res.Set(k, cv)
		}
	}
	return res
}

// codegraphMergeArrays adds cur's items that old lacks. An item with the same
// matcher or command merges into old's item, so a hook is never listed twice.
func codegraphMergeArrays(old, cur []any) []any {
	out := append([]any{}, old...)
	for _, c := range cur {
		if i := slices.IndexFunc(out, func(o any) bool { return codegraphSameItem(o, c) }); i >= 0 {
			out[i] = codegraphMergeTrees(out[i], c)
			continue
		}
		out = append(out, c)
	}
	return out
}

// codegraphSameItem reports whether two array items are one entry: same matcher,
// same command, or equal JSON.
func codegraphSameItem(a, b any) bool {
	am, aOK := a.(*util.OrderedMap)
	bm, bOK := b.(*util.OrderedMap)
	if aOK && bOK {
		for _, k := range []string{"matcher", "command"} {
			av, ok1 := am.Get(k)
			bv, ok2 := bm.Get(k)
			if ok1 && ok2 {
				return util.JSONEqual(av, bv)
			}
		}
	}
	return util.JSONEqual(a, b)
}

// codegraphConfigureMcp writes the MCP entry tokless-side.
func codegraphConfigureMcp(agent string) bool {
	return mcpConfigure(agent, "codegraph")
}

func codegraphVerify(agent string) bool {
	if !mcpHas(agent, "codegraph", false) {
		return false
	}
	return codegraphVerifyExtras(agent)
}

// codegraphVerifyExtras checks index hooks and owners beyond the MCP entry.
func codegraphVerifyExtras(agent string) bool {
	switch agent {
	case "antigravity":
		// Verify must be pure; CleanupDeadIdeHooks runs on Wire/Unwire.
		return agents.HasAntigravityCodegraphIndexHook() && HasOwner("antigravity", "codegraph")
	case "copilot":
		return agents.HasCopilotCodegraphIndexHook() && agents.HasCopilotIdeCodegraphIndexHook() && HasOwner("copilot", "codegraph")
	case "droid":
		return agents.HasDroidCodegraphIndexHook() && HasOwner("droid", "codegraph")
	case "pi":
		return piCodegraphIndexExtensionPresent() && HasOwner("pi", "codegraph")
	case "omp":
		return HasOwner("omp", "codegraph")
	case "grok":
		return HasOwner("grok", "codegraph")
	case "kilo":
		return kiloHasOwner("codegraph")
	case "cline":
		return HasOwner("cline", "codegraph")
	case "cursor":
		return agents.HasCursorCodegraphIndexHookCanonical() && agents.HasCursorMcpPermissions("codegraph")
	}
	// Other agents: the MCP entry gate in codegraphVerify is the whole check.
	return true
}

func codegraphIndexProject(dir string, opts core.RunOpts) (bool, error) {
	return runCodegraphIndex(dir, opts, true)
}

// HasCodegraphIndex reports whether CodeGraph has an initialized project database.
func HasCodegraphIndex(dir string) bool {
	return codegraphIndexExists(dir)
}

var (
	codegraphStatusTimeout       = 10 * time.Second
	codegraphManualStatusTimeout = 5 * time.Minute
)

type codegraphStatusState int

const (
	codegraphStatusFailed codegraphStatusState = iota
	codegraphStatusOK
	codegraphStatusTimedOut
)

type codegraphStatus struct {
	Initialized bool `json:"initialized"`
	Index       struct {
		State              string `json:"state"`
		PendingRefs        int    `json:"pendingRefs"`
		ReindexRecommended bool   `json:"reindexRecommended"`
	} `json:"index"`
}

func readCodegraphStatus(dir string, timeout time.Duration) (codegraphStatus, codegraphStatusState) {
	command, args, ok := resolveCodegraphCommand("status", "--json")
	if !ok {
		return codegraphStatus{}, codegraphStatusFailed
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result := util.Run(command, args, util.RunOptions{
		Cwd:     dir,
		Capture: true,
		Ctx:     ctx,
		Env:     []string{"CODEGRAPH_DIR="},
	})
	if ctx.Err() == context.DeadlineExceeded {
		return codegraphStatus{}, codegraphStatusTimedOut
	}
	if result.Code != 0 {
		return codegraphStatus{}, codegraphStatusFailed
	}
	var status codegraphStatus
	if json.Unmarshal([]byte(result.Stdout), &status) != nil {
		return codegraphStatus{}, codegraphStatusFailed
	}
	return status, codegraphStatusOK
}

func codegraphIndexCheck(dir string, timeout time.Duration) (codegraphStatus, codegraphStatusState, bool) {
	if !codegraphIndexExists(dir) {
		return codegraphStatus{}, codegraphStatusFailed, false
	}
	status, state := readCodegraphStatus(dir, timeout)
	if state != codegraphStatusOK {
		return codegraphStatus{}, state, false
	}
	healthy := status.Initialized && !status.Index.ReindexRecommended && status.Index.State == "complete" && status.Index.PendingRefs == 0
	return status, state, healthy
}

// CodegraphIndexHealthy reports if CodeGraph can open and use its index.
func CodegraphIndexHealthy(dir string) bool {
	_, _, healthy := codegraphIndexCheck(dir, codegraphStatusTimeout)
	return healthy
}

// RunCodegraphIndex initializes missing or rebuilds unusable CodeGraph indexes.
func RunCodegraphIndex(dir string, opts core.RunOpts) (bool, error) {
	return runCodegraphIndex(dir, opts, false)
}

func runCodegraphIndex(dir string, opts core.RunOpts, wait bool) (bool, error) {
	codegraphIndexMu.Lock()
	defer codegraphIndexMu.Unlock()
	if isTest() {
		_ = os.MkdirAll(filepath.Join(dir, codegraphIndexDir(dir)), 0o755)
		return true, nil
	}
	if _, _, ok := resolveCodegraphCommand(); !ok {
		return false, fmt.Errorf("codegraph executable not found")
	}
	if opts.DryRun {
		util.L.Sub("[dry-run] would run codegraph in " + dir)
		return true, nil
	}
	if wait {
		for codegraphBuildRunning(dir) {
			time.Sleep(200 * time.Millisecond)
		}
	} else if codegraphBuildRunning(dir) {
		return false, errCodegraphBuilding
	}
	timeout := codegraphStatusTimeout
	if wait {
		timeout = codegraphManualStatusTimeout
	}
	status, state, healthy := codegraphIndexCheck(dir, timeout)
	if state == codegraphStatusTimedOut {
		return false, errCodegraphStatusPending
	}
	if healthy {
		cleanupCodegraphBuild(dir)
		return true, nil
	}
	if codegraphIndexExists(dir) && !(state == codegraphStatusOK && !status.Initialized) {
		ok, err := rebuildCodegraphIndex(dir, opts, wait)
		if !ok && !CodegraphBuildPending(err) && CodegraphIndexHealthy(dir) {
			return true, nil
		}
		return ok, err
	}
	ok, err := initializeCodegraphIndex(dir, wait)
	if !ok && !CodegraphBuildPending(err) && CodegraphIndexHealthy(dir) {
		return true, nil
	}
	return ok, err
}

func rebuildCodegraphIndex(dir string, opts core.RunOpts, wait bool) (bool, error) {
	if isTest() {
		_ = os.MkdirAll(filepath.Join(dir, codegraphIndexDir(dir)), 0o755)
		return true, nil
	}
	if _, _, ok := resolveCodegraphCommand(); !ok {
		return false, fmt.Errorf("codegraph executable not found")
	}
	if opts.DryRun {
		util.L.Sub("[dry-run] would rebuild codegraph in " + dir)
		return true, nil
	}
	return codegraphBuild(dir, "rebuild", wait, "index", "--quiet")
}

// EnsureCodegraphIndex makes CodeGraph ready before an MCP client can call it.
func EnsureCodegraphIndex(dir string, opts core.RunOpts) (bool, error) {
	return RunCodegraphIndex(dir, opts)
}

func initializeCodegraphIndex(dir string, wait bool) (bool, error) {
	return codegraphBuild(dir, "init", wait, "init")
}

// resolveCodegraphCommand returns the installed binary or the package-local
// npx fallback used by MCP configuration when no global binary is on PATH.
func resolveCodegraphCommand(args ...string) (string, []string, bool) {
	if bin := util.ResolveCodegraphBin(); bin != "" {
		command, commandArgs := codegraphRunCommand(bin, args...)
		return command, commandArgs, true
	}
	npx := util.Which("npx")
	if npx == "" {
		return "", nil, false
	}
	command, commandArgs := codegraphRunCommand(npx, append([]string{"--no-install", "@colbymchenry/codegraph"}, args...)...)
	return command, commandArgs, true
}

func codegraphRunCommand(bin string, args ...string) (string, []string) {
	if util.IsWin {
		ext := strings.ToLower(filepath.Ext(bin))
		if ext == ".cmd" || ext == ".bat" {
			return "cmd", append([]string{"/c", bin}, args...)
		}
	}
	return util.BunScriptCommand(bin, args)
}

func codegraphFailure(stderr string) string {
	if stderr = clip(stderr); stderr != "" {
		return ": " + stderr
	}
	return ""
}

// Pi auto-indexes once at session start without delaying the session.
var piCodegraphIndexTs = `import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
const TOKLESS = %s

export default function (pi: ExtensionAPI) {
  pi.on("session_start", () => {
    void pi.exec(TOKLESS, ["index", "--auto"], { timeout: 60_000 }).catch(() => {})
  })
}
`

func piCodegraphIndexPath() string {
	return filepath.Join(agents.PiAgentDirResolved(), "extensions", "codegraph-index.ts")
}

func writePiCodegraphIndexExtension() {
	exe := util.ToklessPersistedAbs()
	if exe == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(piCodegraphIndexPath()), 0o755)
	_ = util.WriteFile(piCodegraphIndexPath(), piCodegraphIndexSource(exe))
}

func piCodegraphIndexSource(tokless string) string {
	encoded, _ := json.Marshal(tokless)
	return fmt.Sprintf(piCodegraphIndexTs, encoded)
}

func piCodegraphIndexExtensionPresent() bool {
	exe := util.ToklessPersistedAbs()
	raw, ok := util.ReadFileSafe(piCodegraphIndexPath())
	return exe != "" && ok && raw == piCodegraphIndexSource(exe)
}

func codegraphWire(agent string) core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if agent == "kilo" {
			if opts.DryRun {
				return true, nil
			}
			spawn := util.WrapAutoIndex("kilo", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
			if _, _, err := agents.ConfigureKiloMcpSafe("codegraph", append([]string{spawn.Command}, spawn.Args...)); err != nil {
				return false, err
			}
			kiloWriteOwner("codegraph")
			return codegraphVerify("kilo"), nil
		}
		if agent == "cline" {
			if opts.DryRun {
				return true, nil
			}
			spawn := util.WrapAutoIndex("cline", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
			if _, _, err := agents.ConfigureClineMcpSafe("codegraph", append([]string{spawn.Command}, spawn.Args...)); err != nil {
				return false, err
			}
			WriteOwner("cline", "codegraph")
			return codegraphVerify("cline"), nil
		}
		if opts.DryRun {
			if agent == "antigravity" {
				antigravityDryRunMcp("codegraph")
			}
			return codegraphRealInstall(opts, agent), nil
		}
		if isTest() {
			if agent == "copilot" {
				return codegraphWireCopilot(opts)
			}
			if !codegraphConfigureMcp(agent) {
				return false, nil
			}
			WriteOwner(agent, "codegraph")
			if agent == "grok" && !HasOwner(agent, "codegraph") {
				_, _ = agents.RemoveGrokMcp("codegraph")
				return false, nil
			}
			if agent == "antigravity" {
				agents.InstallAntigravityCodegraphIndexHook()
				agents.CleanupDeadIdeHooks()
			}
			if agent == "copilot" {
				agents.InstallCopilotCodegraphIndexHook()
				agents.InstallCopilotIdeCodegraphIndexHook()
				agents.ConfigureCopilotIdeMcp("codegraph")
			}
			if agent == "droid" {
				agents.InstallDroidCodegraphIndexHook()
			}
			return codegraphVerify(agent), nil
		}
		if agent == "opencode2" {
			if !codegraphConfigureMcp(agent) {
				return false, nil
			}
			WriteOwner(agent, "codegraph")
			return codegraphVerify(agent), nil
		}
		if agent == "copilot" {
			return codegraphWireCopilot(opts)
		}
		if agent == "omp" {
			if !codegraphConfigureMcp(agent) {
				return false, nil
			}
			writeCodegraphBlock(agent)
			return codegraphVerify(agent), nil
		}
		if util.BunOnlyUnix() {
			// Upstream writes a bare `codegraph` entry and hook; their node shebang cannot start without node.
			util.L.Debug("no Node.js: writing the run-mcp entry instead of codegraph's own installer")
			if agent == "claude" || agent == "codex" {
				removeCodegraphPromptHook(agent)
			}
		} else {
			before := codegraphUserConfigs(agent)
			ran := codegraphUpstreamInstall(opts, agent)
			codegraphKeepUserConfigs(before)
			if !ran {
				util.L.Debug("codegraph's own installer failed; writing MCP entry directly")
			}
		}
		if agent == "grok" {
			if !codegraphConfigureMcp(agent) {
				return false, nil
			}
		} else {
			codegraphConfigureMcp(agent)
		}
		writeCodegraphBlock(agent)
		if agent == "grok" && !HasOwner(agent, "codegraph") {
			_, _ = agents.RemoveGrokMcp("codegraph")
			return false, nil
		}
		unwireAutoIndex(agent)
		if agent == "antigravity" {
			agents.InstallAntigravityCodegraphIndexHook()
			agents.CleanupDeadIdeHooks()
		}
		if agent == "copilot" {
			agents.InstallCopilotCodegraphIndexHook()
			agents.InstallCopilotIdeCodegraphIndexHook()
			agents.ConfigureCopilotIdeMcp("codegraph")
			agents.SyncCopilotIdeInstructions()
		}
		if agent == "droid" {
			agents.InstallDroidCodegraphIndexHook()
		}
		return codegraphVerify(agent), nil
	}
}

func codegraphWireCopilot(opts core.RunOpts) (bool, error) {
	err := withCopilotTransaction(func() error {
		if !isTest() && !util.BunOnlyUnix() && !codegraphUpstreamInstall(opts, "copilot") {
			util.L.Debug("codegraph's own installer failed; writing MCP entry directly")
		}
		if _, _, err := agents.ConfigureCopilotMcpSafe("codegraph"); err != nil {
			return err
		}
		if err := agents.InstallCopilotCodegraphIndexHookSafe(); err != nil {
			return err
		}
		if err := agents.InstallCopilotIdeCodegraphIndexHookSafe(); err != nil {
			return err
		}
		if _, _, err := agents.ConfigureCopilotIdeMcpSafe("codegraph"); err != nil {
			return err
		}
		if !WriteOwner("copilot", "codegraph") && !HasOwner("copilot", "codegraph") {
			return fmt.Errorf("failed to write Copilot codegraph owner")
		}
		if err := agents.SyncCopilotIdeInstructionsSafe(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return codegraphVerify("copilot"), nil
}

// writeCodegraphBlock writes the unified TOKLESS block with codegraph as one
// of its owners.
func writeCodegraphBlock(agent string) bool {
	return WriteOwner(agent, "codegraph")
}

func unwireMcpOwner(agent, tool string) core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		mcpRemove(agent, tool)
		RemoveOwner(agent, tool)
		return true, nil
	}
}

func unwireAutoIndex(agent string) {
	switch agent {
	case "claude":
		unwireClaudeAutoIndex()
	case "codex":
		unwireCodexAutoIndex()
	case "opencode":
		unwireOpencodeAutoIndex()
	case "opencode2":
		unwireOpencodeV2AutoIndex()
	case "antigravity":
		unwireGeminiAutoIndex()
	case "copilot":
	case "droid":
	}
}

var codegraph = &core.ToolManifest{
	ID:           "codegraph",
	Label:        "CodeGraph",
	Description:  "MCP server that lets agents query a code knowledge graph instead of reading raw files.",
	Homepage:     "https://github.com/colbymchenry/codegraph",
	InstallHint:  "npm i -g @colbymchenry/codegraph",
	Channel:      core.ChannelNpm,
	Install:      codegraphEnsureInstalled,
	IndexProject: codegraphIndexProject,
	IndexReady:   func() bool { return isTest() || util.ResolveCodegraphBin() != "" },
	Usable:       func() bool { return util.ResolveCodegraphBin() != "" },
	WireFor: map[string]core.AgentFn{
		"claude":    codegraphWire("claude"),
		"opencode":  codegraphWire("opencode"),
		"opencode2": codegraphWire("opencode2"),
		"codex":     codegraphWire("codex"),
		"cursor": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				return true, nil
			}
			hadMcp := agents.CursorMcpHasAny("codegraph")
			hadOwned := agents.McpOwned("cursor", "codegraph")
			hadHook := agents.HasCursorCodegraphIndexHook()
			if changed, _ := agents.ConfigureCursorMcp("codegraph"); !changed && !agents.CursorMcpHas("codegraph") {
				return false, nil
			}
			if !agents.ConfigureCursorMcpPermissionsWithAdoption("codegraph", hadMcp || hadHook) {
				if !hadOwned {
					agents.RemoveCursorMcp("codegraph")
				}
				return false, nil
			}
			if !agents.InstallCursorCodegraphIndexHook() {
				return false, nil
			}
			return agents.CursorMcpHas("codegraph") && agents.HasCursorMcpPermissions("codegraph") && agents.HasCursorCodegraphIndexHook(), nil
		},
		"antigravity": codegraphWire("antigravity"),
		"copilot":     codegraphWire("copilot"),
		"droid":       codegraphWire("droid"),
		"grok":        codegraphWire("grok"),
		"pi": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				util.L.Sub("[dry-run] would: purge legacy pi-codegraph pkgs and pi-mcp-adapter, mcp.json + codegraph-index.ts")
				return true, nil
			}
			agents.PiPurgeCodegraphPackages()
			if !agents.PiRemoveMcpAdapter() {
				return false, nil
			}
			codegraphConfigureMcp("pi")
			writePiCodegraphIndexExtension()
			WriteOwner("pi", "codegraph")
			return codegraphVerify("pi"), nil
		},
		"omp":   codegraphWire("omp"),
		"kilo":  codegraphWire("kilo"),
		"cline": codegraphWire("cline"),
		"amp":   codegraphWire("amp"), "kimi": codegraphWire("kimi"), "cmd": codegraphWire("cmd"), "dsh": codegraphWire("dsh"), "zcode": codegraphWire("zcode"),
	},
	UnwireFor: map[string]core.AgentFn{
		"claude": func(core.RunOpts) (bool, error) {
			agents.RemoveClaudeMcp("codegraph")
			unwireAutoIndex("claude")
			removeCodegraphPromptHook("claude")
			RemoveOwner("claude", "codegraph")
			return true, nil
		},
		"opencode": func(core.RunOpts) (bool, error) {
			agents.RemoveOpenCodeMcp("codegraph")
			unwireAutoIndex("opencode")
			RemoveOwner("opencode", "codegraph")
			return true, nil
		},
		"opencode2": func(core.RunOpts) (bool, error) {
			agents.RemoveOpenCodeMcpV2("codegraph")
			RemoveOwner("opencode2", "codegraph")
			return true, nil
		},
		"codex": func(core.RunOpts) (bool, error) {
			cx := util.CodexPathsResolved()
			raw, ok := util.ReadFileSafe(cx.Config)
			if ok {
				next := util.RemoveBlock(raw, "mcp_servers.codegraph")
				if next != raw {
					_ = util.WriteFile(cx.Config, next)
				}
			}
			unwireAutoIndex("codex")
			removeCodegraphPromptHook("codex")
			RemoveOwner("codex", "codegraph")
			return true, nil
		},
		"cursor": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				return true, nil
			}
			hadMcp := agents.CursorMcpHasAny("codegraph")
			hadHook := agents.HasCursorCodegraphIndexHook()
			if !agents.RemoveCursorMcp("codegraph") || !agents.RemoveCursorCodegraphIndexHook() || !agents.RemoveCursorMcpPermissionsWithAdoption("codegraph", hadMcp || hadHook) {
				return false, nil
			}
			RemoveOwner("cursor", "codegraph")
			return true, nil
		},
		"antigravity": func(core.RunOpts) (bool, error) {
			if err := agents.RemoveAntigravityMcp("codegraph"); err != nil {
				return false, err
			}
			agents.RemoveAntigravityCodegraphIndexHook()
			unwireAutoIndex("antigravity")
			agents.CleanupDeadIdeHooks()
			agents.RemoveAntigravityCodegraphToolDefs()
			RemoveOwner("antigravity", "codegraph")
			return true, nil
		},
		"copilot": func(core.RunOpts) (bool, error) {
			err := withCopilotTransaction(func() error {
				if _, err := agents.RemoveCopilotMcpSafe("codegraph"); err != nil {
					return err
				}
				if err := agents.RemoveCopilotCodegraphIndexHookSafe(); err != nil {
					return err
				}
				if _, err := agents.RemoveCopilotIdeMcpSafe("codegraph"); err != nil {
					return err
				}
				if err := agents.RemoveCopilotIdeCodegraphIndexHookSafe(); err != nil {
					return err
				}
				unwireAutoIndex("copilot")
				if err := RemoveOwnerSafe("copilot", "codegraph"); err != nil {
					return err
				}
				if err := agents.SyncCopilotIdeInstructionsSafe(); err != nil {
					return err
				}
				return nil
			})
			return err == nil, err
		},
		"droid": func(core.RunOpts) (bool, error) {
			agents.RemoveDroidMcp("codegraph")
			agents.RemoveDroidCodegraphIndexHook()
			RemoveOwner("droid", "codegraph")
			return true, nil
		},
		"grok": func(core.RunOpts) (bool, error) {
			if _, err := agents.RemoveGrokMcp("codegraph"); err != nil {
				return false, err
			}
			RemoveOwner("grok", "codegraph")
			return true, nil
		},
		"pi": func(core.RunOpts) (bool, error) {
			agents.RemovePiMcp("codegraph")
			_ = os.Remove(piCodegraphIndexPath())
			RemoveOwner("pi", "codegraph")
			return true, nil
		},
		"omp": func(core.RunOpts) (bool, error) {
			if !agents.RemoveOmpMcp("codegraph") {
				return false, nil
			}
			RemoveOwner("omp", "codegraph")
			return true, nil
		},
		"kilo": func(core.RunOpts) (bool, error) {
			if !agents.RemoveKiloMcp("codegraph") {
				return false, nil
			}
			kiloRemoveOwner("codegraph")
			return true, nil
		},
		"cline": func(core.RunOpts) (bool, error) {
			if !agents.RemoveClineMcp("codegraph") {
				return false, nil
			}
			RemoveOwner("cline", "codegraph")
			return true, nil
		},
		"amp": unwireMcpOwner("amp", "codegraph"), "kimi": unwireMcpOwner("kimi", "codegraph"), "cmd": unwireMcpOwner("cmd", "codegraph"), "dsh": unwireMcpOwner("dsh", "codegraph"), "zcode": unwireMcpOwner("zcode", "codegraph"),
	},
	VerifyFor: map[string]core.VerifyFn{
		"claude":      func() *bool { return core.BoolPtr(codegraphVerify("claude")) },
		"opencode":    func() *bool { return core.BoolPtr(codegraphVerify("opencode")) },
		"opencode2":   func() *bool { return core.BoolPtr(codegraphVerify("opencode2")) },
		"codex":       func() *bool { return core.BoolPtr(codegraphVerify("codex")) },
		"cursor":      func() *bool { return core.BoolPtr(codegraphVerify("cursor")) },
		"antigravity": func() *bool { return core.BoolPtr(codegraphVerify("antigravity")) },
		"copilot":     func() *bool { return core.BoolPtr(codegraphVerify("copilot")) },
		"droid":       func() *bool { return core.BoolPtr(codegraphVerify("droid")) },
		"grok":        func() *bool { return core.BoolPtr(codegraphVerify("grok")) },
		"pi":          func() *bool { return core.BoolPtr(codegraphVerify("pi")) },
		"omp":         func() *bool { return core.BoolPtr(codegraphVerify("omp")) },
		"kilo":        func() *bool { return core.BoolPtr(codegraphVerify("kilo")) },
		"cline":       func() *bool { return core.BoolPtr(codegraphVerify("cline")) },
		"amp":         func() *bool { return core.BoolPtr(codegraphVerify("amp")) }, "kimi": func() *bool { return core.BoolPtr(codegraphVerify("kimi")) }, "cmd": func() *bool { return core.BoolPtr(codegraphVerify("cmd")) }, "dsh": func() *bool { return core.BoolPtr(codegraphVerify("dsh")) }, "zcode": func() *bool { return core.BoolPtr(codegraphVerify("zcode")) },
	},
	OwnedFor: mcpOwnedFor("codegraph"),
	WiredAnyFor: map[string]core.VerifyFn{
		"claude":    func() *bool { return core.BoolPtr(mcpHas("claude", "codegraph", true)) },
		"opencode":  func() *bool { return core.BoolPtr(mcpHas("opencode", "codegraph", true)) },
		"opencode2": func() *bool { return core.BoolPtr(mcpHas("opencode2", "codegraph", true)) },
		"codex":     func() *bool { return core.BoolPtr(mcpHas("codex", "codegraph", true)) }, "cursor": func() *bool { return core.BoolPtr(mcpHas("cursor", "codegraph", true)) }, "antigravity": func() *bool { return core.BoolPtr(mcpHas("antigravity", "codegraph", true)) }, "copilot": func() *bool { return core.BoolPtr(mcpHas("copilot", "codegraph", true)) }, "droid": func() *bool { return core.BoolPtr(mcpHas("droid", "codegraph", true)) }, "grok": func() *bool { return core.BoolPtr(mcpHas("grok", "codegraph", true)) }, "pi": func() *bool { return core.BoolPtr(mcpHas("pi", "codegraph", true)) }, "omp": func() *bool { return core.BoolPtr(mcpHas("omp", "codegraph", true)) }, "kilo": func() *bool { return core.BoolPtr(mcpHas("kilo", "codegraph", true)) }, "cline": func() *bool { return core.BoolPtr(mcpHas("cline", "codegraph", true)) },
		"amp": func() *bool { return core.BoolPtr(mcpHas("amp", "codegraph", true)) }, "kimi": func() *bool { return core.BoolPtr(mcpHas("kimi", "codegraph", true)) }, "cmd": func() *bool { return core.BoolPtr(mcpHas("cmd", "codegraph", true)) }, "dsh": func() *bool { return core.BoolPtr(mcpHas("dsh", "codegraph", true)) }, "zcode": func() *bool { return core.BoolPtr(mcpHas("zcode", "codegraph", true)) },
	},
}
