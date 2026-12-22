package agents

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func TestDefaultProviderSpecByteIdentity(t *testing.T) {
	want := `"npm": "@ai-sdk/openai-compatible"
  "name": "Headroom Proxy"
  "options": {
    "baseURL": "http://127.0.0.1:8787/v1"`
	got := util.StringifyJSON(openCodeProxyProviderBlock("http://127.0.0.1:8787/v1"))
	for _, frag := range strings.Split(want, "\n") {
		if !strings.Contains(got, frag) {
			t.Fatalf("default block missing %q:\n%s", frag, got)
		}
	}
	if strings.Contains(got, "reasoning") || strings.Contains(got, "apiKey") {
		t.Fatalf("default block must not render reasoning/apiKey:\n%s", got)
	}
	if util.StringifyJSON(openCodeProxyProviderBlock("http://127.0.0.1:8787/v1")) != util.StringifyJSON(openCodeProxyProviderBlockFor("http://127.0.0.1:8787/v1", DefaultProviderSpec())) {
		t.Fatal("openCodeProxyProviderBlock diverged from spec-parameterized default")
	}
}

func TestProviderSpecActiveDefaultsWithoutEnv(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Setenv(proxyProviderEnv, "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	if got := ProviderSpecActive(); got.ID != "headroom" || got.Key != "headroom" {
		t.Fatalf("default active spec = %+v", got)
	}
}

func TestProxyWireModelAndKeyEnvOverride(t *testing.T) {
	t.Setenv("TOKLESS_PROXY_MODEL", "deepseek-v4-flash")
	t.Setenv("TOKLESS_PROXY_KEY", "test-wire-key")
	pi := piProxyProviderEntry("http://127.0.0.1:19787/v1")
	if key, _ := pi.Get("apiKey"); key != "test-wire-key" {
		t.Fatalf("pi apiKey = %v", key)
	}
	pm, _ := pi.Get("models")
	pmodels, ok := pm.([]any)
	if !ok || len(pmodels) != 1 {
		t.Fatalf("pi models = %v", pm)
	}
	first, _ := pmodels[0].(*util.OrderedMap)
	if id, _ := first.Get("id"); id != "deepseek-v4-flash" {
		t.Fatalf("pi model id = %v", id)
	}
	kilo := kiloProxyProviderEntry("http://127.0.0.1:19787/v1")
	ko, _ := kilo.Get("options")
	options, _ := ko.(*util.OrderedMap)
	if key, _ := options.Get("apiKey"); key != "test-wire-key" {
		t.Fatalf("kilo apiKey = %v", key)
	}
	km, _ := kilo.Get("models")
	models, _ := km.(*util.OrderedMap)
	if _, ok := models.Get("deepseek-v4-flash"); !ok {
		t.Fatalf("kilo models = %s", util.StringifyJSON(models))
	}
	droid := droidProxyEntry("http://127.0.0.1:19787/v1")
	if model, _ := droid.Get("model"); model != "deepseek-v4-flash" {
		t.Fatalf("droid model = %v", model)
	}
	if key, _ := droid.Get("apiKey"); key != "test-wire-key" {
		t.Fatalf("droid apiKey = %v", key)
	}
	// Defaults preserve the historical placeholders when env is unset.
	t.Setenv("TOKLESS_PROXY_MODEL", "")
	t.Setenv("TOKLESS_PROXY_KEY", "")
	if key, _ := piProxyProviderEntry("x").Get("apiKey"); key != "tokless" {
		t.Fatalf("default apiKey = %v", key)
	}
	if _, ok := droidProxyEntry("x").Get("apiKey"); ok {
		t.Fatal("default droid entry must not include apiKey")
	}
}

func TestProxyEndpointForAPI(t *testing.T) {
	if got := proxyEndpointForAPI("openai-completions"); got != "http://127.0.0.1:8787/v1" {
		t.Fatalf("openai-completions endpoint = %q", got)
	}
	if got := proxyEndpointForAPI("openai-responses"); got != "http://127.0.0.1:8787/v1" {
		t.Fatalf("openai-responses endpoint = %q", got)
	}
	if got := proxyEndpointForAPI("anthropic-messages"); got != "http://127.0.0.1:8787" {
		t.Fatalf("anthropic-messages endpoint = %q", got)
	}
	if got := proxyEndpointForAPI("google-generative-ai"); got != "" {
		t.Fatalf("google-generative-ai endpoint = %q, want unsupported", got)
	}
}

