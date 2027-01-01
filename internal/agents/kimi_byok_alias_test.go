package agents

import (
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

const kimiMoonshotSeed = `default_model = "moonshot-ai/kimi-k3"

[providers.moonshot-ai]
base_url = "https://api.moonshot.ai/v1"
type = "kimi"
api_key = "sk-fake"

[models."moonshot-ai/kimi-k3"]
provider = "moonshot-ai"
model = "kimi-k3"
capabilities = [ "tool_use" ]

[models."moonshot-ai/own"]
provider = "moonshot-ai"
model = "own"
base_url = "https://own.example/v1"

[models."moonshot-ai/claude"]
provider = "moonshot-ai"
model = "claude"
protocol = "anthropic"

[models."moonshot-ai/kimi-k2"]
provider = "moonshot-ai"
model = "kimi-k2"
`

func kimiSeed(t *testing.T, seed string) string {
	t.Helper()
	path := kimiProxyTestHome(t)
	if err := util.WriteFile(path, seed); err != nil {
		t.Fatal(err)
	}
	return path
}

func kimiRead(t *testing.T, path string) string {
	t.Helper()
	raw, ok := util.ReadFileSafe(path)
	if !ok {
		t.Fatalf("cannot read %s", path)
	}
	return raw
}

func kimiProxyLine() string { return "base_url = " + util.TomlQuoted(ProxyEndpointFor("kimi")) }

func TestKimiMoonshotWiresModelAliases(t *testing.T) {
	path := kimiSeed(t, kimiMoonshotSeed)

	if changed, _ := ConfigureKimiProxy(); !changed {
		t.Fatal("configure did not change the config")
	}
	raw := kimiRead(t, path)
	if !strings.Contains(raw, `base_url = "https://api.moonshot.ai/v1"`) {
		t.Fatalf("provider base_url must stay real:\n%s", raw)
	}
	for _, header := range []string{"kimi-k3", "kimi-k2"} {
		want := `[models."moonshot-ai/` + header + `"]` + "\n" + kimiProxyLine() + "\n"
		if !strings.Contains(raw, want) {
			t.Fatalf("alias %s not wired as first key:\n%s", header, raw)
		}
	}
	if strings.Count(raw, kimiProxyLine()) != 2 || !strings.Contains(raw, `base_url = "https://own.example/v1"`) {
		t.Fatalf("alias with own base_url or anthropic protocol was touched:\n%s", raw)
	}
	if !KimiProxyWired() || !KimiProxyPresent() {
		t.Fatalf("not reported wired:\n%s", raw)
	}
	if changed, _ := ConfigureKimiProxy(); changed {
		t.Fatal("second configure should be a no-op")
	}
	if !RemoveKimiProxy() {
		t.Fatal("remove failed")
	}
	if got := kimiRead(t, path); got != kimiMoonshotSeed {
		t.Fatalf("down did not restore the original config:\n%q", got)
	}
	if KimiProxyPresent() {
		t.Fatal("still present after remove")
	}
	if _, ok := util.ReadBYOKRoute("kimi:moonshot-ai"); ok {
		t.Fatal("route left behind")
	}
}

func TestKimiMoonshotNewAliasIsUnwiredUntilConfigured(t *testing.T) {
	path := kimiSeed(t, kimiMoonshotSeed)
	ConfigureKimiProxy()
	added := kimiRead(t, path) + "\n[models.\"moonshot-ai/new\"]\nprovider = \"moonshot-ai\"\nmodel = \"new\"\n"
	if err := util.WriteFile(path, added); err != nil {
		t.Fatal(err)
	}
	if KimiProxyWired() {
		t.Fatal("a new alias without the proxy must report unwired")
	}
	if !ProxyAgentPresent("kimi") || !ProxyAgentHadWiring("kimi") || !ProxyPartiallyWired("kimi") {
		t.Fatal("partial wiring must still count as present")
	}
	if changed, _ := ConfigureKimiProxy(); !changed || !KimiProxyWired() {
		t.Fatalf("new alias not wired:\n%s", kimiRead(t, path))
	}
	if !RemoveKimiProxy() || strings.Contains(kimiRead(t, path), "X-Tokless-Route") || strings.Contains(kimiRead(t, path), kimiProxyLine()) {
		t.Fatalf("remove left wiring:\n%s", kimiRead(t, path))
	}
}

// 1.0.29 wired moonshot-ai at provider level when its type was openai.
func TestKimiMoonshotMigratesProviderLevelWiring(t *testing.T) {
	seed := strings.Replace(kimiMoonshotSeed, `type = "kimi"`, `type = "openai"`, 1)
	path := kimiSeed(t, seed)
	header, _, ok := registerBYOKRoute("kimi", "moonshot-ai", "openai-completions", "https://api.moonshot.ai")
	if !ok {
		t.Fatal("route")
	}
	old, ok := kimiApplyRoute(seed, "moonshot-ai", ProxyEndpointFor("kimi"), header)
	if !ok {
		t.Fatal("apply")
	}
	old, _ = kimiSetCustomHeader(old, "moonshot-ai", kimiHeadroomBaseURLHeader, "https://api.moonshot.ai")
	old, _ = kimiSetCustomHeader(old, "moonshot-ai", kimiHeadroomOriginalPathHdr, "/v1/chat/completions")
	if err := util.WriteFile(path, old); err != nil {
		t.Fatal(err)
	}
	if err := saveProxyRouteStash("kimi", map[string]proxyRouteStashEntry{"moonshot-ai": {File: path, Provider: "moonshot-ai", BaseURL: "https://api.moonshot.ai/v1"}}); err != nil {
		t.Fatal(err)
	}
	if KimiProxyWired() || !KimiProxyPresent() {
		t.Fatal("old wiring must be present but not complete")
	}
	if changed, _ := ConfigureKimiProxy(); !changed || !KimiProxyWired() {
		t.Fatalf("not migrated:\n%s", kimiRead(t, path))
	}
	if !strings.Contains(kimiRead(t, path), `base_url = "https://api.moonshot.ai/v1"`) {
		t.Fatalf("provider base_url not restored:\n%s", kimiRead(t, path))
	}
	RemoveKimiProxy()
	if got := kimiRead(t, path); got != seed {
		t.Fatalf("down after migration:\n%q", got)
	}
}

const kimiNativeSeed = `[providers."mine"]
type = "kimi"
api_key = "sk-fake"
base_url = "https://api.moonshot.ai/v1"

[providers."coding"]
type = "kimi"
api_key = "sk-fake"
base_url = "https://api.kimi.com/coding/v1"

[providers."managed:kimi-code"]
type = "kimi"
api_key = ""
base_url = "https://api.moonshot.ai/v1"
`

func TestKimiNativeTypeNeedsKeyAndV1Path(t *testing.T) {
	path := kimiSeed(t, kimiNativeSeed)
	got := DiscoverKimiBYOK()
	if len(got) != 1 || got[0].ID != "mine" {
		t.Fatalf("discovered = %+v", got)
	}
	ConfigureKimiProxy()
	raw := kimiRead(t, path)
	if !KimiProxyWired() || !strings.Contains(raw, `base_url = "https://api.kimi.com/coding/v1"`) {
		t.Fatalf("unexpected config:\n%s", raw)
	}
	RemoveKimiProxy()
	if got := kimiRead(t, path); got != kimiNativeSeed {
		t.Fatalf("not restored:\n%q", got)
	}
}

func TestKimiReleasesStaleStashEntries(t *testing.T) {
	for name, edit := range map[string]func(string) string{
		"provider removed": func(raw string) string {
			p, _ := kimiFindProvider(raw, "moonshot-ai")
			sub := strings.Index(raw[p.end:], "[models.")
			return raw[:p.start] + raw[p.end+sub:]
		},
		"key removed": func(raw string) string { return strings.Replace(raw, `api_key = "sk-fake"`+"\n", "", 1) },
		"type changed": func(raw string) string {
			return strings.Replace(raw, `type = "kimi"`, `type = "anthropic"`, 1)
		},
		"models removed": func(raw string) string { return raw[:strings.Index(raw, "[models.")] },
	} {
		t.Run(name, func(t *testing.T) {
			other := "\n[providers.\"acme\"]\ntype = \"openai\"\napi_key = \"k\"\nbase_url = \"https://api.acme.example/v1\"\n"
			path := kimiSeed(t, kimiMoonshotSeed+other)
			ConfigureKimiProxy()
			raw := kimiRead(t, path)
			cut := strings.Index(raw, `[providers."acme"]`)
			if err := util.WriteFile(path, edit(raw[:cut])+raw[cut:]); err != nil {
				t.Fatal(err)
			}
			if KimiProxyWired() {
				t.Fatal("stale entry must report unwired")
			}
			ConfigureKimiProxy()
			after := kimiRead(t, path)
			if !KimiProxyWired() {
				t.Fatalf("remaining provider not wired after release:\n%s", after)
			}
			if _, ok := loadProxyRouteStash("kimi")["moonshot-ai"]; ok {
				t.Fatal("stale stash entry kept")
			}
			if _, ok := util.ReadBYOKRoute("kimi:moonshot-ai"); ok {
				t.Fatal("stale route kept")
			}
			if strings.Count(after, kimiProxyLine()) != 1 || strings.Count(after, "X-Tokless-Route") != 1 {
				t.Fatalf("stale wiring left:\n%s", after)
			}
		})
	}
}

func TestKimiKeepsWiringWhenKeyVariableIsUnset(t *testing.T) {
	seed := strings.Replace(kimiMoonshotSeed, `api_key = "sk-fake"`, `api_key_env = "TOKLESS_TEST_KIMI_KEY"`, 1)
	path := kimiSeed(t, seed)
	t.Setenv("TOKLESS_TEST_KIMI_KEY", "sk-fake")
	ConfigureKimiProxy()
	wired := kimiRead(t, path)
	t.Setenv("TOKLESS_TEST_KIMI_KEY", "")
	ConfigureKimiProxy()
	if got := kimiRead(t, path); got != wired || !KimiProxyWired() {
		t.Fatalf("wiring lost when the variable is unset:\n%s", got)
	}
}

// Removing the key restores the real base_url.
func TestKimiRestoresProviderThatLostItsKey(t *testing.T) {
	path := kimiSeed(t, kimiProxySeed+"\n[providers.\"second\"]\napi_key = \"k2\"\nbase_url = \"https://api.second.example/v1\"\n")
	ConfigureKimiProxy()
	if err := util.WriteFile(path, strings.Replace(kimiRead(t, path), `api_key = "acme-key"`+"\n", "", 1)); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureKimiProxy(); !changed || !KimiProxyWired() {
		t.Fatalf("not released:\n%s", kimiRead(t, path))
	}
	if !strings.Contains(kimiRead(t, path), `base_url = "https://api.acme.example/v1"`) {
		t.Fatalf("real base_url not restored:\n%s", kimiRead(t, path))
	}
}

func TestKimiNotWiredReasons(t *testing.T) {
	path := kimiSeed(t, kimiMoonshotSeed[:strings.Index(kimiMoonshotSeed, "[models.")])
	if changed, _ := ConfigureKimiProxy(); changed || KimiProxyWired() {
		t.Fatal("provider without models must not report success")
	}
	if got := ProxyNotWiredReason("kimi"); !strings.Contains(got, "no model") {
		t.Fatalf("reason = %q", got)
	}
	edited := "[providers.mine]\ntype = \"kimi\"\napi_key = \"k\"\n" + kimiProxyLine() + "\n"
	if err := util.WriteFile(path, edited); err != nil {
		t.Fatal(err)
	}
	if got := ProxyNotWiredReason("kimi"); !strings.Contains(got, "Restore") {
		t.Fatalf("reason = %q", got)
	}
	if err := util.WriteFile(path, "[providers.x]\ntype = \"anthropic\"\napi_key = \"k\"\n"); err != nil {
		t.Fatal(err)
	}
	if got := ProxyNotWiredReason("kimi"); !strings.Contains(got, "no supported provider") {
		t.Fatalf("reason = %q", got)
	}
}

func TestKimiMoonshotChangedURLIsUnwiredUntilConfigured(t *testing.T) {
	path := kimiSeed(t, kimiMoonshotSeed)
	ConfigureKimiProxy()
	edited := strings.Replace(kimiRead(t, path), "api.moonshot.ai/v1", "api.moonshot.cn/v1", 1)
	if err := util.WriteFile(path, edited); err != nil {
		t.Fatal(err)
	}
	if KimiProxyWired() {
		t.Fatal("a changed provider URL must report unwired")
	}
	if changed, _ := ConfigureKimiProxy(); !changed || !KimiProxyWired() {
		t.Fatalf("new URL not wired:\n%s", kimiRead(t, path))
	}
	if route, ok := util.ReadBYOKRoute("kimi:moonshot-ai"); !ok || !strings.Contains(route.Upstream, "api.moonshot.cn") {
		t.Fatalf("route = %+v", route)
	}
}

func TestKimiOAuthOnlyHasNothingToWire(t *testing.T) {
	path := kimiSeed(t, "[providers.\"managed:kimi-code\"]\ntype = \"kimi\"\napi_key = \"\"\nbase_url = \"https://api.kimi.com/coding/v1\"\n")
	if !ProxyNothingToWire("kimi") || ProxyReadinessFor("kimi") == ProxyReadyAgentUnwired {
		t.Fatal("OAuth-only Kimi has nothing to wire")
	}
	edited := "[providers.mine]\ntype = \"kimi\"\napi_key = \"k\"\n" + kimiProxyLine() + "\n"
	if err := util.WriteFile(path, edited); err != nil {
		t.Fatal(err)
	}
	if ProxyNothingToWire("kimi") {
		t.Fatal("a provider pointed at the proxy must stay an error")
	}
	if err := util.WriteFile(path, kimiMoonshotSeed); err != nil {
		t.Fatal(err)
	}
	if ProxyNothingToWire("kimi") {
		t.Fatal("a supported provider must be wired")
	}
}

func TestKimiWithoutConfigHasAReason(t *testing.T) {
	kimiProxyTestHome(t)
	if !ProxyNothingToWire("kimi") || !strings.Contains(ProxyNotWiredReason("kimi"), "no supported provider") {
		t.Fatalf("reason = %q", ProxyNotWiredReason("kimi"))
	}
}

// A custom-registry refresh resets the provider base_url, like Moonshot's.
func TestKimiRegistryProviderWiresModelAliases(t *testing.T) {
	seed := strings.Replace(kimiMoonshotSeed, `type = "kimi"`, "type = \"kimi\"\nregistry = \"my-registry\"", 1)
	path := kimiSeed(t, strings.ReplaceAll(seed, "moonshot-ai", "myreg"))
	if changed, _ := ConfigureKimiProxy(); !changed || !KimiProxyWired() {
		t.Fatalf("not wired:\n%s", kimiRead(t, path))
	}
	raw := kimiRead(t, path)
	p, ok := kimiFindProvider(raw, "myreg")
	if !ok || kimiBlockField(raw[p.start:p.end], "base_url") != "https://api.moonshot.ai/v1" {
		t.Fatalf("provider base_url must stay real:\n%s", raw)
	}
	if !kimiAnyAliasProxied(raw, "myreg") {
		t.Fatalf("aliases not routed:\n%s", raw)
	}
	// Even without the registry field, removal must not leave proxied aliases.
	if err := util.WriteFile(path, strings.Replace(raw, "registry = \"my-registry\"\n", "", 1)); err != nil {
		t.Fatal(err)
	}
	if !RemoveKimiProxy() || strings.Contains(kimiRead(t, path), kimiProxyLine()) {
		t.Fatalf("remove left wiring:\n%s", kimiRead(t, path))
	}
}
