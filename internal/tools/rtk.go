package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func rtkAssetForThisPlatform() string {
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	switch runtime.GOOS {
	case "darwin":
		return "rtk-" + arch + "-apple-darwin.tar.gz"
	case "linux":
		if runtime.GOARCH == "arm64" {
			return "rtk-aarch64-unknown-linux-gnu.tar.gz"
		}
		return "rtk-x86_64-unknown-linux-musl.tar.gz"
	case "windows":
		return "rtk-" + arch + "-pc-windows-msvc.zip"
	}
	return ""
}

func rtkEnsureInstalled(opts core.RunOpts) (bool, error) {
	if os.Getenv("TOKLESS_TEST") == "1" {
		shimDir := filepath.Join(os.TempDir(), "tokless-test-rtk")
		_ = os.MkdirAll(shimDir, 0o755)
		shimPath := filepath.Join(shimDir, "rtk")
		_ = os.Remove(shimPath)
		if util.IsWin {
			_ = os.WriteFile(shimPath+".bat", []byte("@echo ok"), 0o755)
		} else {
			_ = os.WriteFile(shimPath, []byte("#!/bin/sh\necho ok"), 0o755)
		}
		sep := ":"
		if util.IsWin {
			sep = ";"
		}
		cur := os.Getenv("PATH")
		os.Setenv("PATH", shimDir+sep+cur)
		return true, nil
	}
	opts.Reportf("checking", 0.1)
	if p := util.ResolveRtkBin(); p != "" && !opts.Upgrade {
		opts.Reportf("already installed", 1)
		return true, nil
	}
	if opts.DryRun {
		if opts.Upgrade {
			util.L.Sub("[dry-run] would re-download latest rtk binary")
		} else {
			util.L.Sub("[dry-run] would download prebuilt rtk binary")
		}
		return true, nil
	}
	if asset := rtkAssetForThisPlatform(); asset != "" && rtkInstallPrebuilt(asset, opts) {
		opts.Reportf("ready", 1)
		return true, nil
	}
	if !util.IsWin && util.Which("curl") != "" && util.Which("sh") != "" {
		r := util.Run("sh", []string{"-c", "curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/master/install.sh | sh"}, util.RunOptions{})
		if r.Code == 0 {
			return true, nil
		}
	}
	if util.Which("cargo") == "" {
		util.InstallCargo()
	}
	if util.Which("cargo") != "" {
		r := util.Run("cargo", []string{"install", "--git", "https://github.com/rtk-ai/rtk"}, util.RunOptions{})
		if r.Code == 0 {
			return true, nil
		}
	}
	util.L.Err("Cannot install rtk on this platform. See https://github.com/rtk-ai/rtk for manual install.")
	return false, nil
}

// rtkReleaseBase is the rtk release download prefix (test seam).
var rtkReleaseBase = "https://github.com/rtk-ai/rtk/releases/latest/download/"

func rtkInstallPrebuilt(asset string, opts core.RunOpts) bool {
	url := rtkReleaseBase + asset
	dest := filepath.Join(util.Home(), ".local", "bin")
	_ = os.MkdirAll(dest, 0o755)
	opts.Reportf("downloading binary", 0.3)
	util.L.Sub("downloading " + asset + "…")
	opts.Reportf("extracting", 0.8)
	// rtk publishes a checksums.txt alongside every release (its own
	// install.sh refuses to install without it). Verify the archive
	// against it and swap the binary into place from a staging directory
	// instead of extracting over the live bin directory; a mismatch, a
	// missing sum, or a failed extraction leaves an existing rtk binary
	// untouched. This replaces the old Windows PowerShell path too, which
	// expanded the zip in place with no verification at all.
	binName := "rtk"
	if util.IsWin {
		binName = "rtk.exe"
	}
	if err := util.InstallVerifiedSingleFile(url, asset, rtkReleaseBase+"checksums.txt", dest, binName); err != nil {
		util.L.Debug("rtk verified install failed: " + err.Error())
		return false
	}
	rtkBin := filepath.Join(dest, binName)
	_ = os.Chmod(rtkBin, 0o755)
	if !util.Exists(rtkBin) {
		return false
	}
	if !util.IsWin && !util.BinaryHealthy(rtkBin) {
		util.L.Debug("rtk prebuilt binary failed --version probe; trying fallback installers")
		_ = os.Remove(rtkBin)
		return false
	}
	util.PrependProcessPath(dest)
	return true
}

const ompRtkExtension = `import { spawn } from "node:child_process"
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
const TOKLESS = %s

export default function (pi: ExtensionAPI) {
  pi.on("tool_call", async (event: any) => {
    if (event?.toolName !== "bash" || typeof event?.input?.command !== "string") return
    const payload = { tool_name: "Bash", tool_input: { command: event.input.command } }
    const stdout = await new Promise<string>((resolve) => {
      let settled = false
      const finish = (value = "") => {
        if (settled) return
        settled = true
        resolve(value)
      }
      try {
        const child = spawn(TOKLESS, ["rtk-hook", "omp"], { stdio: ["pipe", "pipe", "ignore"], windowsHide: true, timeout: 10000 })
        let output = ""
        child.stdout.setEncoding("utf8")
        child.stdout.on("data", (chunk) => { output += chunk })
        child.once("error", () => finish())
        child.stdin.once("error", () => finish())
        child.once("close", (code) => finish(code === 0 ? output : ""))
        child.stdin.end(JSON.stringify(payload))
      } catch {
        finish()
      }
    })
    if (!stdout) return
    let rewritten
    try {
      rewritten = JSON.parse(stdout)?.hookSpecificOutput?.updatedInput?.command
    } catch {
      return
    }
    if (typeof rewritten !== "string") return
    event.input.command = rewritten
  })
}
`

func ompRtkExtensionPath() string {
	return filepath.Join(agents.OmpAgentDirResolved(), "extensions", "tokless-rtk.ts")
}

// RTKLocationFor returns the mechanism file checked by RTK's verifier.
func RTKLocationFor(agentID string) (path, label string) {
	switch agentID {
	case "amp":
		return ampRtkPluginPath(), "plugin tokless-rtk.ts"
	case "zcode":
		return util.ZcodePathsResolved().Config, "PreToolUse hook"
	case "dsh":
		return agents.DshRtkPatchFile(), "cordis patch tokless-rtk"
	case "claude":
		return util.ClaudeCodePaths().Settings, "PreToolUse hook"
	case "opencode":
		return openCodeRtkPluginPath(), "plugin tokless-rtk.ts"
	case "opencode2":
		return openCodeRtkV2PluginPath(), "plugin tokless-rtk-v2.ts"
	case "codex":
		return agents.CodexRtkHooksFile(), "PreToolUse hook"
	case "cursor":
		return agents.CursorRtkHooksFile(), "PreToolUse hook + permissions"
	case "antigravity":
		return agents.AntigravityRtkHooksFile(), "PreToolUse hook"
	case "copilot":
		return agents.CopilotRtkHooksFile(), "PreToolUse hook"
	case "droid":
		return agents.DroidRtkHooksFile(), "PreToolUse hook"
	case "pi":
		return filepath.Join(agents.PiAgentDirResolved(), "extensions", "rtk.ts"), "extension rtk.ts"
	case "omp":
		return ompRtkExtensionPath(), "extension tokless-rtk.ts"
	case "kilo":
		return kiloRtkPath(), "plugin rtk.ts"
	case "cline":
		return clineRtkHookPath(), "PreToolUse hook"
	case "grok":
		return agents.GrokRtkHookPath(), "PreToolUse hook"
	default:
		return "", ""
	}
}

