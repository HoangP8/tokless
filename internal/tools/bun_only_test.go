package tools

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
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

func bunOnlyHome(t *testing.T) {
	t.Helper()
	t.Setenv("TOKLESS_TEST", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	util.SetHomeOverride(home)
	agents.SetIdeProjectRoot(home)
	t.Cleanup(func() { util.SetHomeOverride(""); agents.SetIdeProjectRoot("") })
	origFB, origInstall := util.BunFallback, codegraphUpstreamInstall
	t.Cleanup(func() { util.BunFallback, codegraphUpstreamInstall = origFB, origInstall })
	codegraphUpstreamInstall = func(core.RunOpts, string) bool { return true }
	util.BunFallback = func() string { return "/fake/bun" }
}

func TestCodegraphWireClearsUpstreamPromptHookWithoutNode(t *testing.T) {
	if util.IsWin {
		t.Skip("Bun-only wiring is Unix-only")
	}
	bunOnlyHome(t)
	if err := util.WriteFile(util.ClaudeCodePaths().Settings, `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"codegraph prompt-hook"}]}]}}`); err != nil {
		t.Fatal(err)
	}
	_, _ = codegraphWire("claude")(core.RunOpts{})
	if raw, _ := os.ReadFile(util.ClaudeCodePaths().Settings); strings.Contains(string(raw), "prompt-hook") {
		t.Fatalf("claude prompt-hook survived: %s", raw)
	}
}

func TestCodegraphWireCopilotSkipsUpstreamInstallerWithoutNode(t *testing.T) {
	bunOnlyHome(t)
	calls := 0
	codegraphUpstreamInstall = func(core.RunOpts, string) bool { calls++; return true }
	_, _ = codegraphWireCopilot(core.RunOpts{})
	want := 0
	if util.IsWin {
		want = 1
	}
	if calls != want {
		t.Fatalf("Bun-only: copilot upstream installer ran %d times, want %d", calls, want)
	}
	util.BunFallback = func() string { return "" }
	_, _ = codegraphWireCopilot(core.RunOpts{})
	if calls != want+1 {
		t.Fatalf("with Node: copilot upstream installer ran %d times in total, want %d", calls, want+1)
	}
}
