package commands

import (
	"errors"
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
	orig := tool.Install
	t.Cleanup(func() { tool.Install = orig })
	tool.Install = func(core.RunOpts) (bool, error) { return false, errors.New("download failed") }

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
