package tools

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestRemoveClaudeCodegraphPromptHookKeepsOtherHooks(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := util.ClaudeCodePaths().Settings
	body := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"codegraph prompt-hook"}]}],"Stop":[{"hooks":[{"type":"command","command":"other"}]}]}}`
	if err := util.WriteFile(p, body); err != nil {
		t.Fatal(err)
	}
	removeClaudeCodegraphPromptHook()
	got, _ := os.ReadFile(p)
	if strings.Contains(string(got), "prompt-hook") || !strings.Contains(string(got), `"other"`) {
		t.Fatalf("settings after removal: %s", got)
	}
}

func TestCodegraphWireSkipsUpstreamInstallerWithoutNode(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	origFB, origInstall := util.BunFallback, codegraphUpstreamInstall
	t.Cleanup(func() { util.BunFallback, codegraphUpstreamInstall = origFB, origInstall })
	calls := 0
	codegraphUpstreamInstall = func(core.RunOpts, string) bool { calls++; return true }

	util.BunFallback = func() string { return "/fake/bun" }
	_, _ = codegraphWire("claude")(core.RunOpts{})
	want := 0
	if util.IsWin {
		want = 1
	}
	if calls != want {
		t.Fatalf("Bun-only: upstream installer ran %d times, want %d", calls, want)
	}

	util.BunFallback = func() string { return "" }
	_, _ = codegraphWire("claude")(core.RunOpts{})
	if calls != want+1 {
		t.Fatalf("with Node: upstream installer ran %d times in total, want %d", calls, want+1)
	}
}