func writeOmpRtkExtension() bool {
	if err := util.EnsureDir(filepath.Dir(ompRtkExtensionPath())); err != nil {
		return false
	}
	return util.WriteFile(ompRtkExtensionPath(), fmt.Sprintf(ompRtkExtension, strconv.Quote(util.ToklessPersistedAbs()))) == nil
}

func ompRtkExtensionValid() bool {
	raw, ok := util.ReadFileSafe(ompRtkExtensionPath())
	return ok && raw == fmt.Sprintf(ompRtkExtension, strconv.Quote(util.ToklessPersistedAbs()))
}

func rtkWireOmp() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install OMP tool_call RTK extension")
			return true, nil
		}
		if !writeOmpRtkExtension() {
			return false, nil
		}
		return ompRtkExtensionValid(), nil
	}
}

const kiloRtkMarker = "tokless-kilo-rtk-v1"

const kiloRtkPlugin = `import type { Plugin } from "@kilocode/plugin"

// tokless-kilo-rtk-v1
const rtk = RTK_PATH_PLACEHOLDER
const server: Plugin = async ({ $ }) => ({
  "tool.execute.before": async (input, output) => {
    const tool = String(input?.tool ?? "").toLowerCase()
    if (tool !== "bash" && tool !== "shell") return
    if (!output || typeof output.args !== "object" || output.args === null) return
    const args = output.args as Record<string, unknown>
    const command = args.command
    if (typeof command !== "string") return
    try {
      const result = await $KILO_COMMAND_TEMPLATE.quiet().nothrow()
      const rewritten = String(result.stdout).trim()
      if (rewritten && rewritten !== command) args.command = rewritten
    } catch {}
  },
})

export default server
`

func kiloRtkPath() string {
	return filepath.Join(util.KiloPathsResolved().PluginsDir, "rtk.ts")
}

func kiloLegacyRtkPath() string { return agents.KiloProjectFile("plugin", "tokless-rtk.ts") }

func kiloOldGlobalRtkPath() string {
	return filepath.Join(util.KiloPathsResolved().PluginsDir, "tokless-rtk.ts")
}

func removeKiloOldGlobalRtk() {
	path := kiloOldGlobalRtkPath()
	if raw, ok := util.ReadFileSafe(path); ok && strings.Contains(raw, kiloRtkMarker) {
		_ = os.Remove(path)
	}
}

func removeKiloLegacyRtk() {
	path := kiloLegacyRtkPath()
	if raw, ok := util.ReadFileSafe(path); ok && strings.Contains(raw, kiloRtkMarker) {
		_ = os.Remove(path)
	}
}

func kiloForeignBackupPath(path string) string {
	base := path + ".foreign-backup"
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s.%d", base, i)
		}
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

// kiloRtkPluginSource: the $ template interpolations (${rtk}, ${command})
// are escaped by Bun's shell runtime, so paths/commands containing spaces
// or metacharacters are passed as single arguments. Do not add explicit
// quotes around the interpolations; Bun would treat them as literal text.
func kiloRtkPluginSource(executable string) string {
	source := strings.Replace(kiloRtkPlugin, "RTK_PATH_PLACEHOLDER", strconv.Quote(executable), 1)
	return strings.Replace(source, "KILO_COMMAND_TEMPLATE", "`"+"${rtk} rtk-rewrite -- ${command}"+"`", 1)
}

func kiloRtkWire(opts core.RunOpts) (bool, error) {
	if opts.DryRun {
		return true, nil
	}
	path := kiloRtkPath()
	if path == "" {
		return false, nil
	}
	rtk := util.ToklessPersistedAbs()
	if rtk == "" || util.ResolveRtkBin() == "" {
		return false, nil
	}
	if err := util.EnsureDir(filepath.Dir(path)); err != nil {
		return false, nil
	}
	source := kiloRtkPluginSource(rtk)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tokless-kilo-rtk-*")
	if err != nil {
		return false, nil
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(source); err != nil {
		_ = tmp.Close()
		return false, nil
	}
	if err := tmp.Chmod(0o644); err != nil || tmp.Close() != nil {
		return false, nil
	}

	backup := ""
	if raw, ok := util.ReadFileSafe(path); ok && !strings.Contains(raw, kiloRtkMarker) {
		backup = kiloForeignBackupPath(path)
		if err := os.Rename(path, backup); err != nil {
			return false, nil
		}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		if backup != "" {
			_ = os.Rename(backup, path)
		}
		return false, nil
	}
	if !kiloRtkVerify() {
		_ = os.Remove(path)
		if backup != "" {
			_ = os.Rename(backup, path)
		}
		return false, nil
	}
	removeKiloOldGlobalRtk()
	removeKiloLegacyRtk()
	return true, nil
}

func kiloRtkUnwire(core.RunOpts) (bool, error) {
	path := kiloRtkPath()
	if raw, ok := util.ReadFileSafe(path); ok && strings.Contains(raw, kiloRtkMarker) {
		_ = os.Remove(path)
		restoreClineRtkBackup(path)
	}
	removeKiloOldGlobalRtk()
	removeKiloLegacyRtk()
	return true, nil
}

func kiloRtkVerify() bool {
	path := kiloRtkPath()
	raw, ok := util.ReadFileSafe(path)
	rtk := util.ToklessPersistedAbs()
	if rtk == "" {
		return false
	}
	return ok && strings.Contains(raw, kiloRtkMarker) &&
		strings.Contains(raw, `tool.execute.before`) && strings.Contains(raw, `const rtk = `+strconv.Quote(rtk)) &&
		strings.Contains(raw, "rtk-rewrite -- ${command}")
}

// kiloRtkOwned reports whether the Kilo rtk plugin carries the tokless marker.
func kiloRtkOwned() bool {
	raw, ok := util.ReadFileSafe(kiloRtkPath())
	return ok && strings.Contains(raw, kiloRtkMarker)
}

const clineRtkMarker = "tokless-cline-rtk-v1"

func clineRtkHookPath() string {
	name := "PreToolUse"
	if util.IsWin {
		name = "PreToolUse.cjs"
	}
	return filepath.Join(util.ClinePathsResolved().HooksDir, name)
}

// clineRtkHookScript: quoted tokless abs path so the hook works with spaces in path — no fallback.
func clineRtkHookScript(exe string) string {
	if util.IsWin {
		return "#!/usr/bin/env node\n// " + clineRtkMarker + "\n" +
			"// stdio inherit streams stdin/stdout straight through — no buffering, no re-encoding.\n" +
			"const { spawnSync } = require(\"child_process\");\n" +
			"const r = spawnSync(" + strconv.Quote(exe) + ", [\"rtk-hook\", \"cline\"], { stdio: \"inherit\", windowsHide: true });\n" +
			"process.exit(typeof r.status === \"number\" ? r.status : 0);\n"
	}
	return "#!/bin/sh\n# " + clineRtkMarker + "\nexec " + util.ShQuote(exe) + " rtk-hook cline\n"
}

func clineRtkWire(opts core.RunOpts) (bool, error) {
	if opts.DryRun {
		return true, nil
	}
	exe := util.ToklessPersistedAbs()
	if exe == "" {
		util.L.Err("cannot resolve absolute tokless path for Cline hook; refusing to install a PATH-dependent hook")
		return false, nil
	}
	hookPath := clineRtkHookPath()
	if raw, ok := util.ReadFileSafe(hookPath); ok && !strings.Contains(raw, clineRtkMarker) {
		util.L.Err("Cline PreToolUse hook already exists; refusing to overwrite: " + hookPath)
		return false, nil
	}
	content := clineRtkHookScript(exe)
	if err := util.EnsureDir(util.ClinePathsResolved().HooksDir); err != nil {
		return false, nil
	}
	tmp, err := os.CreateTemp(util.ClinePathsResolved().HooksDir, ".tokless-cline-rtk-*")
	if err != nil {
		return false, nil
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return false, nil
	}
	if err := tmp.Chmod(0o755); err != nil || tmp.Close() != nil {
		return false, nil
	}

	if err := os.Rename(tmpPath, hookPath); err != nil {
		if util.IsWin {
			_ = os.Remove(hookPath)
			err = os.Rename(tmpPath, hookPath)
		}
		if err != nil {
			return false, nil
		}
	}
	if !clineRtkVerify(true) {
		_ = os.Remove(hookPath)
		return false, nil
	}
	return true, nil
}

func clineRtkUnwire(core.RunOpts) (bool, error) {
	path := clineRtkHookPath()
	raw, ok := util.ReadFileSafe(path)
	if !ok || !strings.Contains(raw, clineRtkMarker) {
		return true, nil
	}
	if err := os.Remove(path); err != nil {
		return false, nil
	}
	restoreClineRtkBackup(path)
	return true, nil
}

// restoreClineRtkBackup renames the first foreign-backup back into place.
func restoreClineRtkBackup(path string) {
	base := path + ".foreign-backup"
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s.%d", base, i)
		}
		if _, err := os.Stat(candidate); err == nil {
			_ = os.Rename(candidate, path)
			return
		} else if !os.IsNotExist(err) || i > 0 {
			return
		}
	}
}

