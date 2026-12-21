package commands

import (
	"fmt"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"

	toolsPkg "github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

func updateToolFlow(id string, info util.VersionInfo, install func() (bool, bool, error)) (needsInstall, verified bool, err error) {
	if id == "projectmem" || id == "headroom" {
		needsInstall = !info.Present
	} else if id == "context-mode" && !toolsPkg.CtxNeedsGlobalCLI() {
		needsInstall = false
	} else {
		needsInstall = info.Installed == nil && info.Latest != nil
	}
	if install != nil {
		installed, present, installErr := install()
		return needsInstall, installed && ((id != "projectmem" && id != "headroom") || present), installErr
	}
	return needsInstall, false, nil
}

func updateScope(opts InitOptions) ([]*core.ToolManifest, error) {
	all := core.ListTools()
	if len(opts.Tools) == 0 {
		return all, nil
	}
	var bad []string
	for _, id := range opts.Tools {
		if core.GetTool(id) == nil {
			bad = append(bad, id)
		}
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("Invalid value(s): %s. Allowed: %s", joinComma(bad), joinComma(core.ToolIDs()))
	}
	scope, _ := resolveToolSelection(opts, all)
	return scope, nil
}

func RunUpdate(opts InitOptions) int {
	util.VersionCacheReadOnly = opts.DryRun
	defer func() { util.VersionCacheReadOnly = false }()
	scope, err := updateScope(opts)
	if err != nil {
		util.L.Err(err.Error())
		return 2
	}
	scoped := len(opts.Tools) > 0
	if !scoped {
		MaybeSelfUpdate(opts)
	}
	if !opts.DryRun {
		releaseLock, lockErr := acquireConfigLock()
		if lockErr != nil {
			util.L.Err("config lifecycle lock: " + lockErr.Error())
			return 1
		}
		defer releaseLock()
	}

	cmdHeader("update", "refresh tools to latest")

	if opts.DryRun {
		util.L.Raw("  " + util.C.Cyan(util.Sym.Info) + " Dry run — probe only, no installs.")
		util.L.Raw("")
	}

	probingLine := "  " + util.C.Gray("probing upstream…")
	if stdoutTTY() {
		fmt.Print(probingLine)
	} else {
		util.L.Raw(probingLine)
	}
	versions := util.GatherVersionsForceFor(opts.Tools)
	if stdoutTTY() {
		fmt.Print(util.EraseStyledLine(probingLine))
	} else {
		util.L.Raw("")
	}

	var changed []string
	ctxWiringStale := false // host id / permissions: rewrite config only, no reinstall
	util.TreeTop("Versions")
	for _, t := range scope {
		if t.InstructionOnly {
			continue
		}
		info, has := versions[t.ID]
		needsInstall, _, _ := updateToolFlow(t.ID, info, nil)
		name := paintName(padEnd(t.ID, 14))

		installed := util.C.Dim("not on PATH")
		if has && info.Installed != nil {
			installed = paintVer(padEnd("v"+*info.Installed, 10))
		} else {
			installed = util.C.Dim(padEnd("not on PATH", 10))
		}

		latest := util.C.Dim(padEnd("?", 10))
		if has && info.Latest != nil {
			latest = paintVer(padEnd("v"+*info.Latest, 10))
		}

		// OpenCode pins a plugin: compare the pin, not the CLI.
		pinStale, hideStale, migrateStale, pluginOnly := false, false, false, false
		if t.ID == "context-mode" {
			pluginOnly = !toolsPkg.CtxNeedsGlobalCLI()
			ctxWiringStale = toolsPkg.CtxToolPermsStale() || toolsPkg.CtxSpawnStale()
			hideStale = toolsPkg.CtxOpenCodeHideStale()
			migrateStale = toolsPkg.CtxOpenCodeMigrateStale()
			if lv, err := util.ContextModeLatestVersion(); err == nil {
				pinStale = toolsPkg.CtxOpenCodePinStale(lv)
				if pluginOnly {
					latest = paintVer(padEnd("v"+lv, 10))
				}
			}
			if pluginOnly {
				installed = util.C.Dim(padEnd("plugin", 10))
			}
		}

		mark := util.C.Gray(util.Sym.Bullet)
		suffix := util.C.Dim(" (latest unknown)")

		switch {
		case pinStale || hideStale || migrateStale:
			mark = util.C.Yellow("↑")
			suffix = util.C.Yellow(" → " + openCodeResyncNote(pinStale, hideStale, migrateStale))
			changed = append(changed, t.ID)
		case pluginOnly:
			mark = util.C.Green(util.Sym.Check)
			suffix = util.C.Green(" (up to date)")
		case has && info.Installed != nil && info.Latest != nil && util.SemverCompare(info.Installed, info.Latest) < 0:
			mark = util.C.Yellow("↑")
			latest = util.C.Bold(util.C.Green(padEnd("v"+*info.Latest, 10)))
			suffix = util.C.Yellow(" → upgrade")
			changed = append(changed, t.ID)
		case has && needsInstall:
			mark = util.C.Yellow("+")
			if info.Latest != nil {
				latest = util.C.Bold(util.C.Green(padEnd("v"+*info.Latest, 10)))
			}
			suffix = util.C.Yellow(" → install")
			changed = append(changed, t.ID)
		case has && info.Installed != nil && info.Latest != nil:
			mark = util.C.Green(util.Sym.Check)
			suffix = util.C.Green(" (up to date)")
		case has && info.Present && info.Latest != nil:
			mark = util.C.Green(util.Sym.Check)
			suffix = util.C.Green(" (up to date)")
		case has && info.Installed != nil && info.Latest != nil:
			mark = util.C.Green(util.Sym.Check)
			suffix = util.C.Green(" (up to date)")
		}

		util.TreeLeaf(mark + " " + name + " " + installed + " " + paintArrow() + " " + latest + suffix)
	}
	util.TreeClose()

	if opts.DryRun {
		if len(changed) > 0 {
			treeStatus(statusInfo(util.C.Gray("Would upgrade: ") + util.C.Bold(paintVer(joinComma(changed)))))
		} else {
			treeStatus(statusOK("Everything up to date."))
		}
		printRepoFooter(true)
		util.L.Raw("")
		return 0
	}

	// Mutations are deferred until after the selection prompt below, so
	// cancelling / selecting nothing applies no wiring or plugin changes.
	refreshWiring := func() {
		if ctxWiringStale {
			if ctx := core.GetTool("context-mode"); ctx != nil {
				_, errs := resyncWiringOpts([]*core.ToolManifest{ctx}, core.RunOpts{}, false)
				for id, e := range errs {
					util.L.Debug(id + " wiring refresh failed: " + firstLine(e.Error()))
				}
			}
		}
		if !scoped {
			toolsPkg.RefreshManagedPlugins()
		}
	}

	if len(changed) == 0 {
		refreshWiring()
		toolsPkg.ConfigureInstructionConflicts(true)
		repaired := resyncStaleWiring(scope, changed)
		if resyncInstructionWiring(opts.Tools...) {
			repaired = true
		}
		toolsPkg.ConfigureInstructionConflicts(false)
		if !scoped {
			agents.PiUpdatePackages()
		}
		if !repaired {
			treeStatus(statusOK("Everything up to date."))
		}
		printRepoFooter(true)
		util.L.Raw("")
		return 0
	}
	if !scoped && !opts.Yes && util.IsInteractive() {
		var pick []util.MultiSelectOption
		for _, t := range core.ListTools() {
			if !contains(changed, t.ID) {
				continue
			}
			info := versions[t.ID]
			installed := "not on PATH"
			if info.Installed != nil {
				installed = "v" + *info.Installed
			}
			latest := "?"
			if info.Latest != nil {
				latest = "v" + *info.Latest
			}
			hint := "install"
			if info.Installed != nil {
				hint = "upgrade"
			}
			pick = append(pick, util.MultiSelectOption{Value: t.ID, Label: padEnd(t.ID, 14) + installed + " → " + latest, Hint: hint, Selected: true})
		}
		changed = util.MultiSelect("Select tools to update", pick)
		if len(changed) == 0 {
			treeStatus(statusInfo(util.C.Dim("No tools selected.")))
			printRepoFooter(true)
			util.L.Raw("")
			return 0
		}
	}
	refreshWiring()

	nodeOK := true
	if !opts.DryRun {
		needNode, needGit, minNode := false, false, 0
		for _, t := range core.ListTools() {
			if contains(changed, t.ID) {
				needNode = needNode || toolNeedsNode(t)
				needGit = needGit || t.NeedsGit
				if t.MinNodeMajor > minNode {
					minNode = t.MinNodeMajor
				}
			}
		}
		var gitOK bool
		nodeOK, gitOK = util.EnsureDeps(needNode, needGit, minNode)
		if !nodeOK || !gitOK {
			var keep []string
			for _, id := range changed {
				tool := core.GetTool(id)
				if tool == nil {
					continue
				}
				if toolNeedsNode(tool) && !nodeOK {
					continue
				}
				if tool.NeedsGit && !gitOK {
					continue
				}
				keep = append(keep, id)
			}
			changed = keep
		}
		if len(changed) == 0 {
			treeStatus(util.C.Red(util.Sym.Cross) + " " + util.C.Gray("Missing dependencies; nothing safe to update."))
			printRepoFooter(true)
			util.L.Raw("")
			return 1
		}
	}
	allTools := core.ListTools()
	var tools []*core.ToolManifest
	for _, t := range allTools {
		if contains(changed, t.ID) {
			tools = append(tools, t)
		}
	}
	allowNode := false
	if !opts.DryRun {
		allowNode = nodeInstallNotice(tools, true, nodeOK)
	}
	bar := util.NewSectionProgress("Upgrading " + joinComma(changed))
	bar.Start(len(tools))
	var failed, updated []string
	for _, tool := range tools {
		bar.Begin(tool.Label)
		report := func(phase string, frac float64) { bar.Step(phase, frac) }
		installed := false
		_, verified, err := updateToolFlow(tool.ID, versions[tool.ID], func() (bool, bool, error) {
			var installErr error
			installErr = util.WithSilencedLogs(func() error {
				ok, e := tool.Install(core.RunOpts{DryRun: opts.DryRun, Upgrade: true, AllowNodeInstall: allowNode, Report: report})
				installed = ok
				return e
			})
			present := true
			switch tool.ID {
			case "projectmem":
				present = util.ProjectmemInstalled()
			case "headroom":
				present = util.HeadroomInstalled()
			}
			return installed, present, installErr
		})
		switch {
		case err != nil:
			bar.Fail(firstLine(err.Error()))
			failed = append(failed, tool.ID)
		case !installed:
			bar.Fail("install failed")
			failed = append(failed, tool.ID)
		case !verified:
			bar.Fail("install verification failed")
			failed = append(failed, tool.ID)
		default:
			bar.Complete("")
			updated = append(updated, tool.ID)
		}
	}
	bar.Done("")

	// Re-pin upgraded tools' per-agent config to the freshly installed version.
	if !opts.DryRun {
		toolsPkg.ConfigureInstructionConflicts(true)
		_, errs := resyncWiringOpts(tools, core.RunOpts{Upgrade: true}, false)
		for id, e := range errs {
			treeStatus(statusWarn(id + " re-pin failed: " + firstLine(e.Error())))
			updated = removeString(updated, id)
			if !contains(failed, id) {
				failed = append(failed, id)
			}
		}
		resyncStaleWiring(scope, changed)
		resyncInstructionWiring(opts.Tools...)
		toolsPkg.ConfigureInstructionConflicts(false)
		if !scoped {
			agents.PiUpdatePackages()
		}
	}

	// Upgrade mutated installed versions; drop cached latest so next read is fresh.
	if !opts.DryRun {
		util.BustVersionCache()
	}
	if len(failed) > 0 {
		msg := joinComma(failed) + " failed"
		if len(updated) > 0 {
			msg = "Updated " + joinComma(updated) + "; " + msg
		}
		treeStatus(statusWarn(msg + "."))
		printRepoFooter(true)
		util.L.Raw("")
		return 1
	}
	treeStatus(statusOK("Updated " + joinComma(changed) + "."))
	printRepoFooter(true)
	util.L.Raw("")
	return 0
}

// resyncWiring re-runs WireFor for each upgraded tool only on agents where it is
// already wired (gated by VerifyFor), syncing version pins without newly wiring.
func resyncWiring(tools []*core.ToolManifest) {
	resyncWiringOpts(tools, core.RunOpts{Upgrade: true}, false)
}

// resyncStaleWiring rewrites owned but non-canonical wiring of selected tools that
// were not upgraded this run. It reports whether any wiring was rewritten.
func resyncStaleWiring(scope []*core.ToolManifest, changed []string) bool {
	var tools []*core.ToolManifest
	for _, t := range scope {
		if !t.InstructionOnly && !contains(changed, t.ID) {
			tools = append(tools, t)
		}
	}
	rewritten, errs := resyncWiringOpts(tools, core.RunOpts{Repair: true}, true)
	for id, e := range errs {
		treeStatus(statusWarn(id + " wiring repair failed: " + firstLine(e.Error())))
	}
	if len(rewritten) > 0 {
		treeStatus(statusOK("Repaired " + joinComma(rewritten) + " wiring."))
	}
	return len(rewritten) > 0
}

// staleWiring reports tokless-owned wiring that VerifyFor rejects. Foreign entries never match.
func staleWiring(tool *core.ToolManifest, agentID string) bool {
	canonical, ok := tool.VerifyFor[agentID]
	if !ok || tool.OwnedFor == nil || !tool.OwnedFor(agentID) {
		return false
	}
	r := canonical()
	return r == nil || !*r
}

// resyncWiringOpts re-runs wiring on detected agents. staleOnly narrows it to stale owned
// wiring. It returns the tools rewritten without error and the first error per tool.
func resyncWiringOpts(tools []*core.ToolManifest, ro core.RunOpts, staleOnly bool) ([]string, map[string]error) {
	errs := map[string]error{}
	var rewritten []string
	list := core.ListAgents()
	for _, tool := range tools {
		for _, agent := range list {
			wire, ok := tool.WireFor[agent.ID]
			if !ok {
				continue
			}
			// No verifier means we cannot tell whether it is already wired;
			// resync must never newly wire (or resurrect) such agents.
			if staleOnly {
				if !staleWiring(tool, agent.ID) {
					continue
				}
			} else if verify, vok := tool.WiredAnyFor[agent.ID]; vok {
				if r := verify(); r == nil || !*r {
					continue
				}
			} else if verify, vok := tool.VerifyFor[agent.ID]; vok {
				if r := verify(); r == nil || !*r {
					continue
				}
			} else {
				continue
			}
			if !agent.Detect().Installed {
				continue
			}
			var e error
			var done bool
			_ = util.WithSilencedLogs(func() error {
				done, e = wire(ro)
				return nil
			})
			if e == nil && staleOnly && (!done || staleWiring(tool, agent.ID)) {
				e = fmt.Errorf("repair did not take effect")
			}
			if e != nil {
				if errs[tool.ID] == nil {
					errs[tool.ID] = e
				}
				continue
			}
			if !contains(rewritten, tool.ID) {
				rewritten = append(rewritten, tool.ID)
			}
		}
	}
	return rewritten, errs
}

func removeString(ss []string, s string) []string {
	out := ss[:0:0]
	for _, v := range ss {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

// resyncInstructionWiring refreshes already-wired static instructions on update.
func resyncInstructionWiring(ids ...string) bool {
	var tools []*core.ToolManifest
	for _, tool := range core.ListTools() {
		if tool.InstructionOnly && (len(ids) == 0 || contains(ids, tool.ID)) {
			tools = append(tools, tool)
		}
	}
	resyncWiring(tools)
	if len(ids) > 0 || !agents.HasCursorProjectRulesHookOwned() || agents.HasCursorProjectRulesHook() {
		return false
	}
	if agents.InstallCursorProjectRulesHook() {
		return true
	}
	util.L.Warn("cursor project-rules hook repair failed")
	return false
}

func openCodeResyncNote(pin, hide, migrate bool) string {
	switch {
	case migrate:
		return "migrate to plugin"
	case pin && hide:
		return "re-pin OpenCode plugin, hide ctx tools"
	case pin:
		return "re-pin OpenCode plugin"
	case hide:
		return "hide ctx tools"
	}
	return "add tool permissions"
}