func TestNormalizedHeadroomUpstream(t *testing.T) {
	tests := []struct {
		name, base, api, want string
	}{
		{name: "openai completions", base: "https://provider.example/v1", api: "openai-completions", want: "https://provider.example"},
		{name: "openai responses", base: "https://provider.example/v1", api: "openai-responses", want: "https://provider.example"},
		{name: "anthropic messages", base: "https://provider.example/v1", api: "anthropic-messages", want: "https://provider.example"},
		{name: "non versioned base", base: "https://provider.example/api", api: "openai-responses", want: "https://provider.example/api"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizedHeadroomUpstream(tt.base, tt.api); got != tt.want {
				t.Fatalf("normalizedHeadroomUpstream(%q, %q) = %q, want %q", tt.base, tt.api, got, tt.want)
			}
		})
	}
}

func TestConfigureOpenCodeProxyRoutesBYOKThroughHeadroom(t *testing.T) {
	opencodeProxyTestHome(t)
	cfgPath := filepath.Join(util.OpenCodePathsResolved().Dir, "opencode.json")
	if err := util.EnsureDir(filepath.Dir(cfgPath)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cfgPath, `{}`); err != nil {
		t.Fatal(err)
	}
	gatePath := filepath.Join(util.OpenCodePathsResolved().Dir, "config.json")
	gate := `{"enabled_providers":["anthropic"],"provider":{"prov-a":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"https://api.provider-a.test/v1","apiKey":"k"}}}}`
	if err := util.WriteFile(gatePath, gate); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOpenCodeProxy(); !changed {
		t.Fatal("configure did not wire BYOK")
	}
	if changed, _ := ConfigureOpenCodeProxy(); changed {
		t.Fatal("configure was not idempotent")
	}
	raw, _ := util.ReadFileSafe(gatePath)
	if !strings.Contains(raw, `https://api.provider-a.test/v1`) {
		t.Fatalf("provider upstream missing: %s", raw)
	}
	if strings.Contains(raw, `127.0.0.1:8787`) {
		t.Fatalf("provider proxy URL present: %s", raw)
	}
	if strings.Contains(raw, `x-headroom-base-url`) {
		t.Fatalf("provider route header present: %s", raw)
	}
	raw, _ = util.ReadFileSafe(cfgPath)
	if !strings.Contains(raw, `"plugin"`) || !strings.Contains(raw, `"proxyUrl":"http://127.0.0.1:8787"`) {
		t.Fatalf("transport plugin missing: %s", raw)
	}
}

func TestOpenCodeTransportPluginMapsProvidersByExactID(t *testing.T) {

	opencodeProxyTestHome(t)
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "8787")
	configPath := filepath.Join(util.OpenCodePathsResolved().Dir, "config.json")
	if err := util.EnsureDir(filepath.Dir(configPath)); err != nil {
		t.Fatal(err)
	}
	config := `{"provider":{
  "oauth-provider":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"https://oauth.example/v1"}},
  "byok-a":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"https://provider-a.example/v1","apiKey":"a"}},
  "byok-b":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"https://provider-b.example/v1","apiKey":"b"}}
}}`
	if err := util.WriteFile(configPath, config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOpenCodeProxy(); !changed {
		t.Fatal("OpenCode transport config did not change")
	}
	raw, ok := util.ReadFileSafe(util.OpenCodePathsResolved().Config)
	if !ok {
		t.Fatal("OpenCode transport config missing")
	}
	for _, id := range []string{"byok-a", "byok-b"} {
		if !strings.Contains(raw, `"`+id+`": "opencode:`+id+`.`) {
			t.Fatalf("missing route for %s: %s", id, raw)
		}
	}
	if strings.Contains(raw, `"oauth-provider": "opencode:`) {
		t.Fatalf("OAuth provider received BYOK route: %s", raw)
	}
}