func clineRtkVerify(canonical bool) bool {
	raw, ok := util.ReadFileSafe(clineRtkHookPath())
	if !ok || !strings.Contains(raw, clineRtkMarker) {
		return false
	}
	if canonical {
		exe := util.ToklessPersistedAbs()
		return exe != "" && raw == clineRtkHookScript(exe)
	}
	return strings.Contains(raw, "rtk-hook cline") || strings.Contains(raw, `["rtk-hook", "cline"]`)
}

// rtkWirePi: rtk init -g --agent pi.
func rtkWirePi() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install Pi tool_call RTK extension")
			return true, nil
		}
		path := filepath.Join(agents.PiAgentDirResolved(), "extensions", "rtk.ts")
		if err := util.EnsureDir(filepath.Dir(path)); err != nil {
			return false, err
		}
		exe := util.ToklessPersistedAbs()
		if exe == "" {
			return false, nil
		}
		return util.WriteFile(path, fmt.Sprintf(piRtkExtension, strconv.Quote(exe))) == nil && piRtkWired(true), nil
	}
}

const openCodeRtkPlugin = `import { spawn } from "node:child_process"

const TOKLESS_BIN = %s

export const ToklessRtkPlugin = async () => ({
  "tool.execute.before": async (input: any, output: any) => {
    if (String(input?.tool ?? "").toLowerCase() !== "bash") return
    const command = output?.args?.command
    if (typeof command !== "string") return
    const rewritten = await new Promise<string>((resolve) => {
      const child = spawn(TOKLESS_BIN, ["rtk-rewrite", "--", command], { stdio: ["ignore", "pipe", "ignore"], windowsHide: true, timeout: 10000 })
      let stdout = ""
      child.stdout.setEncoding("utf8")
      child.stdout.on("data", (chunk) => { stdout += chunk })
      child.once("error", () => resolve(""))
      child.once("close", (code) => resolve(code === 0 ? stdout.trim() : ""))
    })
    if (rewritten && rewritten !== command) output.args.command = rewritten
  },
})

export default ToklessRtkPlugin
`

// openCodeRtkV1File and openCodeRtkV2File name the per-lane OpenCode rtk plugin files.
const (
	openCodeRtkV1File = "tokless-rtk.ts"
	openCodeRtkV2File = "tokless-rtk-v2.ts"
)

// openCodeRtkPluginPath returns the rtk plugin file in the OpenCode v1 plugins dir.
func openCodeRtkPluginPath() string {
	return filepath.Join(util.OpenCodePathsResolved().PluginsDir, openCodeRtkV1File)
}

// openCodeRtkV2PluginPath returns the rtk plugin file in the OpenCode v2 plugins dir.
func openCodeRtkV2PluginPath() string {
	return filepath.Join(util.OpenCodePathsV2().PluginsDir, openCodeRtkV2File)
}

// removeStaleOpenCodeV2RtkPlugin drops the v2-shaped rtk plugin an older tokless left in the v1 dir.
func removeStaleOpenCodeV2RtkPlugin() {
	if !openCodeV2PluginsDirIsSeparate() {
		return
	}
	path := filepath.Join(util.OpenCodePathsResolved().PluginsDir, openCodeRtkV2File)
	if !toklessOwnedPluginFile(path, "TOKLESS_BIN") {
		return
	}
	_ = os.Remove(path)
}

func opencodeBinaryPresent() bool {
	if os.Getenv("TOKLESS_TEST") == "1" {
		return false
	}
	for _, bin := range []string{"opencode2", "opencode"} {
		if util.FindBinary(bin, nil) != "" {
			return true
		}
	}
	return false
}

func opencodeV2ProbeFailed() bool {
	if os.Getenv("TOKLESS_TEST") == "1" && os.Getenv("TOKLESS_TEST_OPENCODE_PROBE") != "1" {
		return false
	}
	for _, bin := range []string{"opencode2", filepath.Join(util.Home(), ".opencode2", "bin", "opencode2"), filepath.Join(util.Home(), ".local", "bin", "opencode2")} {
		path := util.FindBinary(bin, nil)
		if filepath.IsAbs(bin) {
			path = bin
		}
		if path != "" && util.Exists(path) && agents.OpenCodeMajorVersion(path) == 0 {
			return true
		}
	}
	return false
}

const openCodeRtkV2Plugin = `const TOKLESS_BIN = %s

export default { id: "tokless-rtk", async setup(ctx: any) {
  ctx.tool.hook("execute.before", async (event: any) => {
    if (String(event?.tool ?? "").toLowerCase() !== "shell") return
    const command = event?.input?.command
    if (typeof command !== "string") return
    try {
      const { spawn } = await import("node:child_process")
      const rewritten = await new Promise<string>((resolve) => {
        const child = spawn(TOKLESS_BIN, ["rtk-rewrite", "--", command], { stdio: ["ignore", "pipe", "ignore"], windowsHide: true, timeout: 10000 })
        let stdout = ""
        child.stdout.setEncoding("utf8")
        child.stdout.on("data", (chunk) => { stdout += chunk })
        child.once("error", () => resolve(""))
        child.once("close", (code) => resolve(code === 0 ? stdout.trim() : ""))
      })
      if (rewritten && rewritten !== command) event.input.command = rewritten
    } catch {}
  })
} }
`

