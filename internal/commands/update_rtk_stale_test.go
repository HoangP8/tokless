package commands

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// staleRewrite swaps one string for another in every file under home, as an older install leaves it.
func staleRewrite(t *testing.T, home, from, to string) {
	t.Helper()
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil || !bytes.Contains(raw, []byte(from)) {
			return err
		}
		return os.WriteFile(p, bytes.ReplaceAll(raw, []byte(from), []byte(to)), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func seedOpenCodeV2Binary(t *testing.T) {
	t.Helper()
	binDir := t.TempDir()
	name, body := "opencode2", "#!/bin/sh\necho 2.0.0\n"
	if runtime.GOOS == "windows" {
		name, body = "opencode2.bat", "@echo 2.0.0\r\n"
	}
	if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestUpdateRepairsOwnedNonCanonicalRtkWiring(t *testing.T) {
	const current, old = "/opt/tokless/bin/tokless", "/opt/old/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	rtk := core.GetTool("rtk")
	for _, agent := range []string{"claude", "droid", "grok", "codex", "antigravity", "copilot", "zcode", "cursor", "cline", "kilo", "pi", "opencode", "opencode2"} {
		t.Run(agent, func(t *testing.T) {
			t.Setenv("TOKLESS_TEST", "1")
			home := withSelHome(t)
			seedAgentInstalled(t, agent)
			if agent == "opencode2" {
				seedOpenCodeV2Binary(t)
			}
			if agent == "kilo" {
				installFakeRtk(t, "")
			}
			if ok, err := rtk.WireFor[agent](core.RunOpts{}); !ok || err != nil {
				t.Fatalf("wire: ok=%v err=%v", ok, err)
			}
			if agent == "cursor" {
				// Cursor wires the upstream "rtk hook cursor"; its legacy form is a tokless-owned command.
				staleRewrite(t, home, `"command": "rtk hook cursor"`, `"command": "`+old+` rtk-hook cursor"`)
			} else {
				staleRewrite(t, home, current, old)
			}
			if !rtk.OwnedFor(agent) {
				t.Fatal("owned gate rejects stale wiring")
			}
			if r := rtk.VerifyFor[agent](); r == nil || *r {
				t.Fatal("canonical check accepts stale wiring")
			}
			if !resyncStaleWiring([]*core.ToolManifest{rtk}, nil) {
				t.Fatal("update reported no repair")
			}
			if r := rtk.VerifyFor[agent](); r == nil || !*r {
				t.Fatal("update did not rewrite stale wiring")
			}
			if resyncStaleWiring([]*core.ToolManifest{rtk}, nil) {
				t.Fatal("second update rewrote wiring again")
			}
		})
	}
}

func TestStaleWiringLeavesUpstreamClaudeHook(t *testing.T) {
	const current = "/opt/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	t.Setenv("TOKLESS_TEST", "1")
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	p := util.ClaudeCodePaths().Settings
	mixed := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"rtk hook claude"},{"type":"command","command":"/opt/old/tokless/bin/tokless rtk-hook claude"}]}]}}`
	if err := util.EnsureDir(filepath.Dir(p)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(p, mixed); err != nil {
		t.Fatal(err)
	}
	if !resyncStaleWiring([]*core.ToolManifest{core.GetTool("rtk")}, nil) {
		t.Fatal("owned stale hook not repaired")
	}
	raw, _ := os.ReadFile(p)
	if n := strings.Count(string(raw), "rtk hook claude"); n != 1 {
		t.Fatalf("stale repair changed upstream rtk hook claude: %s", raw)
	}
}

func TestClaudeLegacyHookOutsideBashIsRewrittenInPlace(t *testing.T) {
	const current = "/opt/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	t.Setenv("TOKLESS_TEST", "1")
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	p := util.ClaudeCodePaths().Settings
	legacy := `{"hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"/opt/old/tokless/bin/tokless rtk-hook claude"}]}]}}`
	if err := util.EnsureDir(filepath.Dir(p)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(p, legacy); err != nil {
		t.Fatal(err)
	}
	if ok, err := core.GetTool("rtk").WireFor["claude"](core.RunOpts{}); !ok || err != nil {
		t.Fatalf("wire: ok=%v err=%v", ok, err)
	}
	raw, _ := os.ReadFile(p)
	if n := strings.Count(string(raw), "rtk-hook claude"); n != 1 {
		t.Fatalf("%d tokless claude hooks, want 1: %s", n, raw)
	}
}

// A failed codex re-wire rolls back only what the run added. Owned stale wiring already
// exists, so it must count as pre-wired; canonical verify alone would unwire it on failure.
func TestPreWiredKeepsOwnedStaleRtkWiring(t *testing.T) {
	const current, old = "/opt/tokless/bin/tokless", "/opt/old/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	t.Setenv("TOKLESS_TEST", "1")
	home := withSelHome(t)
	seedAgentInstalled(t, "codex")
	rtk := core.GetTool("rtk")
	if ok, err := rtk.WireFor["codex"](core.RunOpts{}); !ok || err != nil {
		t.Fatalf("wire: ok=%v err=%v", ok, err)
	}
	staleRewrite(t, home, current, old)
	if r := rtk.VerifyFor["codex"](); r == nil || *r {
		t.Fatal("canonical check accepts stale wiring")
	}
	if !preWired(rtk, "codex") {
		t.Fatal("owned stale wiring not counted as pre-wired")
	}
}

// Upstream "rtk hook claude" is not owned, yet it must count as wired so rollback keeps it.
func TestUpstreamClaudeHookCountsAsPreWired(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	withSelHome(t)
	seedAgentInstalled(t, "claude")
	p := util.ClaudeCodePaths().Settings
	upstream := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"rtk hook claude"}]}]}}`
	if err := util.EnsureDir(filepath.Dir(p)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(p, upstream); err != nil {
		t.Fatal(err)
	}
	rtk := core.GetTool("rtk")
	if !toolStillWired(rtk, "claude") && !preWired(rtk, "claude") {
		t.Fatal("upstream rtk hook claude not counted as pre-wired")
	}
}

// A user wrapper that runs rtk-hook zcode is not tokless-owned, so stale repair must skip it.
func TestZcodeForeignWrapperNotOwned(t *testing.T) {
	const current = "/opt/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	t.Setenv("TOKLESS_TEST", "1")
	home := withSelHome(t)
	seedAgentInstalled(t, "zcode")
	rtk := core.GetTool("rtk")
	if ok, err := rtk.WireFor["zcode"](core.RunOpts{}); !ok || err != nil {
		t.Fatalf("wire: ok=%v err=%v", ok, err)
	}
	staleRewrite(t, home, current, "/opt/wrap.sh")
	if rtk.OwnedFor("zcode") {
		t.Fatal("foreign zcode wrapper counted as owned")
	}
}

// A repair that cannot write the canonical command is an error, never a rewrite.
func TestStaleRepairFailureNotCountedAsRewritten(t *testing.T) {
	const current, old = "/opt/tokless/bin/tokless", "/opt/old/tokless/bin/tokless"
	util.PinToklessPersisted(current)
	t.Cleanup(func() { util.PinToklessPersisted("") })
	t.Setenv("TOKLESS_TEST", "1")
	home := withSelHome(t)
	seedAgentInstalled(t, "codex")
	rtk := core.GetTool("rtk")
	if ok, err := rtk.WireFor["codex"](core.RunOpts{}); !ok || err != nil {
		t.Fatalf("wire: ok=%v err=%v", ok, err)
	}
	staleRewrite(t, home, current, old)
	// No pin and no test shortcut: ToklessPersistedAbs finds no binary, yet codex stays detected.
	util.PinToklessPersisted("")
	t.Setenv("TOKLESS_TEST", "")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	rewritten, errs := resyncWiringOpts([]*core.ToolManifest{rtk}, core.RunOpts{Repair: true}, true)
	if len(rewritten) != 0 || errs["rtk"] == nil {
		t.Fatalf("rewritten=%v err=%v, want no rewrite and an error", rewritten, errs["rtk"])
	}
}