func TestConfigureOpenCodeProxyNoBYOKNoOp(t *testing.T) {
	opencodeProxyTestHome(t)
	cfgPath := filepath.Join(util.OpenCodePathsResolved().Dir, "opencode.json")
	if err := util.EnsureDir(filepath.Dir(cfgPath)); err != nil {
		t.Fatal(err)
	}
	orig := `{"theme":"dark"}`
	if err := util.WriteFile(cfgPath, orig); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOpenCodeProxy(); !changed {
		t.Fatal("transport plugin was not installed")
	}
	raw, _ := util.ReadFileSafe(cfgPath)
	if !strings.Contains(raw, `"theme":"dark"`) || !strings.Contains(raw, `"plugin"`) {
		t.Fatalf("config missing original content or transport plugin: %s", raw)
	}
}

func TestConfigureOpenCodeProxyMalformedGateNoOp(t *testing.T) {
	opencodeProxyTestHome(t)
	cfgPath := filepath.Join(util.OpenCodePathsResolved().Dir, "opencode.json")
	if err := util.EnsureDir(filepath.Dir(cfgPath)); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(cfgPath, `{}`); err != nil {
		t.Fatal(err)
	}
	gatePath := filepath.Join(util.OpenCodePathsResolved().Dir, "config.json")
	malformed := `{"enabled_providers":[`
	if err := util.WriteFile(gatePath, malformed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOpenCodeProxy(); !changed {
		t.Fatal("transport plugin was not installed")
	}
	raw, _ := util.ReadFileSafe(gatePath)
	if raw != malformed {
		t.Fatalf("malformed gate changed: %q", raw)
	}
	raw, _ = util.ReadFileSafe(cfgPath)
	if !strings.Contains(raw, `"plugin"`) {
		t.Fatalf("transport plugin missing: %s", raw)
	}
}

func TestRollbackBYOKRouteRemovesNewRoute(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	if _, _, err := util.UpsertBYOKRoute("kimi:acme", "openai-chat", "https://api.example.test/v1"); err != nil {
		t.Fatal(err)
	}
	if err := rollbackBYOKRoute("kimi", "acme", BYOKRoute{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := util.ReadBYOKRoute("kimi:acme"); ok {
		t.Fatal("new route should have been removed on rollback")
	}
}

func TestRollbackBYOKRouteRestoresPreviousValue(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	previous, _, err := util.UpsertBYOKRoute("kimi:acme", "openai-chat", "https://old.example.test/v1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := util.UpsertBYOKRoute("kimi:acme", "openai-chat", "https://new.example.test/v1"); err != nil {
		t.Fatal(err)
	}
	if err := rollbackBYOKRoute("kimi", "acme", previous); err != nil {
		t.Fatal(err)
	}
	got, ok := util.ReadBYOKRoute("kimi:acme")
	if !ok || got.Upstream != "https://old.example.test/v1" {
		t.Fatalf("rollback upstream = %q (exists=%v), want old value", got.Upstream, ok)
	}
}

func TestRollbackBYOKRouteLeavesRecreatedRoute(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	previous, _, err := util.UpsertBYOKRoute("cmd:acme", "openai-chat", "https://old.example.test/v1")
	if err != nil {
		t.Fatal(err)
	}
	if err := util.DeleteBYOKRoute("cmd:acme"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := util.UpsertBYOKRoute("cmd:acme", "openai-chat", "https://other.example.test/v1"); err != nil {
		t.Fatal(err)
	}
	if err := rollbackBYOKRoute("cmd", "acme", previous); err != nil {
		t.Fatal(err)
	}
	got, ok := util.ReadBYOKRoute("cmd:acme")
	if !ok || got.Upstream != "https://other.example.test/v1" {
		t.Fatalf("rollback clobbered a recreated route: %+v (exists=%v)", got, ok)
	}
}

func TestProxyStashLockHelperProcess(t *testing.T) {
	if os.Getenv("TOKLESS_STASH_LOCK_HELPER") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

func startStashLockHelper(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProxyStashLockHelperProcess$")
	cmd.Env = append(os.Environ(), "TOKLESS_STASH_LOCK_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

func stashLockTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	return filepath.Join(util.HeadroomPathsResolved().Root, "byok.stash.lock")
}

func writeStashLock(t *testing.T, lockPath string, pid int, age time.Duration) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	token := fmt.Sprintf("%d-%d", pid, 12345)
	if err := os.WriteFile(lockPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-age)
	if err := os.Chtimes(lockPath, past, past); err != nil {
		t.Fatal(err)
	}
	return token
}

func setStashLockTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := proxyStashLockTimeout
	proxyStashLockTimeout = d
	t.Cleanup(func() { proxyStashLockTimeout = old })
}

func TestProxyStashLockUncontended(t *testing.T) {
	stashLockTestHome(t)
	ran := false
	if err := withProxyRouteStashLock(func() error { ran = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Fatal("fn did not run under uncontended lock")
	}
	if _, err := os.Stat(proxyRouteStashLock()); !os.IsNotExist(err) {
		t.Fatalf("lock file should be removed after release; stat err = %v", err)
	}
}

func TestProxyStashLockLivePIDTimesOut(t *testing.T) {
	lockPath := stashLockTestHome(t)
	setStashLockTimeout(t, 300*time.Millisecond)
	child := startStashLockHelper(t)
	token := writeStashLock(t, lockPath, child.Process.Pid, 15*time.Second)

	ran := false
	start := time.Now()
	err := withProxyRouteStashLock(func() error { ran = true; return nil })
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error for lock held by live PID")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("error should describe the timeout: %v", err)
	}
	if ran {
		t.Fatal("fn must not run when lock acquisition times out")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("acquisition not bounded: elapsed = %v", elapsed)
	}
	content, rerr := os.ReadFile(lockPath)
	if rerr != nil || string(content) != token {
		t.Fatalf("live lock was disturbed: content=%q err=%v", content, rerr)
	}
}

func TestProxyStashLockSelfPIDTimesOut(t *testing.T) {
	lockPath := stashLockTestHome(t)
	setStashLockTimeout(t, 300*time.Millisecond)
	token := writeStashLock(t, lockPath, os.Getpid(), 15*time.Second)

	ran := false
	start := time.Now()
	err := withProxyRouteStashLock(func() error { ran = true; return nil })
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error for self-PID lock, got %v", err)
	}
	if ran {
		t.Fatal("fn must not run when lock acquisition times out")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("acquisition not bounded: elapsed = %v", elapsed)
	}
	content, rerr := os.ReadFile(lockPath)
	if rerr != nil || string(content) != token {
		t.Fatalf("lock was disturbed: content=%q err=%v", content, rerr)
	}
}

func TestProxyStashLockDeadPIDTakenOver(t *testing.T) {
	lockPath := stashLockTestHome(t)
	setStashLockTimeout(t, 5*time.Second)
	dead := exec.Command(os.Args[0], "-test.run=^TestProxyStashLockHelperProcess$")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	deadPID := dead.Process.Pid
	if proxyProcessAlive(deadPID) {
		t.Skipf("exited child PID %d unexpectedly still alive (recycled?)", deadPID)
	}
	writeStashLock(t, lockPath, deadPID, 15*time.Second)

	ran := false
	if err := withProxyRouteStashLock(func() error { ran = true; return nil }); err != nil {
		t.Fatalf("dead-owner lock should be taken over: %v", err)
	}
	if !ran {
		t.Fatal("fn did not run after stale takeover")
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lock file should be removed after release; stat err = %v", err)
	}
}

func TestProxyStashLockAbandonedLivePIDTakenOver(t *testing.T) {
	lockPath := stashLockTestHome(t)
	setStashLockTimeout(t, 5*time.Second)
	child := startStashLockHelper(t)
	writeStashLock(t, lockPath, child.Process.Pid, proxyStashLockAbandonedAfter+time.Minute)

	ran := false
	if err := withProxyRouteStashLock(func() error { ran = true; return nil }); err != nil {
		t.Fatalf("abandoned lock should be taken over: %v", err)
	}
	if !ran {
		t.Fatal("fn did not run after abandoned-lock takeover")
	}
}

func TestBYOKGatewayWiringKeepsProviderPath(t *testing.T) {
	gateway := util.BYOKGatewayEndpoint()
	for base, want := range map[string]string{
		"https://provider.example":        gateway,
		"https://provider.example/api":    gateway,
		"https://provider.example/v1/":    gateway + "/v1",
		"https://provider.example/api/v1": gateway + "/v1",
	} {
		stale := gateway
		if want == gateway {
			stale = gateway + "/v1"
		}
		t.Run("codex "+base, func(t *testing.T) {
			codexProxyTestHome(t)
			t.Setenv("PROVIDER_API_KEY", "test-key")
			path := util.CodexPathsResolved().Config
			if err := util.WriteFile(path, "model_provider = \"p\"\n\n[model_providers.p]\nbase_url = \""+base+"\"\nenv_key = \"PROVIDER_API_KEY\"\nwire_api = \"responses\"\n"); err != nil {
				t.Fatal(err)
			}
			check := func() string {
				t.Helper()
				changed, _ := ConfigureCodexProxy()
				raw, _ := util.ReadFileSafe(path)
				if got := codexRootValue(raw, "openai_base_url"); !changed || got != want || !CodexProxyWired() {
					t.Fatalf("changed=%v endpoint=%q, want %q", changed, got, want)
				}
				return raw
			}
			raw := check()
			if err := util.WriteFile(path, strings.ReplaceAll(raw, `"`+want+`"`, `"`+stale+`"`)); err != nil {
				t.Fatal(err)
			}
			check()
			if changed, _ := ConfigureCodexProxy(); changed {
				t.Fatal("repeat configure must not change the config")
			}
			if !RemoveCodexProxy() || CodexProxyWired() {
				t.Fatal("remove failed")
			}
		})
		t.Run("kilo "+base, func(t *testing.T) {
			codexProxyTestHome(t)
			cfg := util.TryParseJsonc(`{"provider":{"p":{"options":{"baseURL":"` + base + `","apiKey":"k"}}}}`)
			stash := map[string]proxyRouteStashEntry{}
			for range 2 {
				if changed, _, _ := kiloNativeRoutes(cfg, stash); !changed {
					t.Fatal("wiring did not change the provider")
				}
				if raw := util.StringifyJSON(cfg); !strings.Contains(raw, `"baseURL": "`+want+`"`) {
					t.Fatalf("want baseURL %q in:\n%s", want, raw)
				}
				if changed, _, _ := kiloNativeRoutes(cfg, stash); changed {
					t.Fatal("repeat wiring must not change the provider")
				}
				cfg = util.TryParseJsonc(strings.Replace(util.StringifyJSON(cfg), `"`+want+`"`, `"`+stale+`"`, 1))
			}
		})
		t.Run("droid "+base, func(t *testing.T) {
			droidProxyTestHome(t)
			if err := util.WriteFile(droidSettingsFile(), `{"customModels":[{"model":"m","baseUrl":"`+base+`","apiKey":"k","provider":"generic-chat-completion-api"}]}`); err != nil {
				t.Fatal(err)
			}
			check := func() string {
				t.Helper()
				changed, _ := ConfigureDroidProxy()
				raw, _ := util.ReadFileSafe(droidSettingsFile())
				if !changed || !strings.Contains(raw, `"baseUrl": "`+want+`"`) || !DroidProxyWired() {
					t.Fatalf("changed=%v, want baseUrl %q in:\n%s", changed, want, raw)
				}
				return raw
			}
			raw := check()
			if err := util.WriteFile(droidSettingsFile(), strings.Replace(raw, `"`+want+`"`, `"`+stale+`"`, 1)); err != nil {
				t.Fatal(err)
			}
			check()
			if changed, _ := ConfigureDroidProxy(); changed {
				t.Fatal("repeat configure must not change the settings")
			}
			if raw, _ := util.ReadFileSafe(droidSettingsFile()); !RemoveDroidProxy() {
				t.Fatalf("remove failed:\n%s", raw)
			}
			if raw, _ := util.ReadFileSafe(droidSettingsFile()); !strings.Contains(raw, `"baseUrl": "`+base+`"`) {
				t.Fatalf("provider URL not restored:\n%s", raw)
			}
		})
	}
}