func rtkWireClaude() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install Claude Bash PreToolUse hook")
			return true, nil
		}
		exe := util.ToklessPersistedAbs()
		if exe == "" {
			return false, nil
		}
		cp := util.ClaudeCodePaths()
		if err := util.EnsureDir(cp.Dir); err != nil {
			return false, err
		}
		cfg := util.NewOrderedMap()
		raw, ok := util.ReadFileSafe(cp.Settings)
		if ok {
			cfg = util.TryParseJsonc(raw)
			if cfg == nil {
				return false, nil
			}
		}
		hooks := getOrCreateMapT(cfg, "hooks")
		pre, _ := hooks.Get("PreToolUse")
		arr, _ := pre.([]any)
		command := claudeRtkHookCommand(exe)
		match := claudeRtkHookManaged
		if opts.Repair {
			match = claudeOwnedRtkHook
		}
		managed := false
		for _, value := range arr {
			group, ok := value.(*util.OrderedMap)
			if !ok {
				continue
			}
			hooksValue, _ := group.Get("hooks")
			hookArr, _ := hooksValue.([]any)
			for _, hookValue := range hookArr {
				hook, ok := hookValue.(*util.OrderedMap)
				if !ok {
					continue
				}
				if current, _ := hook.Get("command"); match(fmt.Sprint(current)) {
					hook.Set("command", command)
					managed = true
				}
			}
		}
		if !managed {
			group := util.NewOrderedMap()
			group.Set("matcher", "Bash")
			hook := util.NewOrderedMap()
			hook.Set("type", "command")
			hook.Set("command", command)
			group.Set("hooks", []any{hook})
			arr = append(arr, group)
			hooks.Set("PreToolUse", arr)
		}
		if err := util.WriteJSONC(cp.Settings, raw, cfg); err != nil {
			return false, err
		}
		agents.AllowClaudeBashPattern("Bash(rtk *)")
		return claudeSettingsHasRtkHook(cp.Settings, true), nil
	}
}

func rtkWireOpenCodeV2() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install OpenCode v2 RTK plugin")
			return true, nil
		}
		exe := util.ToklessPersistedAbs()
		if exe == "" {
			return false, nil
		}
		pluginPath := openCodeRtkV2PluginPath()
		if err := util.EnsureDir(filepath.Dir(pluginPath)); err != nil {
			return false, err
		}
		if err := util.WriteFile(pluginPath, fmt.Sprintf(openCodeRtkV2Plugin, strconv.Quote(exe))); err != nil {
			return false, err
		}
		return rtkOpenCodeV2PluginValid(), nil
	}
}

func rtkOpenCodeV2PluginCanonical() bool {
	exe := util.ToklessPersistedAbs()
	raw, ok := util.ReadFileSafe(openCodeRtkV2PluginPath())
	return ok && exe != "" && raw == fmt.Sprintf(openCodeRtkV2Plugin, strconv.Quote(exe))
}

func rtkUnwireOpenCodeV2(opts core.RunOpts) (bool, error) {
	if opts.DryRun {
		return true, nil
	}
	if err := os.Remove(openCodeRtkV2PluginPath()); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	RemoveOwner("opencode2", "rtk")
	return !rtkOpenCodeV2PluginValid(), nil
}

func rtkWireOpenCode() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install OpenCode tool.execute.before RTK plugin")
			return true, nil
		}
		exe := util.ToklessPersistedAbs()
		if exe == "" {
			return false, nil
		}
		if !openCodeRuntimeKnown() {
			return false, nil
		}
		pluginPath := openCodeRtkPluginPath()
		if err := util.EnsureDir(filepath.Dir(pluginPath)); err != nil {
			return false, err
		}
		if err := util.WriteFile(pluginPath, fmt.Sprintf(openCodeRtkPlugin, strconv.Quote(exe))); err != nil {
			return false, err
		}
		removeStaleOpenCodeV2RtkPlugin()
		return rtkOpenCodeV1PluginValid(), nil
	}
}

func rtkOpenCodeV1PluginValid() bool {
	raw, ok := util.ReadFileSafe(openCodeRtkPluginPath())
	return ok && strings.Contains(raw, "tool.execute.before") && strings.Contains(raw, "rtk-rewrite") && strings.Contains(raw, "TOKLESS_BIN")
}

func rtkOpenCodeV2PluginValid() bool {
	raw, ok := util.ReadFileSafe(openCodeRtkV2PluginPath())
	return ok && strings.Contains(raw, `ctx.tool.hook("execute.before"`) && strings.Contains(raw, "rtk-rewrite") && strings.Contains(raw, "TOKLESS_BIN")
}

// rtkOpenCodeV1PluginCanonical reports whether the v1 rtk plugin matches the render install writes now.
func rtkOpenCodeV1PluginCanonical() bool {
	exe := util.ToklessPersistedAbs()
	raw, ok := util.ReadFileSafe(openCodeRtkPluginPath())
	return ok && exe != "" && raw == fmt.Sprintf(openCodeRtkPlugin, strconv.Quote(exe))
}

// rtkOpenCodePluginValid reports whether the v1 lane's rtk plugin is in place.
func rtkOpenCodePluginValid() bool {
	if !openCodeRuntimeKnown() {
		return false
	}
	return rtkOpenCodeV1PluginValid()
}

// openCodeRuntimeKnown reports whether the OpenCode runtime is known.
func openCodeRuntimeKnown() bool {
	if opencodeV2ProbeFailed() {
		return false
	}
	return len(agents.OpenCodeInstalledMajors()) > 0 || !opencodeBinaryPresent()
}

const piRtkExtension = `const TOKLESS_BIN = %s

export default function (pi: any) {
  pi.on("tool_call", async (event: any) => {
    if (event?.toolName !== "bash" || typeof event?.input?.command !== "string") return
    const command = event.input.command
    try {
      const result = await pi.exec(TOKLESS_BIN, ["rtk-rewrite", "--", command], { timeout: 10000 })
      if (result.code !== 0 || typeof result.stdout !== "string") return
      const rewritten = result.stdout.trim()
      if (!rewritten || rewritten === command) return
      event.input.command = rewritten
    } catch {}
  })
}
`

// piRtkWired reports whether the Pi rtk extension is tokless-owned; canonical also needs the current render.
func piRtkWired(canonical bool) bool {
	raw, ok := util.ReadFileSafe(filepath.Join(agents.PiAgentDirResolved(), "extensions", "rtk.ts"))
	if !ok || !strings.Contains(raw, "TOKLESS_BIN") || !strings.Contains(raw, "rtk-rewrite") {
		return false
	}
	if !canonical {
		return true
	}
	exe := util.ToklessPersistedAbs()
	return exe != "" && raw == fmt.Sprintf(piRtkExtension, strconv.Quote(exe))
}

func writePiRtkExtension(path string) bool {
	exe := util.ToklessPersistedAbs()
	return exe != "" && util.WriteFile(path, fmt.Sprintf(piRtkExtension, strconv.Quote(exe))) == nil
}

