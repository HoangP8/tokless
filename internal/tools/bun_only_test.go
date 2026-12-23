package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestCodegraphUnwireRemovesPromptHook(t *testing.T) {
	const upstream = `{"type":"command","command":"codegraph prompt-hook"}`
	for _, agent := range []string{"claude", "codex"} {
		for _, tc := range []struct {
			name, body, want string
		}{
			{"own group", `{"hooks":{"UserPromptSubmit":[{"hooks":[` + upstream + `]}],"Stop":[{"hooks":[{"command":"other"}]}]}}`, `{"hooks":{"Stop":[{"hooks":[{"command":"other"}]}]}}`},
			{"shared group", `{"hooks":{"UserPromptSubmit":[{"hooks":[{"command":"other"},` + upstream + `]}]}}`, `{"hooks":{"UserPromptSubmit":[{"hooks":[{"command":"other"}]}]}}`},
			{"user hooks only", `{"hooks":{"Stop":[],"UserPromptSubmit":[{"hooks":[{"command":"echo codegraph prompt-hook"}]}]}}`, `{"hooks":{"Stop":[],"UserPromptSubmit":[{"hooks":[{"command":"echo codegraph prompt-hook"}]}]}}`},
			{"nothing else", `{"hooks":{"UserPromptSubmit":[{"hooks":[` + upstream + `]}]}}`, `{}`},
		} {
			t.Run(agent+"/"+tc.name, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("CODEX_HOME", "")
				util.SetHomeOverride(home)
				t.Cleanup(func() { util.SetHomeOverride("") })
				path := util.ClaudeCodePaths().Settings
				if agent == "codex" {
					path = filepath.Join(util.CodexPathsResolved().Dir, "hooks.json")
				}
				if err := util.WriteFile(path, tc.body); err != nil {
					t.Fatal(err)
				}
				if ok, err := codegraph.UnwireFor[agent](core.RunOpts{}); !ok || err != nil {
					t.Fatalf("unwire = %v, %v", ok, err)
				}
				raw, exists := util.ReadFileSafe(path)
				if agent == "codex" && tc.want == "{}" {
					if exists {
						t.Fatalf("empty hooks.json left behind: %s", raw)
					}
					return
				}
				got, err := util.ParseJsonc(raw)
				if err != nil {
					t.Fatal(err)
				}
				want, _ := util.ParseJsonc(tc.want)
				if !util.JSONEqual(got, want) {
					t.Fatalf("got %s, want %s", raw, tc.want)
				}
			})
		}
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
