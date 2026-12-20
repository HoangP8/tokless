package commands

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// A tool whose install fails must fail init even when wiring the (stale)
// binary succeeds, and the selection must still match what was wired.
func TestRunInitInstallFailureExitsNonZero(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	tool := core.GetTool("context-mode")
	orig, origUsable := tool.Install, tool.Usable
	t.Cleanup(func() { tool.Install, tool.Usable = orig, origUsable })
	tool.Install = func(core.RunOpts) (bool, error) { return false, errors.New("download failed") }
	tool.Usable = func() bool { return false }

	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"principles", "context-mode"}}); code != 1 {
		t.Fatalf("install failure: RunInit returned %d, want 1", code)
	}
	saved := util.LoadSelection()
	if saved == nil || saved.Mode != "selected" || !contains(saved.Tools, "context-mode") {
		t.Fatalf("selection does not match wired tools: %+v", saved)
	}
}

// A partial wire failure must not leave the old selection in place: excluded
// tools are already unwired, so the next run would otherwise undo this run.
func TestRunInitWireFailurePersistsSelection(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	if err := util.SaveSelection("selected", []string{"principles"}); err != nil {
		t.Fatal(err)
	}
	withWireStub(t, "codegraph", "claude", func(core.RunOpts) (bool, error) { return false, nil })

	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph"}}); code != 1 {
		t.Fatalf("wire failure: RunInit returned %d, want 1", code)
	}
	saved := util.LoadSelection()
	if saved == nil || len(saved.Tools) != 1 || saved.Tools[0] != "codegraph" {
		t.Fatalf("selection not persisted after partial failure: %+v", saved)
	}
}

// A partial --add must record the tool that wired, or the next run unwires it as excluded.
func TestRunInitAddPartialFailureRecordsWiredTool(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	if err := util.SaveSelection("selected", []string{"principles"}); err != nil {
		t.Fatal(err)
	}
	withWireStub(t, "context-mode", "claude", func(core.RunOpts) (bool, error) { return false, nil })

	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph", "context-mode"}, Add: true}); code != 1 {
		t.Fatalf("partial --add: RunInit returned %d, want 1", code)
	}
	saved := util.LoadSelection()
	if saved == nil || !contains(saved.Tools, "codegraph") || contains(saved.Tools, "context-mode") {
		t.Fatalf("partial --add selection: %+v", saved)
	}
}

// A failed upgrade of a tool that still works must not fail init.
func TestRunInitFailedUpgradeOfWorkingToolExitsZero(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	tool := core.GetTool("codegraph")
	orig, origUsable := tool.Install, tool.Usable
	t.Cleanup(func() { tool.Install, tool.Usable = orig, origUsable })
	tool.Install = func(core.RunOpts) (bool, error) { return false, errors.New("npm offline") }
	tool.Usable = func() bool { return true }

	if code := RunInit(InitOptions{Agents: []string{"claude"}, Tools: []string{"codegraph"}}); code != 0 {
		t.Fatalf("offline upgrade of working tool: RunInit returned %d, want 0", code)
	}
}

// A failed --add must record a tool that wired for at least one agent.
func TestRunInitAddPartialAgentFailureRecordsWiredTool(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	seedAgentInstalled(t, "opencode")
	if err := util.SaveSelection("selected", []string{"principles"}); err != nil {
		t.Fatal(err)
	}
	withWireStub(t, "codegraph", "claude", func(core.RunOpts) (bool, error) { return false, nil })

	if code := RunInit(InitOptions{Agents: []string{"claude", "opencode"}, Tools: []string{"codegraph"}, Add: true}); code != 1 {
		t.Fatalf("partial --add: RunInit returned %d, want 1", code)
	}
	saved := util.LoadSelection()
	if saved == nil || !contains(saved.Tools, "codegraph") {
		t.Fatalf("partial --add dropped tool wired for opencode: %+v", saved)
	}
}

// With no agent to wire, a failed install must still print the Install failed line.
// An empty PATH keeps host agent CLIs from being detected, so init takes the nothing-to-wire path.
func TestRunInitNothingToWireReportsInstallFailure(t *testing.T) {
	seedInitEnv(t)
	withSelHome(t)
	t.Setenv("PATH", t.TempDir())
	tool := core.GetTool("headroom")
	orig, origUsable := tool.Install, tool.Usable
	t.Cleanup(func() { tool.Install, tool.Usable = orig, origUsable })
	tool.Install = func(core.RunOpts) (bool, error) { return false, errors.New("uv offline") }
	tool.Usable = func() bool { return false }

	var code int
	out := captureStdout(t, func() {
		code = RunInit(InitOptions{Tools: []string{"headroom"}})
	})
	if code != 1 {
		t.Fatalf("nothing to wire with install failure: RunInit returned %d, want 1", code)
	}
	if !strings.Contains(out, "nothing to wire") || !strings.Contains(out, "Install failed: ") {
		t.Fatalf("missing nothing-to-wire or Install failed line:\n%s", out)
	}
}

// Headroom with no version metadata is usable only if its --version probe passes.
func TestRunInitHeadroomFailingProbeExitsNonZero(t *testing.T) {
	if util.IsWin {
		t.Skip("fake headroom is a shell script")
	}
	seedInitEnv(t)
	withSelHome(t)
	t.Setenv("PATH", t.TempDir())
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tool := core.GetTool("headroom")
	orig := tool.Install
	t.Cleanup(func() { tool.Install = orig })
	tool.Install = func(core.RunOpts) (bool, error) { return false, errors.New("uv offline") }

	if code := RunInit(InitOptions{Tools: []string{"headroom"}}); code != 1 {
		t.Fatalf("failing headroom probe: RunInit returned %d, want 1", code)
	}
}