// normalizePiRtkExtension removes imports from RTK's generated Pi extension.
func normalizePiRtkExtension() bool {
	path := filepath.Join(agents.PiAgentDirResolved(), "extensions", "rtk.ts")
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		return false
	}
	next := strings.ReplaceAll(raw, `import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"`+"\n", "")
	next = strings.ReplaceAll(next, `import { isToolCallEventType } from "@earendil-works/pi-coding-agent"`+"\n", "")
	next = strings.ReplaceAll(next, "pi: ExtensionAPI", "pi: any")
	next = strings.ReplaceAll(next, `if (!isToolCallEventType("bash", event)) return`, `if (event.toolName !== "bash") return`)
	next = strings.ReplaceAll(next, `      if (cmd.startsWith("rtk ")) return`+"\n", "")
	tokless := strconv.Quote(util.ToklessPersistedAbs())
	const anchor = `const result = await pi.exec("rtk", ["rewrite", cmd], {`
	const delegate = `const result = await pi.exec(TOKLESS_BIN, ["rtk-rewrite", "--", cmd], {`
	if strings.Contains(next, "TOKLESS_BIN") {
		next = regexp.MustCompile(`const TOKLESS_BIN = .*`).ReplaceAllString(next, "const TOKLESS_BIN = "+tokless)
	} else if strings.Contains(next, anchor) {
		next = strings.Replace(next, anchor,
			"const TOKLESS_BIN = "+tokless+"\n"+delegate, 1)
		next = strings.Replace(next, "\n    timeout: REWRITE_TIMEOUT_MS,", "", 1)
	} else {
		util.L.Debug("pi rtk.ts rewrite anchor not found; leaving upstream shim untouched")
		return false
	}
	if !strings.Contains(next, "rtk-rewrite") {
		return false
	}
	if next == raw {
		return true
	}
	return util.WriteFile(path, next) == nil
}

// claudeSettingsHasRtkHook reports a tokless-owned rtk hook in settings. canonical
// also requires the command install writes today; a legacy form is owned but stale.
func claudeSettingsHasRtkHook(settingsPath string, canonical bool) bool {
	want := claudeRtkHookCommand(util.ToklessPersistedAbs())
	return claudeSettingsAnyRtkHook(settingsPath, func(command string) bool {
		if canonical {
			return want != "" && command == want
		}
		return claudeRtkHookManaged(command)
	})
}

// claudeOwnedRtkHook reports a hook tokless wrote; upstream rtk hook claude does not count.
func claudeOwnedRtkHook(command string) bool {
	return util.IsToklessCommand(command, "rtk-hook", "claude")
}

func claudeSettingsHasOwnedRtkHook(settingsPath string) bool {
	return claudeSettingsAnyRtkHook(settingsPath, claudeOwnedRtkHook)
}

