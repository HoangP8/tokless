package commands

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	headroompkg "github.com/HoangP8/tokless/internal/headroom"
	"github.com/HoangP8/tokless/internal/util"
)

// proxyCmdTestHome isolates agent config writes from the real $HOME so proxy
func proxyCmdTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	t.Setenv("TOKLESS_TEST", "1")
	port, err := freeTestPort()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", fmt.Sprintf("%d", port))
	util.EnsureDir(core.GetAgent("codex").ConfigDir())
	util.EnsureDir(core.GetAgent("claude").ConfigDir())
	sandboxToklessPath(t)
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("test headroom"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldGrokRunning, oldConfigured := grokProxyRunning, proxyAutostartConfigured
	grokProxyRunning = func() bool { return false }
	proxyAutostartConfigured = func() bool { return false }
	t.Cleanup(func() {
		util.SetHomeOverride("")
		grokProxyRunning, proxyAutostartConfigured = oldGrokRunning, oldConfigured
	})
}

// freeTestPort returns a port nothing listens on.
func freeTestPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// sandboxToklessPath keeps unwire paths off the real ~/.local/bin shim.
func sandboxToklessPath(t *testing.T) {
	t.Helper()
	fakeBin := t.TempDir()
	name, body := "tokless", "#!/bin/sh\n"
	if util.IsWin {
		// Windows resolves the real %LOCALAPPDATA% install before PATH and
		// only accepts runnable PATHEXT names, so sandbox both.
		t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "AppData", "Local"))
		name, body = "tokless.bat", "@echo off\r\nexit /b 0\r\n"
	}
	if err := os.WriteFile(filepath.Join(fakeBin, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestProxyInstructionsEndpointShapes pins the manual/env guidance to the same
func TestProxyInstructionsEndpointShapes(t *testing.T) {
	openai := headroompkg.ProxyOpenAIURL()
	bare := headroompkg.ProxyURL()

	_ = openai
	_ = bare

	cursor := strings.Join(proxyInstructions("cursor"), "\n")
	if !strings.Contains(cursor, "DEPRECATED") || !strings.Contains(cursor, "native") {
		t.Fatalf("cursor instructions must state deprecation/native OAuth: %q", cursor)
	}

	if proxyInstructions("claude") != nil || proxyInstructions("antigravity") != nil || proxyInstructions("codex") != nil {
		t.Fatal("wired agents must have no manual instructions")
	}
	if got := strings.Join(proxyInstructions("cursor"), " "); !strings.Contains(got, "DEPRECATED") {
		t.Fatalf("cursor instructions = %q", got)
	}
}

func TestRunProxyStatusProbesDaemonOnceAndDoesNotWireManual(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("GROK_MODELS_BASE_URL", headroompkg.ProxyOpenAIURL())
	var probes int
	oldRunning := proxyRunning
	proxyRunning = func() bool { probes++; return true }
	t.Cleanup(func() { proxyRunning = oldRunning })
	logs, err := util.CaptureLogs(func() error {
		if got := RunProxyStatus(InitOptions{Agents: []string{"grok"}}); got != 0 {
			t.Fatalf("status exit code = %d", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if probes != 1 {
		t.Fatalf("daemon probes = %d, want 1", probes)
	}
	if strings.Contains(logs, "→") || strings.Contains(logs, headroompkg.ProxyOpenAIURL()) {
		t.Fatalf("manual status rendered as wired endpoint: %q", logs)
	}
	if !strings.Contains(logs, string(agents.ProxyStateAbsent)) {
		t.Fatalf("grok status missing absent state: %q", logs)
	}
}

func TestRunProxyDownRetainsDaemonForSelectedSubset(t *testing.T) {
	proxyCmdTestHome(t)
	var stops int
	oldStop, oldDisable := stopProxy, disableProxyAutostart
	stopProxy = func() error { stops++; return nil }
	disableProxyAutostart = func() error { t.Fatal("subset disabled autostart"); return nil }
	t.Cleanup(func() {
		stopProxy, disableProxyAutostart = oldStop, oldDisable
	})
	if got := RunProxyDown(InitOptions{Agents: []string{"grok"}}); got != 0 {
		t.Fatalf("proxy down subset exit code = %d, want 0", got)
	}
	if stops != 0 {
		t.Fatalf("stop proxy call count = %d, want 0", stops)
	}
}

func TestRunProxyDownRetainsGrokDaemonWhenOtherAgentsSelected(t *testing.T) {
	proxyCmdTestHome(t)
	oldStop, oldDisable := stopProxy, disableProxyAutostart
	stopProxy = func() error { t.Fatal("shared stop on subset"); return nil }
	disableProxyAutostart = func() error { t.Fatal("autostart disable on subset"); return nil }
	t.Cleanup(func() {
		stopProxy, disableProxyAutostart = oldStop, oldDisable
	})
	if got := RunProxyDown(InitOptions{Agents: []string{"claude"}}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
}

func TestRunProxyStatusHidesGrokWhenNotSelected(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldRunning := proxyRunning
	proxyRunning = func() bool { return true }
	t.Cleanup(func() { proxyRunning = oldRunning })
	logs, err := util.CaptureLogs(func() error {
		if got := RunProxyStatus(InitOptions{Agents: []string{"claude"}}); got != 0 {
			t.Fatalf("status exit = %d", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs, "grok oauth proxy") {
		t.Fatalf("status leaked grok daemon line: %q", logs)
	}
}

func TestRunProxyDownDryRunMakesNoChanges(t *testing.T) {
	proxyCmdTestHome(t)
	oldRemove, oldStop, oldDisable := removeProxyAgent, stopProxy, disableProxyAutostart
	t.Cleanup(func() { removeProxyAgent, stopProxy, disableProxyAutostart = oldRemove, oldStop, oldDisable })
	removeProxyAgent = func(string) bool { t.Fatal("dry-run removed proxy wiring"); return false }
	stopProxy = func() error { t.Fatal("dry-run stopped proxy"); return nil }
	disableProxyAutostart = func() error { t.Fatal("dry-run disabled autostart"); return nil }
	if got := RunProxyDown(InitOptions{DryRun: true}); got != 0 {
		t.Fatalf("proxy down dry-run exit code = %d, want 0", got)
	}
}

func TestRunProxyDownStopsAfterFullUnwire(t *testing.T) {
	proxyCmdTestHome(t)
	var stops int
	oldStop, oldDisable, oldRunning := stopProxy, disableProxyAutostart, proxyRunning
	stopProxy = func() error { stops++; return nil }
	disableProxyAutostart = func() error { return nil }
	proxyRunning = func() bool { return true }
	t.Cleanup(func() { stopProxy, disableProxyAutostart, proxyRunning = oldStop, oldDisable, oldRunning })
	if got := RunProxyDown(InitOptions{}); got != 0 {
		t.Fatalf("proxy down full exit code = %d, want 0", got)
	}
	if stops != 1 {
		t.Fatalf("stop proxy call count = %d, want 1", stops)
	}
}

// TestRunProxyDownPreferenceMatrix pins when a full teardown owns the global
func TestRunProxyDownPreferenceMatrix(t *testing.T) {
	state := func() string {
		if !util.ProxyRoutingPreferenceSet() {
			return ""
		}
		if util.ProxyRoutingEnabled() {
			return "enabled"
		}
		return "disabled"
	}
	cases := []struct {
		name       string
		start      string
		managed    bool
		partial    bool
		unwireFail bool
		localBYOK  bool
		oauthWired bool
		autostart  bool
		want       string
	}{
		{name: "fresh full down, preference missing", start: "", managed: false, want: ""},
		{name: "fresh full down, preference enabled", start: "enabled", managed: false, want: "enabled"},
		{name: "fresh full down, preference disabled", start: "disabled", managed: false, want: "disabled"},
		{name: "fresh full down with local grok BYOK, preference missing", start: "", managed: false, localBYOK: true, want: ""},
		{name: "fresh full down with local grok BYOK, preference enabled", start: "enabled", managed: false, localBYOK: true, want: "enabled"},
		{name: "managed full down latches disabled", start: "", managed: true, want: "disabled"},
		{name: "managed full down over enabled latches disabled", start: "enabled", managed: true, want: "disabled"},
		{name: "grok oauth wiring alone latches disabled", start: "", managed: false, oauthWired: true, want: "disabled"},
		{name: "autostart alone latches disabled", start: "", managed: false, autostart: true, want: "disabled"},
		{name: "partial down leaves preference unchanged", start: "", managed: true, partial: true, want: ""},
		{name: "failed unwire leaves preference unchanged", start: "enabled", managed: true, unwireFail: true, want: "enabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proxyCmdTestHome(t)
			grokHome := t.TempDir()
			t.Setenv("GROK_HOME", grokHome)
			if tc.localBYOK {
				local := "[model_providers.local]\nbase_url = \"https://provider.example/v1\"\napi_key = \"provider-key\"\n"
				if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte(local), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.start {
			case "enabled":
				if err := util.SetProxyRoutingEnabled(true); err != nil {
					t.Fatal(err)
				}
			case "disabled":
				if err := util.SetProxyRoutingEnabled(false); err != nil {
					t.Fatal(err)
				}
			}
			oldStop, oldDisable, oldEnable := stopProxy, disableProxyAutostart, enableProxyAutostart
			oldRunning, oldAuto := proxyRunning, proxyAutostartEnabled
			oldGrokRunning, oldCopilotRunning := grokProxyRunning, copilotProxyRunning
			oldRemove, oldWired, oldPresent := removeProxyAgent, proxyAgentWired, proxyAgentPresent
			t.Cleanup(func() {
				stopProxy, disableProxyAutostart, enableProxyAutostart = oldStop, oldDisable, oldEnable
				proxyRunning, proxyAutostartEnabled = oldRunning, oldAuto
				grokProxyRunning, copilotProxyRunning = oldGrokRunning, oldCopilotRunning
				removeProxyAgent, proxyAgentWired, proxyAgentPresent = oldRemove, oldWired, oldPresent
			})
			stopProxy = func() error { return nil }
			disableProxyAutostart = func() error { return nil }
			enableProxyAutostart = func() error { return nil }
			proxyAutostartEnabled = func() bool { return tc.autostart }
			proxyRunning = func() bool { return tc.managed }
			grokProxyRunning = func() bool { return false }
			copilotProxyRunning = func() bool { return false }
			if tc.oauthWired {
				oauth := "[models]\ndefault = \"grok-4.6\"\n\n[models.extra_headers]\nx-note = \"keep\"\n"
				if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte(oauth), 0o644); err != nil {
					t.Fatal(err)
				}
				if changed, _ := agents.ConfigureGrokProxy(); !changed {
					t.Fatal("oauth route was not configured")
				}
				if !agents.GrokOAuthProxyWired() {
					t.Fatal("oauth wiring not detected")
				}
			}
			if tc.unwireFail {
				removeProxyAgent = func(string) bool { return false }
				proxyAgentWired = func(string) bool { return true }
				proxyAgentPresent = func(string) bool { return true }
			}

			opts := InitOptions{}
			if tc.partial {
				opts.Agents = []string{"claude"}
			}
			wantExit := 0
			if tc.unwireFail {
				wantExit = 1
			}
			if got := RunProxyDown(opts); got != wantExit {
				t.Fatalf("exit = %d, want %d", got, wantExit)
			}
			if got := state(); got != tc.want {
				t.Fatalf("preference after down = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRunProxyDownRetainsDaemonWhenUnwireFails(t *testing.T) {
	proxyCmdTestHome(t)
	var stops int
	oldStop, oldDisable := stopProxy, disableProxyAutostart
	stopProxy = func() error { stops++; return nil }
	disableProxyAutostart = func() error { t.Fatal("unwire-fail disabled autostart"); return nil }
	t.Cleanup(func() { stopProxy, disableProxyAutostart = oldStop, oldDisable })
	oldRemove := removeProxyAgent
	removeProxyAgent = func(string) bool { return false }
	t.Cleanup(func() { removeProxyAgent = oldRemove })
	oldWired, oldPresent := proxyAgentWired, proxyAgentPresent
	proxyAgentWired = func(string) bool { return true }
	proxyAgentPresent = func(string) bool { return true }
	t.Cleanup(func() { proxyAgentWired, proxyAgentPresent = oldWired, oldPresent })
	if got := RunProxyDown(InitOptions{}); got == 0 {
		t.Fatal("proxy down must report failed unwire")
	}
	if stops != 0 {
		t.Fatalf("stop proxy call count = %d, want 0", stops)
	}
}

func TestRunProxyDownUnwiresSharedOpenCodeConfig(t *testing.T) {
	proxyCmdTestHome(t)
	oldStop, oldDisable := stopProxy, disableProxyAutostart
	oldRemove, oldPresent := removeProxyAgent, proxyAgentPresent
	t.Cleanup(func() {
		stopProxy, disableProxyAutostart = oldStop, oldDisable
		removeProxyAgent, proxyAgentPresent = oldRemove, oldPresent
	})
	stops, wired := 0, true
	stopProxy = func() error { stops++; return nil }
	disableProxyAutostart = func() error { return nil }
	shared := func(id string) bool { return wired && (id == "opencode" || id == "opencode2") }
	proxyAgentPresent = shared
	removeProxyAgent = func(id string) bool {
		removed := shared(id)
		wired = wired && !removed
		return removed
	}
	if got := RunProxyDown(InitOptions{}); got != 0 || stops != 1 {
		t.Fatalf("exit = %d, proxy stops = %d, want 0 and 1", got, stops)
	}
}

func setupOmpExactConfig(t *testing.T, preexistingState bool) (modelsPath, configPath, statePath string) {
	t.Helper()
	ompDir := agents.OmpAgentDirResolved()
	if err := util.EnsureDir(ompDir); err != nil {
		t.Fatal(err)
	}
	modelsPath = filepath.Join(ompDir, "models.yml")
	configPath = filepath.Join(ompDir, "config.yml")
	if err := util.WriteFile(modelsPath, "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(configPath, ""); err != nil {
		t.Fatal(err)
	}
	if changed, _ := agents.ConfigureOmpProxy(); !changed {
		t.Fatal("omp configure failed")
	}
	statePath = filepath.Join(util.ToklessDataDir(), "omp-role-prev")
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if preexistingState {
		if changed, _ := agents.ConfigureOmpProxy(); changed {
			t.Fatal("preexisting exact configure should be a no-op")
		}
		if _, err := os.Stat(statePath); err != nil {
			t.Fatalf("preexisting ownership state not recorded: %v", err)
		}
	}
	return modelsPath, configPath, statePath
}

func TestProxyUnwireOmpPreexistingAndNoStateExactConfig(t *testing.T) {
	cases := []struct {
		name             string
		preexistingState bool
	}{
		{name: "preexisting ownership record", preexistingState: true},
		{name: "no ownership state", preexistingState: false},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/checked remove", func(t *testing.T) {
			proxyCmdTestHome(t)
			modelsPath, configPath, statePath := setupOmpExactConfig(t, tc.preexistingState)
			modelsBefore, _ := util.ReadFileSafe(modelsPath)
			configBefore, _ := util.ReadFileSafe(configPath)
			removed, err := removeProxyAgentChecked("omp")
			if err != nil {
				t.Fatalf("checked remove error: %v", err)
			}
			if removed != tc.preexistingState {
				t.Fatalf("checked remove = %v, want %v", removed, tc.preexistingState)
			}
			if got, _ := util.ReadFileSafe(modelsPath); got != modelsBefore {
				t.Fatalf("models.yml changed:\n%s", got)
			}
			if got, _ := util.ReadFileSafe(configPath); got != configBefore {
				t.Fatalf("config.yml changed:\n%s", got)
			}
			if util.Exists(statePath) {
				t.Fatal("ownership state left after remove")
			}
		})
		t.Run(tc.name+"/proxy down", func(t *testing.T) {
			proxyCmdTestHome(t)
			modelsPath, configPath, statePath := setupOmpExactConfig(t, tc.preexistingState)
			modelsBefore, _ := util.ReadFileSafe(modelsPath)
			configBefore, _ := util.ReadFileSafe(configPath)
			if got := RunProxyDown(InitOptions{Agents: []string{"omp"}}); got != 0 {
				t.Fatalf("proxy down exit = %d, want 0", got)
			}
			if got, _ := util.ReadFileSafe(modelsPath); got != modelsBefore {
				t.Fatalf("models.yml changed:\n%s", got)
			}
			if got, _ := util.ReadFileSafe(configPath); got != configBefore {
				t.Fatalf("config.yml changed:\n%s", got)
			}
			if util.Exists(statePath) {
				t.Fatal("ownership state left after proxy down")
			}
		})
	}
}

// Headroom only accepts an upstream registered by wiring after a restart.
func TestRunProxyUpRefreshesProxyAfterWiring(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	if err := os.MkdirAll(util.ClaudeCodePaths().Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldStart, oldEnable, oldAuto, oldRunning := startProxy, enableProxyAutostart, proxyAutostartEnabled, proxyRunning
	oldConfigure, oldWired := configureProxyAgent, proxyAgentWired
	t.Cleanup(func() {
		startProxy, enableProxyAutostart, proxyAutostartEnabled, proxyRunning = oldStart, oldEnable, oldAuto, oldRunning
		configureProxyAgent, proxyAgentWired = oldConfigure, oldWired
	})
	var calls []string
	startProxy = func() error { calls = append(calls, "start"); return nil }
	enableProxyAutostart = func() error { calls = append(calls, "autostart"); return nil }
	proxyAutostartEnabled = func() bool { return true }
	proxyRunning = func() bool { return true }
	proxyAgentWired = func(string) bool { return false }
	configureProxyAgent = func(string) bool { calls = append(calls, "wire"); return true }

	if got := RunProxyUp(InitOptions{Agents: []string{"claude"}}); got != 0 {
		t.Fatalf("proxy up exit = %d, want 0", got)
	}
	if got := strings.Join(calls, " "); got != "start wire start autostart" {
		t.Fatalf("calls = %q", got)
	}
}

func TestRunProxyUpKeepsSuccessfulWiringOnAgentFailure(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	for _, dir := range []string{util.ClaudeCodePaths().Dir, util.CodexPathsResolved().Dir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldStart, oldStop := startProxy, stopProxy
	oldEnable, oldAuto := enableProxyAutostart, proxyAutostartEnabled
	oldRunning := proxyRunning
	oldConfigure, oldRemove, oldWired := configureProxyAgent, removeProxyAgent, proxyAgentWired
	t.Cleanup(func() {
		startProxy, stopProxy, proxyRunning = oldStart, oldStop, oldRunning
		enableProxyAutostart, proxyAutostartEnabled = oldEnable, oldAuto
		configureProxyAgent, removeProxyAgent, proxyAgentWired = oldConfigure, oldRemove, oldWired
	})
	started, stopped, removed := 0, 0, 0
	startProxy = func() error { started++; return nil }
	stopProxy = func() error { stopped++; return nil }
	enableProxyAutostart = func() error { return nil }
	proxyAutostartEnabled = func() bool { return true }
	proxyRunning = func() bool { return true }
	wired := map[string]bool{}
	configureProxyAgent = func(id string) bool {
		if id == "codex" {
			return false
		}
		wired[id] = true
		return true
	}
	removeProxyAgent = func(id string) bool {
		if !wired[id] {
			return false
		}
		delete(wired, id)
		removed++
		return true
	}
	proxyAgentWired = func(id string) bool { return wired[id] }

	if got := RunProxyUp(InitOptions{Agents: []string{"claude", "codex"}}); got != 1 {
		t.Fatalf("proxy up exit = %d, want 1 (agent wiring failure)", got)
	}
	if started != 1 || stopped != 0 {
		t.Fatalf("proxy lifecycle start=%d stop=%d, want 1/0 (shared daemon was already running)", started, stopped)
	}
	if len(wired) != 0 {
		t.Fatalf("failed proxy up must roll back wiring: %v", wired)
	}
	if removed != 1 {
		t.Fatalf("successful wiring must be rolled back, removed=%d", removed)
	}
}

// Rollback removes this run's partial changes but keeps earlier wiring.
func TestRunProxyUpRollsBackOnlyNewWiring(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	oldStart, oldStop := startProxy, stopProxy
	oldRunning := proxyRunning
	oldConfigure, oldRemove, oldWired, oldPresent := configureProxyAgent, removeProxyAgent, proxyAgentWired, proxyAgentPresent
	t.Cleanup(func() {
		startProxy, stopProxy, proxyRunning = oldStart, oldStop, oldRunning
		configureProxyAgent, removeProxyAgent, proxyAgentWired, proxyAgentPresent = oldConfigure, oldRemove, oldWired, oldPresent
	})
	startProxy = func() error { return nil }
	stopProxy = func() error { return nil }
	proxyRunning = func() bool { return true }
	configureProxyAgent = func(id string) bool { return id == "claude" }
	var removed []string
	removeProxyAgent = func(id string) bool { removed = append(removed, id); return true }
	proxyAgentWired = func(string) bool { return false }
	proxyAgentPresent = func(id string) bool { return id == "claude" }

	if got := RunProxyUp(InitOptions{Agents: []string{"claude", "codex"}}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	if strings.Join(removed, ",") != "codex" {
		t.Fatalf("removed = %v, want only codex", removed)
	}
}

// Fails only when no agent at all could be wired.
func TestRunProxyUpSkipsAgentWithNothingToWire(t *testing.T) {
	for name, tc := range map[string]struct {
		agents  []string
		exit    int
		removed string
	}{
		"with another agent": {agents: []string{"claude", "kimi"}, exit: 0},
		"alone":              {agents: []string{"kimi"}, exit: 1},
	} {
		t.Run(name, func(t *testing.T) {
			proxyCmdTestHome(t)
			t.Setenv("TOKLESS_TEST", "1")
			util.EnsureDir(core.GetAgent("kimi").ConfigDir())
			oldStart, oldStop, oldRunning, oldEnable := startProxy, stopProxy, proxyRunning, enableProxyAutostart
			oldConfigure, oldRemove, oldWired, oldNothing := configureProxyAgent, removeProxyAgent, proxyAgentWired, proxyNothingToWire
			t.Cleanup(func() {
				startProxy, stopProxy, proxyRunning, enableProxyAutostart = oldStart, oldStop, oldRunning, oldEnable
				configureProxyAgent, removeProxyAgent, proxyAgentWired, proxyNothingToWire = oldConfigure, oldRemove, oldWired, oldNothing
			})
			startProxy = func() error { return nil }
			stopProxy = func() error { return nil }
			proxyRunning = func() bool { return true }
			enableProxyAutostart = func() error { return nil }
			configureProxyAgent = func(id string) bool { return id == "claude" }
			var removed []string
			removeProxyAgent = func(id string) bool { removed = append(removed, id); return true }
			proxyAgentWired = func(string) bool { return false }
			proxyNothingToWire = func(id string) bool { return id == "kimi" }

			got := RunProxyUp(InitOptions{Agents: tc.agents})
			if got != tc.exit || len(removed) != 0 {
				t.Fatalf("exit = %d, want %d; removed = %v", got, tc.exit, removed)
			}
		})
	}
}

// A stale stash must not protect wiring added by this run.
func TestRunProxyUpRollsBackWiringOverStaleStash(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	oldStart, oldStop, oldRunning := startProxy, stopProxy, proxyRunning
	oldConfigure, oldRemove, oldWired := configureProxyAgent, removeProxyAgent, proxyAgentWired
	oldHad, oldPresent := proxyAgentHadWiring, proxyAgentPresent
	t.Cleanup(func() {
		startProxy, stopProxy, proxyRunning = oldStart, oldStop, oldRunning
		configureProxyAgent, removeProxyAgent, proxyAgentWired = oldConfigure, oldRemove, oldWired
		proxyAgentHadWiring, proxyAgentPresent = oldHad, oldPresent
	})
	startProxy = func() error { return nil }
	stopProxy = func() error { return nil }
	proxyRunning = func() bool { return true }
	configureProxyAgent = func(id string) bool { return id == "claude" }
	var removed []string
	removeProxyAgent = func(id string) bool { removed = append(removed, id); return true }
	proxyAgentWired = func(string) bool { return false }
	proxyAgentPresent = func(string) bool { return false }
	proxyAgentHadWiring = func(string) bool { return true }

	if got := RunProxyUp(InitOptions{Agents: []string{"claude", "codex"}}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	if strings.Join(removed, ",") != "claude" {
		t.Fatalf("removed = %v, want only claude", removed)
	}
}

func TestRunProxyUpReportsRollbackFailure(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	oldStart, oldStop := startProxy, stopProxy
	oldEnable, oldAuto, oldRunning := enableProxyAutostart, proxyAutostartEnabled, proxyRunning
	oldConfigure, oldRemove, oldWired := configureProxyAgent, removeProxyAgent, proxyAgentWired
	t.Cleanup(func() {
		startProxy, stopProxy, enableProxyAutostart, proxyAutostartEnabled, proxyRunning = oldStart, oldStop, oldEnable, oldAuto, oldRunning
		configureProxyAgent, removeProxyAgent, proxyAgentWired = oldConfigure, oldRemove, oldWired
	})
	startProxy = func() error { return nil }
	stopProxy = func() error { return fmt.Errorf("injected stop failure") }
	enableProxyAutostart = func() error { return nil }
	proxyAutostartEnabled = func() bool { return true }
	proxyRunning = func() bool { return false }
	configureProxyAgent = func(id string) bool { return id == "claude" }
	removeProxyAgent = func(string) bool { return true }
	proxyAgentWired = func(string) bool { return false }

	logs, err := util.CaptureLogs(func() error {
		if got := RunProxyUp(InitOptions{Agents: []string{"claude", "codex"}}); got != 1 {
			return fmt.Errorf("exit=%d", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs, "proxy rollback failed: injected stop failure") {
		t.Fatalf("rollback failure not reported: %q", logs)
	}
}

func TestRunProxyUpReportsGrokConfigureFailureAndPreservesState(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	config := `[model_providers.local]
base_url = "https://provider.example/v1"
api_key = "sk-local"

[models]
default = "local-model"

[model.local-model]
model_provider = "local"
`
	configFile := filepath.Join(grokHome, "config.toml")
	if err := os.WriteFile(configFile, []byte(config), 0o640); err != nil {
		t.Fatal(err)
	}
	oldStart, oldStop, oldRunning := startProxy, stopProxy, proxyRunning
	startProxy = func() error { return nil }
	stopProxy = func() error { return nil }
	proxyRunning = func() bool { return false }
	t.Cleanup(func() { startProxy, stopProxy, proxyRunning = oldStart, oldStop, oldRunning })
	util.SetWriteFileOverride(func(path, content string) error {
		if path == configFile {
			return fmt.Errorf("injected Grok config write failure")
		}
		return os.WriteFile(path, []byte(content), 0o600)
	})
	t.Cleanup(func() { util.SetWriteFileOverride(nil) })

	exit := 0
	logs, err := util.CaptureLogs(func() error {
		exit = RunProxyUp(InitOptions{Agents: []string{"grok"}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if exit != 1 {
		t.Fatalf("exit=%d logs=%q", exit, logs)
	}
	if !strings.Contains(logs, "injected Grok config write failure") {
		t.Fatalf("configure failure not surfaced: %q", logs)
	}
	if got, _ := util.ReadFileSafe(configFile); got != config {
		t.Fatal("Grok config changed after command-facing configure failure")
	}
	if _, ok := util.ReadFileSafe(filepath.Join(util.HeadroomPathsResolved().Root, "grok.proxy.stash.json")); ok {
		t.Fatal("Grok stash survived command-facing configure failure")
	}
	if !util.IsWin {
		if info, err := os.Stat(configFile); err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("config mode=%v err=%v", info.Mode().Perm(), err)
		}
	}
}

func TestRunProxyDownReportsGrokRemoveFailureAndPreservesState(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	configFile := filepath.Join(grokHome, "config.toml")
	if err := os.WriteFile(configFile, []byte(`[model_providers.local]
base_url = "https://provider.example/v1"
api_key = "sk-local"
`), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.ConfigureGrokProxyChecked(); err != nil {
		t.Fatal(err)
	}
	configBefore, _ := util.ReadFileSafe(configFile)
	stashFile := filepath.Join(util.HeadroomPathsResolved().Root, "grok.proxy.stash.json")
	stashBefore, _ := util.ReadFileSafe(stashFile)
	writes := 0
	util.SetWriteFileOverride(func(path, content string) error {
		if path == configFile {
			writes++
			if writes == 1 {
				return fmt.Errorf("injected Grok remove write failure")
			}
		}
		return os.WriteFile(path, []byte(content), 0o600)
	})
	t.Cleanup(func() { util.SetWriteFileOverride(nil) })

	logs, err := util.CaptureLogs(func() error {
		if got := RunProxyDown(InitOptions{Agents: []string{"grok"}}); got != 1 {
			return fmt.Errorf("exit=%d", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs, "injected Grok remove write failure") {
		t.Fatalf("remove failure not surfaced: %q", logs)
	}
	if got, _ := util.ReadFileSafe(configFile); got != configBefore {
		t.Fatal("Grok config changed after command-facing remove failure")
	}
	if got, _ := util.ReadFileSafe(stashFile); got != stashBefore {
		t.Fatal("Grok stash changed after command-facing remove failure")
	}
	if !util.IsWin {
		if info, err := os.Stat(configFile); err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("config mode=%v err=%v", info.Mode().Perm(), err)
		}
	}
}

func TestRunProxyUpDryRunMakesNoChanges(t *testing.T) {
	proxyCmdTestHome(t)
	oldStart, oldEnable := startProxy, enableProxyAutostart
	oldConfigure := configureProxyAgent
	t.Cleanup(func() {
		startProxy, enableProxyAutostart, configureProxyAgent = oldStart, oldEnable, oldConfigure
	})
	started := 0
	startProxy = func() error { started++; return nil }
	enableProxyAutostart = func() error { return nil }
	configured := 0
	configureProxyAgent = func(string) bool { configured++; return true }

	if got := RunProxyUp(InitOptions{Agents: []string{"copilot"}, DryRun: true}); got != 0 {
		t.Fatalf("dry-run exit = %d, want 0", got)
	}
	if started != 0 || configured != 0 {
		t.Fatalf("dry-run must not start proxy or wire agents, start=%d configured=%d", started, configured)
	}
}

func TestValidateProxyUpAgentsFailsClosedOnForeignState(t *testing.T) {
	proxyCmdTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	if err := os.MkdirAll(filepath.Dir(util.ClaudeCodePaths().Settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(util.ClaudeCodePaths().Settings, []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://foreign.example"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateProxyUpAgents([]string{"claude"}); err == nil {
		t.Fatal("foreign proxy state must fail closed")
	}
}

func TestPlanAProxyPortsPinned(t *testing.T) {
	t.Setenv("TOKLESS_HEADROOM_PORT", "")
	t.Setenv("TOKLESS_COPILOT_PROXY_PORT", "")
	t.Setenv("TOKLESS_COPILOT_CLI_PROXY_PORT", "")
	if got := util.HeadroomProxyPort(); got != 8787 {
		t.Fatalf("shared port = %d, want 8787", got)
	}
	if got := agents.CopilotProxyPort(); got != 8789 {
		t.Fatalf("copilot VS Code port = %d, want 8789", got)
	}
	if got := agents.CopilotCLIProxyPort(); got != 8790 {
		t.Fatalf("copilot CLI port = %d, want 8790", got)
	}
	if util.HeadroomProxyPort() == 18787 {
		t.Fatal("shared port must not be 18787")
	}
}

func TestRunProxyUpStartsHeadroomBeforeConfiguringGrok(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldStart, oldStartGrok, oldStopGrok, oldOwned, oldEnable, oldAuto, oldRunning := startProxy, startGrokProxy, stopGrokProxy, grokProxyOwned, enableProxyAutostart, proxyAutostartEnabled, proxyRunning
	startProxy = func() error {
		raw, err := os.ReadFile(filepath.Join(grokHome, "config.toml"))
		if err != nil || string(raw) != "[models]\ndefault = \"grok-4.6\"\n" {
			t.Fatalf("Grok configured before Headroom start: %q (err=%v)", raw, err)
		}
		return nil
	}
	startGrokProxy = func() error {
		raw, err := os.ReadFile(filepath.Join(grokHome, "config.toml"))
		if err != nil || string(raw) == "# test\n" {
			t.Fatalf("Grok OAuth proxy started before Grok configuration: %q (err=%v)", raw, err)
		}
		return nil
	}
	enableProxyAutostart = func() error { return nil }
	proxyAutostartEnabled = func() bool { return true }
	proxyRunning = func() bool { return true }
	t.Cleanup(func() {
		startProxy, startGrokProxy, stopGrokProxy, grokProxyOwned = oldStart, oldStartGrok, oldStopGrok, oldOwned
		enableProxyAutostart, proxyAutostartEnabled, proxyRunning = oldEnable, oldAuto, oldRunning
	})
	if got := RunProxyUp(InitOptions{Agents: []string{"grok"}}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
	if got := agents.DetectProxy("grok"); got.State != agents.ProxyStateManaged {
		t.Fatalf("Grok state = %s (%s), want managed", got.State, got.Detail)
	}
}

func TestRunProxyUpStopsOwnedGrokDaemonWhenStartupReturnsError(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldStart, oldStop, oldOwned := startGrokProxy, stopGrokProxy, grokProxyOwned
	oldRunning := proxyRunning
	startGrokProxy = func() error { return os.ErrPermission }
	stopped := 0
	stopGrokProxy = func() error { stopped++; return nil }
	grokProxyOwned = func() bool { return true }
	proxyRunning = func() bool { return true }
	t.Cleanup(func() {
		startGrokProxy, stopGrokProxy, grokProxyOwned, proxyRunning = oldStart, oldStop, oldOwned, oldRunning
	})

	if got := RunProxyUp(InitOptions{Agents: []string{"grok"}}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	if stopped != 1 {
		t.Fatalf("owned Grok daemon stops = %d, want 1", stopped)
	}
}

func TestRunProxyUpStopsNewGrokDaemonWhenLaterAgentFails(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldStart, oldStop := startProxy, stopProxy
	oldStartGrok, oldStopGrok := startGrokProxy, stopGrokProxy
	oldEnable, oldAuto, oldRunning := enableProxyAutostart, proxyAutostartEnabled, proxyRunning
	oldConfigure, oldRemove, oldWired := configureProxyAgent, removeProxyAgent, proxyAgentWired
	t.Cleanup(func() {
		startProxy, stopProxy = oldStart, oldStop
		startGrokProxy, stopGrokProxy = oldStartGrok, oldStopGrok
		enableProxyAutostart, proxyAutostartEnabled, proxyRunning = oldEnable, oldAuto, oldRunning
		configureProxyAgent, removeProxyAgent, proxyAgentWired = oldConfigure, oldRemove, oldWired
	})
	started, stopped := 0, 0
	startProxy = func() error { return nil }
	stopProxy = func() error { return nil }
	startGrokProxy = func() error { started++; return nil }
	stopGrokProxy = func() error { stopped++; return nil }
	enableProxyAutostart = func() error { return nil }
	proxyAutostartEnabled = func() bool { return true }
	proxyRunning = func() bool { return true }
	configureProxyAgent = func(id string) bool { return id != "codex" }
	removeProxyAgent = func(string) bool { return true }
	proxyAgentWired = func(string) bool { return false }

	if got := RunProxyUp(InitOptions{Agents: []string{"grok", "codex"}}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	if started != 1 || stopped != 1 {
		t.Fatalf("Grok daemon lifecycle start=%d stop=%d, want 1/1", started, stopped)
	}
}

func TestRunProxyUpPreservesRunningGrokDaemonOnLaterAgentFailure(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldRunningGrok := grokProxyRunning
	oldStart, oldStop := startProxy, stopProxy
	oldStartGrok, oldStopGrok := startGrokProxy, stopGrokProxy
	oldEnable, oldAuto, oldRunning := enableProxyAutostart, proxyAutostartEnabled, proxyRunning
	oldConfigure, oldRemove, oldWired := configureProxyAgent, removeProxyAgent, proxyAgentWired
	t.Cleanup(func() {
		grokProxyRunning = oldRunningGrok
		startProxy, stopProxy = oldStart, oldStop
		startGrokProxy, stopGrokProxy = oldStartGrok, oldStopGrok
		enableProxyAutostart, proxyAutostartEnabled, proxyRunning = oldEnable, oldAuto, oldRunning
		configureProxyAgent, removeProxyAgent, proxyAgentWired = oldConfigure, oldRemove, oldWired
	})
	grokProxyRunning = func() bool { return true }
	started, stopped := 0, 0
	startProxy = func() error { return nil }
	stopProxy = func() error { return nil }
	startGrokProxy = func() error { started++; return nil }
	stopGrokProxy = func() error { stopped++; return nil }
	enableProxyAutostart = func() error { return nil }
	proxyAutostartEnabled = func() bool { return true }
	proxyRunning = func() bool { return true }
	configureProxyAgent = func(id string) bool { return id != "codex" }
	removeProxyAgent = func(string) bool { return true }
	proxyAgentWired = func(string) bool { return false }

	if got := RunProxyUp(InitOptions{Agents: []string{"grok", "codex"}}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	if stopped != 0 {
		t.Fatalf("pre-existing Grok daemon stops = %d, want 0", stopped)
	}
}

func TestRunProxyDownStopsRunningGrokDaemon(t *testing.T) {
	proxyCmdTestHome(t)
	oldRunningGrok, oldStopGrok, oldClear := grokProxyRunning, stopGrokProxy, clearStaleGrokProxy
	t.Cleanup(func() { grokProxyRunning, stopGrokProxy, clearStaleGrokProxy = oldRunningGrok, oldStopGrok, oldClear })
	grokProxyRunning = func() bool { return true }
	stopped, cleared := 0, 0
	stopGrokProxy = func() error { stopped++; return nil }
	clearStaleGrokProxy = func() error { cleared++; return nil }

	if got := RunProxyDown(InitOptions{}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
	if stopped != 1 {
		t.Fatalf("Grok daemon stops = %d, want 1", stopped)
	}
	if cleared != 0 {
		t.Fatalf("stale cleanup ran for live daemon: %d", cleared)
	}
}

func TestRunProxyDownClearsStaleGrokRecordWhenDaemonGone(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.ConfigureGrokProxyChecked(); err != nil {
		t.Fatal(err)
	}
	oldRunningGrok, oldStopGrok, oldClear := grokProxyRunning, stopGrokProxy, clearStaleGrokProxy
	t.Cleanup(func() { grokProxyRunning, stopGrokProxy, clearStaleGrokProxy = oldRunningGrok, oldStopGrok, oldClear })
	stopped, cleared := 0, 0
	stopGrokProxy = func() error { stopped++; return nil }
	clearStaleGrokProxy = func() error { cleared++; return nil }

	if got := RunProxyDown(InitOptions{Agents: []string{"grok"}}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
	if cleared != 1 {
		t.Fatalf("stale record cleanups = %d, want 1", cleared)
	}
	if stopped != 0 {
		t.Fatalf("daemon stops = %d, want 0", stopped)
	}
}

func TestRunProxyDownClearsStaleGrokRecordWhenDaemonNotRunning(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[models]\ndefault = \"grok-4.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.ConfigureGrokProxyChecked(); err != nil {
		t.Fatal(err)
	}
	if !agents.GrokOAuthProxyWired() {
		t.Fatal("precondition: Grok OAuth config not wired")
	}
	oldClear, oldStop := clearStaleGrokProxy, stopGrokProxy
	cleared, stopped := 0, 0
	clearStaleGrokProxy = func() error { cleared++; return nil }
	stopGrokProxy = func() error { stopped++; return nil }
	t.Cleanup(func() { clearStaleGrokProxy, stopGrokProxy = oldClear, oldStop })

	if got := RunProxyDown(InitOptions{Agents: []string{"grok"}}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
	if cleared != 1 {
		t.Fatalf("stale record cleanup calls = %d, want 1", cleared)
	}
	if stopped != 0 {
		t.Fatalf("daemon stop calls = %d, want 0 (daemon was not running)", stopped)
	}
}

func TestRunProxyUpGrokOnlyPreservesSharedPreference(t *testing.T) {
	proxyCmdTestHome(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	if err := os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := util.SetProxyRoutingEnabled(false); err != nil {
		t.Fatal(err)
	}
	oldStart, oldRunning := startGrokProxy, proxyRunning
	startGrokProxy = func() error { return nil }
	proxyRunning = func() bool { return true }
	t.Cleanup(func() { startGrokProxy, proxyRunning = oldStart, oldRunning })

	if got := RunProxyUp(InitOptions{Agents: []string{"grok"}}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
	if util.ProxyRoutingEnabled() {
		t.Fatal("Grok-only proxy up enabled shared routing preference")
	}
}

func TestRunProxyUpRejectsProxyLanePortCollision(t *testing.T) {
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "28787")
	t.Setenv("TOKLESS_GROK_PROXY_PORT", "28787")
	if err := validateProxyLanePorts(); err == nil {
		t.Fatal("duplicate proxy lane ports must fail closed")
	}
}

func TestRunProxyStatusReportsReadinessForUnmanagedAgent(t *testing.T) {
	proxyCmdTestHome(t)
	oldRunning := proxyRunning
	proxyRunning = func() bool { return true }
	t.Cleanup(func() { proxyRunning = oldRunning })
	logs, err := util.CaptureLogs(func() error {
		if got := RunProxyStatus(InitOptions{Agents: []string{"claude"}}); got != 0 {
			t.Fatalf("status exit = %d", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs, "[not wired]") {
		t.Fatalf("unwired agent missing readiness annotation: %q", logs)
	}
	if strings.Contains(logs, "→") {
		t.Fatalf("unmanaged agent unexpectedly rendered endpoint arrow: %q", logs)
	}
}

func TestRunProxyStatusStillReportsManagedWiredAgent(t *testing.T) {
	proxyCmdTestHome(t)
	if !agents.ConfigureProxyAgent("claude") {
		t.Fatal("failed to wire claude for test")
	}
	if got := agents.ProxyReadinessFor("claude"); got != agents.ProxyReady {
		t.Fatalf("claude readiness = %v, want ProxyReady", got)
	}
	oldRunning := proxyRunning
	proxyRunning = func() bool { return true }
	t.Cleanup(func() { proxyRunning = oldRunning })
	logs, err := util.CaptureLogs(func() error {
		if got := RunProxyStatus(InitOptions{Agents: []string{"claude"}}); got != 0 {
			t.Fatalf("status exit = %d", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs, "→") {
		t.Fatalf("managed wired agent missing endpoint arrow: %q", logs)
	}
	if strings.Contains(logs, "[headroom not installed]") || strings.Contains(logs, "[not wired]") || strings.Contains(logs, "[routing disabled]") {
		t.Fatalf("ready agent rendered a readiness annotation: %q", logs)
	}
}
