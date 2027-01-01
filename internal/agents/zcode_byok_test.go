package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// zcodeProxyTestHome pins the zcode config dir under a temp home and
// returns the provider_config.json path.
func zcodeProxyTestHome(t *testing.T) string {
	t.Setenv("TOKLESS_TEST", "1")
	t.Helper()
	pinToklessProxyEnv(t)
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	return zcodeProviderConfigPath()
}

const zcodeProxySeed = `{
  "schemaVersion": 1,
  "config": {
    "providerConfigRules": {
      "providerRules": [
        {
          "providerId": "acme",
          "providerName": "Acme AI",
          "config": {
            "api": {
              "type": "openai-chat-completions",
              "baseUrl": "https://api.acme.example/v1",
              "headers": { "X-Custom": "keep" }
            },
            "access": { "type": "api-key", "apiKey": "$ACME_API_KEY" },
            "models": { "m1": { "name": "M1" } }
          }
        },
        {
          "providerId": "resp",
          "providerName": "Resp AI",
          "config": {
            "api": { "type": "openai-responses", "baseURL": "https://api.resp.example/v1" },
            "access": { "type": "api-key", "apiKey": false }
          }
        }
      ]
    }
  }
}`

func TestZcodeProxyRoundTrip(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeProxySeed); err != nil {
		t.Fatal(err)
	}

	changed, file := ConfigureZcodeProxy()
	if !changed || file != path {
		t.Fatalf("ConfigureZcodeProxy = %v, %q; want true, %q", changed, file, path)
	}
	if !ZcodeProxyWired() {
		t.Fatal("ZcodeProxyWired = false after configure")
	}
	if got := DetectProxy("zcode").State; got != ProxyStateManaged {
		t.Fatalf("DetectProxy(zcode) = %v, want managed", got)
	}
	raw, _ := util.ReadFileSafe(path)
	for _, want := range []string{ProxyEndpointFor("zcode"), byokRouteHeaderKey, `"X-Custom"`, zcodeHeadroomBaseURLHeader, zcodeHeadroomOriginalPathHdr, `"https://api.acme.example"`, `"/v1/chat/completions"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("configured provider_config.json missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "https://api.acme.example/v1") || strings.Contains(raw, "https://api.resp.example/v1") {
		t.Fatalf("provider base URL not rewritten:\n%s", raw)
	}

	route, ok := util.ReadBYOKRoute("zcode:acme")
	if !ok || route.Protocol != "openai-chat" || route.Upstream != "https://api.acme.example" {
		t.Fatalf("zcode:acme route = %+v ok=%v", route, ok)
	}
	routeResp, ok := util.ReadBYOKRoute("zcode:resp")
	if !ok || routeResp.Protocol != "openai-responses" || routeResp.Upstream != "https://api.resp.example" {
		t.Fatalf("zcode:resp route = %+v ok=%v", routeResp, ok)
	}

	if changed, _ := ConfigureZcodeProxy(); changed {
		t.Fatal("second configure should be a no-op")
	}
	if !ZcodeProxyWired() {
		t.Fatal("ZcodeProxyWired became false on second configure")
	}

	if !RemoveZcodeProxy() {
		t.Fatal("RemoveZcodeProxy = false")
	}
	if ZcodeProxyWired() {
		t.Fatal("ZcodeProxyWired = true after remove")
	}
	restored, _ := util.ReadFileSafe(path)
	for _, bad := range []string{util.BYOKGatewayEndpoint(), byokRouteHeaderKey, ProxyEndpointFor("zcode"), zcodeHeadroomBaseURLHeader, zcodeHeadroomOriginalPathHdr} {
		if strings.Contains(restored, bad) {
			t.Fatalf("residue %q after remove:\n%s", bad, restored)
		}
	}
	if !strings.Contains(restored, "https://api.acme.example/v1") || !strings.Contains(restored, "https://api.resp.example/v1") {
		t.Fatalf("provider base URL not restored:\n%s", restored)
	}
	if !strings.Contains(restored, `"baseUrl"`) {
		t.Fatalf("original baseUrl key spelling not preserved:\n%s", restored)
	}
}

// TestZcodeBaseURLKeySpellingPreserved guards the two accepted spellings:
// the seeded row uses baseUrl, tokless must not leave a baseURL twin.
func TestZcodeBaseURLKeySpellingPreserved(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeProxySeed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("ConfigureZcodeProxy = false")
	}
	raw, _ := util.ReadFileSafe(path)
	// acme seeded baseUrl, resp seeded baseURL; each row keeps its own
	// spelling and gains no twin key.
	if strings.Count(raw, `"baseUrl"`) != 1 || strings.Count(raw, `"baseURL"`) != 1 {
		t.Fatalf("baseUrl/baseURL keys not normalized correctly:\n%s", raw)
	}
}

func TestZcodeUnparseableBaseURLSkipped(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, `{"config":{"providerConfigRules":{"providerRules":[{"providerId":"bad","config":{"api":{"type":"openai-chat-completions","baseUrl":"not-a-url"},"access":{"apiKey":"k"}}}]}}}`); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); changed {
		t.Fatal("ConfigureZcodeProxy changed a config with no valid upstream")
	}
}

func TestZcodeProviderConfigPath(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	want := filepath.Join(home, ".zcode", "v2", "provider_config.json")
	if got := zcodeProviderConfigPath(); got != want {
		t.Fatalf("zcodeProviderConfigPath = %q, want %q", got, want)
	}
}

// zcodeDropHeader removes one api header from the seeded provider, forcing
// the next configure to rewrite (and re-stash) the row.
func zcodeDropHeader(t *testing.T, path, providerID, key string) {
	t.Helper()
	raw, _ := util.ReadFileSafe(path)
	cfg := util.TryParseJsonc(raw)
	rule, found := zcodeFindProviderRule(cfg, providerID)
	if !found {
		t.Fatalf("provider %q not found", providerID)
	}
	api, ok := zcodeRuleAPI(rule)
	if !ok {
		t.Fatal("provider api not found")
	}
	headers, _, _, hdrOK := zcodeHeaders(api)
	if !hdrOK || headers == nil {
		t.Fatal("provider headers not found")
	}
	headers.Delete(key)
	if err := util.WriteFile(path, util.StringifyJSON(cfg)); err != nil {
		t.Fatal(err)
	}
}

const zcodeTwinSeed = `{"config":{"providerConfigRules":{"providerRules":[` +
	`{"providerId":"acme","config":{"api":{"type":"openai-chat-completions",` +
	`"baseUrl":"https://api.acme.example/v1","baseURL":"https://api.acme.example/v1",` +
	`"headers":{"X-Tokless-Route":"user-owned"}},"access":{"apiKey":"k"}}}]}}}`

// A row carrying both baseUrl and baseURL keeps both spellings through wire
// and unwire, and a rewire must not overwrite the stashed user header with
// the tokless route header currently in the config.
func TestZcodeTwinBaseKeysAndStashHeaderPreservedOnRewire(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeTwinSeed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("ConfigureZcodeProxy = false")
	}
	raw, _ := util.ReadFileSafe(path)
	if strings.Count(raw, `"baseUrl"`) != 1 || strings.Count(raw, `"baseURL"`) != 1 {
		t.Fatalf("twin base keys not both preserved on wire:\n%s", raw)
	}
	if strings.Contains(raw, "https://api.acme.example/v1") {
		t.Fatalf("twin base key still points at the original upstream:\n%s", raw)
	}
	// Force a rewriting rewire; the stash must keep the user's header.
	zcodeDropHeader(t, path, "acme", zcodeHeadroomOriginalPathHdr)
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("rewire ConfigureZcodeProxy = false")
	}
	if !RemoveZcodeProxy() {
		t.Fatal("RemoveZcodeProxy = false")
	}
	restored, _ := util.ReadFileSafe(path)
	if !strings.Contains(restored, `"user-owned"`) {
		t.Fatalf("user route header not restored after rewire:\n%s", restored)
	}
	if strings.Count(restored, "https://api.acme.example/v1") != 2 {
		t.Fatalf("twin base keys not both restored:\n%s", restored)
	}
	if strings.Contains(restored, ProxyEndpointFor("zcode")) || strings.Contains(restored, zcodeHeadroomBaseURLHeader) {
		t.Fatalf("proxy residue after remove:\n%s", restored)
	}
}

// Conflicting baseUrl/baseURL twins are ambiguous foreign data: the row is
// skipped byte-for-byte rather than one spelling being deleted.
func TestZcodeConflictingTwinBaseKeysSkipped(t *testing.T) {
	path := zcodeProxyTestHome(t)
	seed := `{"config":{"providerConfigRules":{"providerRules":[` +
		`{"providerId":"acme","config":{"api":{"type":"openai-chat-completions",` +
		`"baseUrl":"https://a.example/v1","baseURL":"https://b.example/v1"},` +
		`"access":{"apiKey":"k"}}}]}}}`
	if err := util.WriteFile(path, seed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); changed {
		t.Fatal("ConfigureZcodeProxy rewired a conflicting-twin row")
	}
	if raw, _ := util.ReadFileSafe(path); raw != seed {
		t.Fatalf("conflicting-twin config modified:\nwant %s\ngot  %s", seed, raw)
	}
}

// Headroom-front headers tokless did not write are foreign; the provider is
// skipped instead of overwriting them (unwire always drops those keys).
func TestZcodeForeignHeadroomHeadersSkipped(t *testing.T) {
	path := zcodeProxyTestHome(t)
	seed := `{"config":{"providerConfigRules":{"providerRules":[` +
		`{"providerId":"acme","config":{"api":{"type":"openai-chat-completions",` +
		`"baseUrl":"https://api.acme.example/v1",` +
		`"headers":{"x-headroom-base-url":"https://mine.example"}},` +
		`"access":{"apiKey":"k"}}}]}}}`
	if err := util.WriteFile(path, seed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); changed {
		t.Fatal("ConfigureZcodeProxy overwrote foreign headroom headers")
	}
	if raw, _ := util.ReadFileSafe(path); raw != seed {
		t.Fatalf("foreign-header config modified:\nwant %s\ngot  %s", seed, raw)
	}
}

// A legacy wire whose stash was lost must not stash tokless's own route
// header as the user's original on the next wire.
// A stash holding a stale route token (route recreated with a new token)
// is still tokless's own header and must not be restored.
func TestZcodePoisonedStaleTokenStashHeaderNotRestored(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeTwinSeed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("ConfigureZcodeProxy = false")
	}
	route, ok := util.ReadBYOKRoute("zcode:acme")
	if !ok {
		t.Fatal("zcode:acme route missing after wire")
	}
	stash := loadProxyRouteStash("zcode")
	entry := stash["acme"]
	entry.HadHeader = true
	entry.Header = route.ID + ".0000oldtoken"
	stash["acme"] = entry
	if err := saveProxyRouteStash("zcode", stash); err != nil {
		t.Fatal(err)
	}
	if !RemoveZcodeProxy() {
		t.Fatal("RemoveZcodeProxy = false")
	}
	restored, _ := util.ReadFileSafe(path)
	if strings.Contains(restored, byokRouteHeaderKey) {
		t.Fatalf("stale tokless route header restored as user header:\n%s", restored)
	}
}

func TestZcodeLegacyWireDoesNotStashOwnHeader(t *testing.T) {
	path := zcodeProxyTestHome(t)
	// Wire once without a pre-existing user header to restore: seed a row
	// with no route header by removing it from the twin seed shape.
	seed := strings.Replace(zcodeTwinSeed, `"headers":{"X-Tokless-Route":"user-owned"}`, `"headers":{}`, 1)
	if err := util.WriteFile(path, seed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("ConfigureZcodeProxy = false")
	}
	if err := os.Remove(proxyRouteStashPath("zcode")); err != nil {
		t.Fatal(err)
	}
	zcodeDropHeader(t, path, "acme", zcodeHeadroomOriginalPathHdr)
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("legacy rewire ConfigureZcodeProxy = false")
	}
	if !RemoveZcodeProxy() {
		t.Fatal("RemoveZcodeProxy = false")
	}
	restored, _ := util.ReadFileSafe(path)
	if strings.Contains(restored, byokRouteHeaderKey) {
		t.Fatalf("tokless route header restored as user header:\n%s", restored)
	}
	if strings.Count(restored, "https://api.acme.example/v1") != 2 {
		t.Fatalf("twin base keys not both restored:\n%s", restored)
	}
}

// A poisoned stash claiming tokless's own current route header was the user's
// original must not be restored on remove.
func TestZcodePoisonedStashHeaderNotRestored(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeTwinSeed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); !changed {
		t.Fatal("ConfigureZcodeProxy = false")
	}
	route, ok := util.ReadBYOKRoute("zcode:acme")
	if !ok {
		t.Fatal("zcode:acme route missing after wire")
	}
	stash := loadProxyRouteStash("zcode")
	entry := stash["acme"]
	entry.HadHeader = true
	entry.Header = util.BYOKRouteHeader(route)
	stash["acme"] = entry
	if err := saveProxyRouteStash("zcode", stash); err != nil {
		t.Fatal(err)
	}
	if !RemoveZcodeProxy() {
		t.Fatal("RemoveZcodeProxy = false")
	}
	restored, _ := util.ReadFileSafe(path)
	if strings.Contains(restored, byokRouteHeaderKey) {
		t.Fatalf("poisoned tokless route header restored as user header:\n%s", restored)
	}
	if !strings.Contains(restored, "https://api.acme.example/v1") {
		t.Fatalf("base URL not restored:\n%s", restored)
	}
}

func TestZcodeReleasesStaleStashEntry(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeProxySeed); err != nil {
		t.Fatal(err)
	}
	ConfigureZcodeProxy()
	raw, _ := util.ReadFileSafe(path)
	cfg := util.TryParseJsonc(raw)
	rule, ok := zcodeFindProviderRule(cfg, "resp")
	if !ok {
		t.Fatal("seed provider resp missing")
	}
	rule.block.Set("providerId", "renamed-away")
	api, _ := zcodeRuleAPI(rule)
	api.Set("type", "unsupported")
	api.Delete("baseUrl")
	api.Delete("baseURL")
	api.Delete("headers")
	if err := util.WriteFile(path, util.StringifyJSON(cfg)); err != nil {
		t.Fatal(err)
	}
	if ZcodeProxyWired() || !ZcodeProxyPresent() {
		t.Fatal("stale entry must be present but not wired")
	}
	if changed, _ := ConfigureZcodeProxy(); !changed || !ZcodeProxyWired() {
		t.Fatal("stale entry not released")
	}
	if _, ok := util.ReadBYOKRoute("zcode:resp"); ok {
		t.Fatal("stale route kept")
	}
	if !RemoveZcodeProxy() || ZcodeProxyPresent() {
		t.Fatal("remove failed")
	}
}

// A wired provider that changes to an unsupported type gets its URL back.
func TestZcodeReleasesProviderWithUnsupportedType(t *testing.T) {
	path := zcodeProxyTestHome(t)
	if err := util.WriteFile(path, zcodeProxySeed); err != nil {
		t.Fatal(err)
	}
	ConfigureZcodeProxy()
	raw, _ := util.ReadFileSafe(path)
	if err := util.WriteFile(path, strings.Replace(raw, "openai-responses", "anthropic", 1)); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureZcodeProxy(); !changed || !ZcodeProxyWired() {
		t.Fatal("unsupported provider not released")
	}
	raw, _ = util.ReadFileSafe(path)
	if !strings.Contains(raw, "https://api.resp.example/v1") {
		t.Fatalf("base URL not restored:\n%s", raw)
	}
	if _, ok := util.ReadBYOKRoute("zcode:resp"); ok {
		t.Fatal("stale route kept")
	}
}