func claudeSettingsAnyRtkHook(settingsPath string, match func(string) bool) bool {
	raw, ok := util.ReadFileSafe(settingsPath)
	if !ok {
		return false
	}
	var s struct {
		Hooks struct {
			PreToolUse []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	data, err := cfg.MarshalJSON()
	if err != nil || json.Unmarshal(data, &s) != nil {
		return false
	}
	for _, e := range s.Hooks.PreToolUse {
		for _, h := range e.Hooks {
			if match(h.Command) {
				return true
			}
		}
	}
	return false
}

// removeClaudeRtkHookGroup surgically strips the tokless-managed PreToolUse
func removeClaudeRtkHookGroup() {
	cp := util.ClaudeCodePaths()
	raw, ok := util.ReadFileSafe(cp.Settings)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	hooksV, ok := cfg.Get("hooks")
	if !ok {
		return
	}
	hooks, ok := hooksV.(*util.OrderedMap)
	if !ok {
		return
	}
	preV, ok := hooks.Get("PreToolUse")
	if !ok {
		return
	}
	preArr, ok := preV.([]any)
	if !ok {
		return
	}
	out := make([]any, 0, len(preArr))
	changed := false
	for _, g := range preArr {
		gm, ok := g.(*util.OrderedMap)
		if !ok {
			out = append(out, g)
			continue
		}
		hooksV, ok := gm.Get("hooks")
		if !ok {
			out = append(out, g)
			continue
		}
		arr, ok := hooksV.([]any)
		if !ok {
			out = append(out, g)
			continue
		}
		kept := make([]any, 0, len(arr))
		for _, h := range arr {
			hm, ok := h.(*util.OrderedMap)
			if !ok {
				kept = append(kept, h)
				continue
			}
			c, _ := hm.Get("command")
			s, _ := c.(string)
			if claudeRtkHookManaged(s) {
				changed = true
				continue
			}
			kept = append(kept, h)
		}
		if len(kept) == 0 && len(arr) > 0 {
			continue
		}
		gm.Set("hooks", kept)
		out = append(out, gm)
	}
	if !changed {
		return
	}
	if len(out) == 0 {
		hooks.Delete("PreToolUse")
	} else {
		hooks.Set("PreToolUse", out)
	}
	if hooks.Len() == 0 {
		cfg.Delete("hooks")
	}
	_ = util.WriteJSONC(cp.Settings, raw, cfg)
}

// zcodeRtkHookManaged reports whether an entry is the managed ZCode hook.
func zcodeRtkHookManaged(hook *util.OrderedMap) bool {
	argsV, ok := hook.Get("args")
	if !ok {
		return false
	}
	arr, ok := argsV.([]any)
	if !ok || len(arr) != 2 {
		return false
	}
	a, _ := arr[0].(string)
	b, _ := arr[1].(string)
	commandV, ok := hook.Get("command")
	command, okCommand := commandV.(string)
	if !ok || !okCommand || a != "rtk-hook" || b != "zcode" {
		return false
	}
	return util.IsToklessBinary(command)
}

// zcodeWireRtk installs the managed PreToolUse hook in ZCode config.
func zcodeWireRtk() (bool, error) {
	exe := util.ToklessPersistedAbs()
	if exe == "" {
		return false, nil
	}
	p := util.ZcodePathsResolved().Config
	raw, exists := util.ReadFileSafe(p)
	cfg := util.NewOrderedMap()
	if exists {
		cfg = util.TryParseJsonc(raw)
		if cfg == nil {
			return false, nil
		}
	}
	hooks := getOrCreateMapT(cfg, "hooks")
	if enabled, exists := hooks.Get("enabled"); exists && enabled != true {
		util.L.Warn("zcode: hooks disabled in " + p + "; not installing rtk hook")
		return false, nil
	}
	events := getOrCreateMapT(hooks, "events")
	preV, _ := events.Get("PreToolUse")
	arr, _ := preV.([]any)
	managed := false
	for _, value := range arr {
		group, ok := value.(*util.OrderedMap)
		if !ok {
			continue
		}
		matcher, _ := group.Get("matcher")
		if matcher != "Bash" {
			continue
		}
		hooksV, _ := group.Get("hooks")
		hookArr, _ := hooksV.([]any)
		for _, hookValue := range hookArr {
			hook, ok := hookValue.(*util.OrderedMap)
			if !ok || !zcodeRtkHookManaged(hook) {
				continue
			}
			hook.Set("type", "process")
			hook.Set("command", exe)
			hook.Set("args", []string{"rtk-hook", "zcode"})
			hook.Set("enabled", true)
			hook.Set("timeoutMs", 10000)
			managed = true
		}
	}
	if !managed {
		hook := util.NewOrderedMap()
		hook.Set("type", "process")
		hook.Set("command", exe)
		hook.Set("args", []string{"rtk-hook", "zcode"})
		hook.Set("enabled", true)
		hook.Set("timeoutMs", 10000)
		group := util.NewOrderedMap()
		group.Set("matcher", "Bash")
		group.Set("hooks", []any{hook})
		arr = append(arr, group)
		events.Set("PreToolUse", arr)
	}
	hooks.Set("enabled", true)
	if err := util.WriteJSONC(p, raw, cfg); err != nil {
		return false, err
	}
	return zcodeRtkVerify(true), nil
}

// zcodeUnwireRtk removes the managed PreToolUse hook and empty containers.
func zcodeUnwireRtk() (bool, error) {
	p := util.ZcodePathsResolved().Config
	raw, ok := util.ReadFileSafe(p)
	if !ok {
		return true, nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false, nil
	}
	hooksV, ok := cfg.Get("hooks")
	if !ok {
		return true, nil
	}
	hooks, ok := hooksV.(*util.OrderedMap)
	if !ok {
		return false, nil
	}
	eventsV, ok := hooks.Get("events")
	if !ok {
		return true, nil
	}
	events, ok := eventsV.(*util.OrderedMap)
	if !ok {
		return false, nil
	}
	preV, ok := events.Get("PreToolUse")
	if !ok {
		return true, nil
	}
	arr, ok := preV.([]any)
	if !ok {
		return false, nil
	}
	changed := false
	out := make([]any, 0, len(arr))
	for _, value := range arr {
		group, ok := value.(*util.OrderedMap)
		if !ok {
			out = append(out, value)
			continue
		}
		hooksV, ok := group.Get("hooks")
		hookArr, _ := hooksV.([]any)
		groupChanged := false
		kept := make([]any, 0, len(hookArr))
		for _, hookValue := range hookArr {
			hook, ok := hookValue.(*util.OrderedMap)
			if ok && zcodeRtkHookManaged(hook) {
				changed = true
				groupChanged = true
				continue
			}
			kept = append(kept, hookValue)
		}
		if !groupChanged {
			out = append(out, group)
			continue
		}
		if len(kept) == 0 {
			continue
		}
		group.Set("hooks", kept)
		out = append(out, group)
	}
	if !changed {
		return true, nil
	}
	if len(out) == 0 {
		events.Delete("PreToolUse")
	} else {
		events.Set("PreToolUse", out)
	}
	if events.Len() == 0 {
		hooks.Delete("events")
	}
	if hooks.Len() == 0 {
		cfg.Delete("hooks")
	} else if hooks.Len() == 1 {
		// tokless writes hooks.enabled=true; drop it when it is all that
		// remains so a previously hook-less config round-trips. A lone
		// enabled:false is user-owned and kept.
		if enabled, hasEnabled := hooks.Get("enabled"); hasEnabled && enabled == true {
			cfg.Delete("hooks")
		}
	}
	return util.WriteJSONC(p, raw, cfg) == nil, nil
}

// zcodeRtkVerify reports whether ZCode config carries the managed hook.
func zcodeRtkVerify(canonical bool) bool {
	exe := util.ToklessPersistedAbs()
	raw, ok := util.ReadFileSafe(util.ZcodePathsResolved().Config)
	if !ok {
		return false
	}
	var s struct {
		Hooks struct {
			Enabled bool `json:"enabled"`
			Events  struct {
				PreToolUse []struct {
					Matcher string `json:"matcher"`
					Hooks   []struct {
						Command string   `json:"command"`
						Args    []string `json:"args"`
					} `json:"hooks"`
				} `json:"PreToolUse"`
			} `json:"events"`
		} `json:"hooks"`
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	data, err := cfg.MarshalJSON()
	if err != nil || json.Unmarshal(data, &s) != nil {
		return false
	}
	if !s.Hooks.Enabled {
		return false
	}
	for _, g := range s.Hooks.Events.PreToolUse {
		if g.Matcher != "Bash" {
			continue
		}
		for _, h := range g.Hooks {
			if len(h.Args) == 2 && h.Args[0] == "rtk-hook" && h.Args[1] == "zcode" && util.IsToklessBinary(h.Command) && (!canonical || (exe != "" && h.Command == exe)) {
				return true
			}
		}
	}
	return false
}

const ampRtkPlugin = `// tokless-rtk
const TOKLESS_BIN = %s

export default function (amp: any) {
  amp.on("tool.call", async (event: any) => {
    const cmd = amp.helpers?.shellCommandFromToolCall?.(event)
    const command = typeof cmd === "string" ? cmd : cmd?.command
    if (typeof command !== "string" || command.length === 0) return
    try {
      const { spawnSync } = await import("node:child_process")
      const r = spawnSync(TOKLESS_BIN, ["rtk-rewrite", "--", command], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"], windowsHide: true, timeout: 10000 })
      if (r.status !== 0 || typeof r.stdout !== "string") return
      const rewritten = r.stdout.trim()
      if (!rewritten || rewritten === command) return
      const key = typeof event.input?.cmd === "string" ? "cmd" : "command"
      return { action: "modify", input: { ...event.input, [key]: rewritten } }
    } catch {}
  })
}
`

func ampRtkPluginPath() string {
	return filepath.Join(util.AmpPathsResolved().Dir, "plugins", "tokless-rtk.ts")
}
func ampRtkWire(opts core.RunOpts) (bool, error) {
	if opts.DryRun {
		util.L.Sub("[dry-run] would install Amp RTK shell rewrite plugin")
		return true, nil
	}
	exe := util.ToklessPersistedAbs()
	if exe == "" {
		return false, nil
	}
	p := ampRtkPluginPath()
	want := fmt.Sprintf(ampRtkPlugin, strconv.Quote(exe))
	if raw, err := os.ReadFile(p); err == nil && string(raw) != want && !strings.HasPrefix(string(raw), "// tokless-rtk") {
		util.L.Sub("[amp] plugins/tokless-rtk.ts has foreign content; refusing to overwrite")
		return false, nil
	} else if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := util.EnsureDir(filepath.Dir(p)); err != nil {
		return false, err
	}
	if err := util.WriteFile(p, want); err != nil {
		return false, err
	}
	return ampRtkVerify(), nil
}
func ampRtkVerify() bool {
	raw, ok := util.ReadFileSafe(ampRtkPluginPath())
	return ok && raw == fmt.Sprintf(ampRtkPlugin, strconv.Quote(util.ToklessPersistedAbs()))
}

// overrideClaudeRtkHook replaces rtk's own "rtk hook claude" PreToolUse hook command
func overrideClaudeRtkHook() {
	cp := util.ClaudeCodePaths()
	newCmd := claudeRtkHookCommand(util.ToklessPersistedAbs())
	if newCmd == "" {
		return
	}
	raw, ok := util.ReadFileSafe(cp.Settings)
	if !ok {
		return
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return
	}
	hooks, ok := cfg.Get("hooks")
	if !ok {
		return
	}
	hm, ok := hooks.(*util.OrderedMap)
	if !ok {
		return
	}
	ptVal, ok := hm.Get("PreToolUse")
	if !ok {
		return
	}
	pt, ok := ptVal.([]any)
	if !ok {
		return
	}
	changed := false
	for _, g := range pt {
		gm, ok := g.(*util.OrderedMap)
		if !ok {
			continue
		}
		hooksVal, ok := gm.Get("hooks")
		if !ok {
			continue
		}
		arr, ok := hooksVal.([]any)
		if !ok {
			continue
		}
		for _, h := range arr {
			hm2, ok := h.(*util.OrderedMap)
			if !ok {
				continue
			}
			if c, ok := hm2.Get("command"); ok {
				if s, ok := c.(string); ok && claudeRtkHookManaged(s) && s != newCmd {
					hm2.Set("command", newCmd)
					changed = true
				}
			}
		}
	}
	seenManaged := false
	dedup := make([]any, 0, len(pt))
	for _, g := range pt {
		gm, ok := g.(*util.OrderedMap)
		if !ok {
			dedup = append(dedup, g)
			continue
		}
		hooksVal, ok := gm.Get("hooks")
		arr, ok := hooksVal.([]any)
		if !ok {
			dedup = append(dedup, g)
			continue
		}
		kept := make([]any, 0, len(arr))
		for _, h := range arr {
			hm2, ok := h.(*util.OrderedMap)
			if !ok {
				kept = append(kept, h)
				continue
			}
			c, _ := hm2.Get("command")
			s, _ := c.(string)
			if s == newCmd {
				if seenManaged {
					changed = true
					continue
				}
				seenManaged = true
			}
			kept = append(kept, h)
		}
		if len(kept) == 0 && len(arr) > 0 {
			changed = true
			continue
		}
		gm.Set("hooks", kept)
		dedup = append(dedup, gm)
	}
	if len(dedup) != len(pt) {
		hm.Set("PreToolUse", dedup)
	}
	if changed {
		_ = util.WriteJSONC(cp.Settings, raw, cfg)
	}
	agents.AllowClaudeBashPattern("Bash(rtk *)")
}

func claudeRtkHookCommand(exe string) string {
	return util.PersistedToklessCommand(exe, "rtk-hook", "claude")
}

func claudeRtkHookManaged(command string) bool {
	fields := util.SplitCommand(strings.TrimSpace(command))
	if len(fields) == 3 && fields[0] == "rtk" && fields[1] == "hook" && fields[2] == "claude" {
		return true
	}
	return claudeOwnedRtkHook(command)
}

func rtkWireDroid() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install droid PreToolUse hook (~/.factory/hooks.json) routing Execute commands through rtk")
			return true, nil
		}
		if !agents.InstallDroidRtkHook() {
			return false, nil
		}
		return agents.HasDroidRtkHook(), nil
	}
}

func rtkWireAntigravity() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install agy PreToolUse hook (~/.gemini/config/hooks.json) routing shell commands through rtk")
			return true, nil
		}
		if !agents.InstallAntigravityRtkHook() {
			return false, nil
		}
		return agents.HasAntigravityRtkHook(), nil
	}
}

func rtkWireCodex() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install codex PreToolUse hook (~/.codex/hooks.json) routing shell commands through rtk, pre-trusted in config.toml")
			return true, nil
		}
		if !agents.InstallCodexRtkHook() {
			return false, nil
		}
		return agents.HasCodexRtkHook(), nil
	}
}

func rtkWireGrok() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install grok PreToolUse hook (~/.grok/hooks/tokless-rtk.json) routing shell commands through rtk")
			return true, nil
		}
		if err := agents.InstallGrokRtkHook(); err != nil {
			return false, err
		}
		if err := agents.InstallGrokCodegraphSessionHook(); err != nil {
			return false, err
		}
		return agents.HasGrokRtkHook() && agents.HasGrokCodegraphSessionHook(), nil
	}
}

func rtkWireCopilot() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			util.L.Sub("[dry-run] would install Copilot preToolUse hook (~/.copilot/hooks/tokless-rtk.json + .github/hooks/tokless-rtk.json)")
			return true, nil
		}
		err := withCopilotTransaction(func() error {
			if os.Getenv("TOKLESS_TEST") == "1" {
				agents.InstallCopilotRtkHook()
				if err := agents.InstallCopilotIdeRtkHookSafe(); err != nil {
					return err
				}
				return nil
			}
			if err := agents.InstallCopilotRtkHookSafe(); err != nil {
				return err
			}
			return agents.InstallCopilotIdeRtkHookSafe()
		})
		if err != nil {
			return false, err
		}
		return agents.HasCopilotRtkHook() && agents.HasCopilotIdeRtkHook(), nil
	}
}

// rtkWiredAny is loose presence: claude also counts upstream rtk hook claude, for unwire.
var rtkWiredAny = map[string]core.VerifyFn{
	"claude": func() *bool {
		return core.BoolPtr(claudeSettingsHasRtkHook(util.ClaudeCodePaths().Settings, false))
	},
	"droid":       func() *bool { return core.BoolPtr(agents.HasDroidRtkHook()) },
	"grok":        func() *bool { return core.BoolPtr(agents.HasGrokRtkHook()) },
	"codex":       func() *bool { return core.BoolPtr(agents.HasCodexRtkHook()) },
	"antigravity": func() *bool { return core.BoolPtr(agents.HasAntigravityRtkHook()) },
	"copilot": func() *bool {
		return core.BoolPtr(agents.HasCopilotRtkHook() && agents.HasCopilotIdeRtkHook())
	},
	"cursor":    func() *bool { return core.BoolPtr(agents.HasCursorRtkHookOwned()) },
	"zcode":     func() *bool { return core.BoolPtr(zcodeRtkVerify(false)) },
	"cline":     func() *bool { return core.BoolPtr(clineRtkVerify(false)) },
	"kilo":      func() *bool { return core.BoolPtr(kiloRtkOwned()) },
	"pi":        func() *bool { return core.BoolPtr(piRtkWired(false)) },
	"opencode":  func() *bool { return core.BoolPtr(rtkOpenCodePluginValid()) },
	"opencode2": func() *bool { return core.BoolPtr(rtkOpenCodeV2PluginValid()) },
}

// rtkOwned gates stale repair with file checks only. Upstream rtk hook claude does not count,
// and OpenCode v1 skips its runtime probe, which would spawn opencode on every update.
func rtkOwned(agentID string) bool {
	switch agentID {
	case "claude":
		return claudeSettingsHasOwnedRtkHook(util.ClaudeCodePaths().Settings)
	case "opencode":
		return rtkOpenCodeV1PluginValid()
	}
	verify, ok := rtkWiredAny[agentID]
	if !ok {
		return false
	}
	r := verify()
	return r != nil && *r
}

var rtk = &core.ToolManifest{
	ID:          "rtk",
	Label:       "RTK",
	Description: "Command output compression and formatting utility.",
	Homepage:    "https://github.com/rtk-ai/rtk",
	InstallHint: "Prebuilt binary from GitHub releases (no Rust required).",
	Channel:     core.ChannelGitHub,
	Install:     rtkEnsureInstalled,
	Usable:      func() bool { return util.ResolveRtkBin() != "" },
	WireFor: map[string]core.AgentFn{
		"claude":    rtkWireClaude(),
		"opencode":  rtkWireOpenCode(),
		"opencode2": rtkWireOpenCodeV2(),
		"codex":     rtkWireCodex(),
		"cursor": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				return true, nil
			}
			hadHook := agents.HasCursorRtkHook() || agents.HasCursorRtkHookOwned()
			if !agents.InstallCursorRtkHook() {
				return false, nil
			}
			if !agents.ConfigureCursorRtkPermissionsWithAdoption(hadHook) {
				if !hadHook {
					agents.RemoveCursorRtkHook()
				}
				return false, nil
			}
			return agents.HasCursorRtkHook() && agents.HasCursorRtkPermissions(), nil
		},
		"antigravity": rtkWireAntigravity(),
		"copilot":     rtkWireCopilot(),
		"droid":       rtkWireDroid(),
		"pi":          rtkWirePi(),
		"omp":         rtkWireOmp(),
		"kilo":        kiloRtkWire,
		"cline":       clineRtkWire,
		"grok":        rtkWireGrok(),
		"amp": func(opts core.RunOpts) (bool, error) {
			ok, err := ampRtkWire(opts)
			if err != nil || !ok || opts.DryRun {
				return ok, err
			}
			changed, _ := agents.ConfigureAmpRtkPermissions()
			return changed || agents.AmpRtkPermissionsWired(), nil
		},
		"zcode": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				util.L.Sub("[dry-run] would install zcode PreToolUse hook (~/.zcode/cli/config.json hooks.events.PreToolUse)")
				return true, nil
			}
			return zcodeWireRtk()
		},
		"dsh": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				util.L.Sub("[dry-run] would install dsh RTK rewrite plugin (~/.dsh/plugins/tokless-rtk.mjs + cordis.patch.yml insert row)")
				return true, nil
			}
			exe := util.ToklessPersistedAbs()
			changed, _, err := agents.ConfigureDshRtk(exe)
			return changed || agents.DshRtkWired(), err
		},
	},
	UnwireFor: map[string]core.AgentFn{
		"amp": func(core.RunOpts) (bool, error) {
			p := ampRtkPluginPath()
			want := fmt.Sprintf(ampRtkPlugin, strconv.Quote(util.ToklessPersistedAbs()))
			if raw, ok := util.ReadFileSafe(p); ok && (raw == want || strings.HasPrefix(raw, "// tokless-rtk")) {
				err := os.Remove(p)
				if err != nil && !os.IsNotExist(err) {
					return false, err
				}
			}
			agents.RemoveAmpRtkPermissions()
			return true, nil
		},
		"zcode": func(core.RunOpts) (bool, error) { return zcodeUnwireRtk() },
		"dsh":   func(core.RunOpts) (bool, error) { return agents.RemoveDshRtk(), nil },
		"claude": func(core.RunOpts) (bool, error) {
			removeClaudeRtkHookGroup()
			agents.DisallowClaudeBashPattern("Bash(rtk *)")
			RemoveOwner("claude", "rtk")
			return true, nil
		},
		"opencode": func(core.RunOpts) (bool, error) {
			p := openCodeRtkPluginPath()
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return false, err
			}
			removeStaleOpenCodeV2RtkPlugin()
			RemoveOwner("opencode", "rtk")
			return !rtkOpenCodeV1PluginValid(), nil
		},
		"opencode2": rtkUnwireOpenCodeV2,
		"codex": func(core.RunOpts) (bool, error) {
			agents.RemoveCodexRtkHook()
			RemoveOwner("codex", "rtk")
			return true, nil
		},
		"cursor": func(opts core.RunOpts) (bool, error) {
			if opts.DryRun {
				return true, nil
			}
			hadHook := agents.HasCursorRtkHook() || agents.HasCursorRtkHookOwned()
			if !agents.RemoveCursorRtkHook() || !agents.RemoveCursorRtkPermissionsWithAdoption(hadHook) {
				return false, nil
			}
			return true, nil
		},
		"antigravity": func(core.RunOpts) (bool, error) {
			agents.RemoveAntigravityEntry("command(rtk)")
			agents.RemoveAntigravityEntry("command(rtk )")
			agents.RemoveAntigravityRtkHook()
			RemoveOwner("antigravity", "rtk")
			return true, nil
		},
		"copilot": func(core.RunOpts) (bool, error) {
			err := withCopilotTransaction(func() error {
				if err := agents.RemoveCopilotRtkHookSafe(); err != nil {
					return err
				}
				if err := agents.RemoveCopilotIdeRtkHookSafe(); err != nil {
					return err
				}
				return RemoveOwnerSafe("copilot", "rtk")
			})
			return err == nil, err
		},
		"droid": func(core.RunOpts) (bool, error) {
			agents.RemoveDroidRtkHook()
			RemoveOwner("droid", "rtk")
			return true, nil
		},
		"pi": func(core.RunOpts) (bool, error) {
			path := filepath.Join(agents.PiAgentDirResolved(), "extensions", "rtk.ts")
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return false, err
			}
			RemoveOwner("pi", "rtk")
			return !agents.HasPiRtkExtension(), nil
		},
		"omp": func(core.RunOpts) (bool, error) {
			if err := os.Remove(ompRtkExtensionPath()); err != nil && !os.IsNotExist(err) {
				return false, err
			}
			return !agents.HasOmpRtkExtension(), nil
		},
		"kilo":  kiloRtkUnwire,
		"cline": clineRtkUnwire,
		"grok": func(core.RunOpts) (bool, error) {
			agents.RemoveGrokRtkHook()
			agents.RemoveGrokCodegraphSessionHook()
			RemoveOwner("grok", "rtk")
			return true, nil
		},
	},
	WiredAnyFor: rtkWiredAny,
	OwnedFor:    rtkOwned,
	VerifyFor: map[string]core.VerifyFn{
		"amp": func() *bool { return core.BoolPtr(ampRtkVerify()) },
		"zcode": func() *bool {
			return core.BoolPtr(zcodeRtkVerify(true))
		},
		"dsh": func() *bool {
			return core.BoolPtr(agents.DshRtkWired())
		},
		"claude": func() *bool {
			return core.BoolPtr(claudeSettingsHasRtkHook(util.ClaudeCodePaths().Settings, true))
		},
		"opencode": func() *bool {
			return core.BoolPtr(openCodeRuntimeKnown() && rtkOpenCodeV1PluginCanonical())
		},
		"opencode2": func() *bool { return core.BoolPtr(rtkOpenCodeV2PluginCanonical()) },
		"codex": func() *bool {
			return core.BoolPtr(agents.HasCodexRtkHookCanonical())
		},
		"cursor": func() *bool {
			return core.BoolPtr(agents.HasCursorRtkHook() && agents.HasCursorRtkPermissions())
		},
		"antigravity": func() *bool {
			return core.BoolPtr(agents.HasAntigravityRtkHookCanonical())
		},
		"copilot": func() *bool {
			return core.BoolPtr(agents.HasCopilotRtkHookCanonical() && agents.HasCopilotIdeRtkHookCanonical())
		},
		"droid": func() *bool {
			return core.BoolPtr(agents.HasDroidRtkHookCanonical())
		},
		"pi": func() *bool {
			return core.BoolPtr(piRtkWired(true))
		},
		"omp":   func() *bool { return core.BoolPtr(ompRtkExtensionValid()) },
		"kilo":  func() *bool { return core.BoolPtr(kiloRtkVerify()) },
		"cline": func() *bool { return core.BoolPtr(clineRtkVerify(true)) },
		"grok": func() *bool {
			return core.BoolPtr(agents.HasGrokRtkHookCanonical() && agents.HasGrokCodegraphSessionHook())
		},
	},
}
