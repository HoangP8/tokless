package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func pyMinorTestHome(t *testing.T, minor string) string {
	t.Helper()
	t.Setenv("TOKLESS_TEST", "1")
	pinToklessProxyEnv(t)
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("KILO_CONFIG_DIR", "")
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OPENCODE_CONFIG_DIR_V2", "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	env := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	bundle := filepath.Join(env, "lib", "python"+minor, "site-packages", "headroom", "providers", "opencode", "_dist", "entry.opencode.js")
	if err := util.WriteFile(bundle, "export default async () => ({})\n"); err != nil {
		t.Fatal(err)
	}
	return env
}

func pyMinorLegacyPluginURL(env, minor, name string) string {
	return "file://" + filepath.ToSlash(filepath.Join(env, "lib", "python"+minor, "site-packages", "headroom", "providers", "opencode", "_dist", name))
}

func testPluginEntries(t *testing.T, raw string) []any {
	t.Helper()
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		t.Fatalf("invalid config: %s", raw)
	}
	value, ok := cfg.Get("plugin")
	if !ok {
		return nil
	}
	entries, ok := value.([]any)
	if !ok {
		t.Fatalf("plugin is not an array: %s", raw)
	}
	return entries
}

func TestOpenCodePluginDirFollowsManagedPythonMinor(t *testing.T) {
	skipOnWindows(t)
	t.Setenv("TOKLESS_TEST", "1")
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	env := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	site := filepath.Join(env, "lib", "python3.12", "site-packages")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(site, "headroom", "providers", "opencode", "_dist")
	if got := openCodeHeadroomPluginDir(); got != want {
		t.Fatalf("openCodeHeadroomPluginDir() = %q, want %q", got, want)
	}
}

func TestOpenCodeTransportEntryMigratesAcrossPythonMinor(t *testing.T) {
	skipOnWindows(t)
	env := pyMinorTestHome(t, "3.12")
	oldURL := pyMinorLegacyPluginURL(env, "3.13", "tokless-byok.js")
	proxyURL := strings.TrimSuffix(ProxyEndpointFor("opencode"), "/v1")
	gateway := util.BYOKGatewayEndpoint()
	seed := fmt.Sprintf(`{
  "$schema": "https://opencode.ai/config.json",
  "tools": {"headroom_retrieve": false},
  "plugin": [
    "user-plugin",
    [%q, {"proxyUrl": %q, "routes": {"acme": "route-hdr"}, "upstreams": {"acme": "https://api.acme.test/v1"}, "byokGatewayUrl": %q}]
  ]
}`, oldURL, proxyURL, gateway)
	config := util.OpenCodePathsResolved().Config
	if err := util.WriteFile(config, seed); err != nil {
		t.Fatal(err)
	}

	if !ProxyAgentPresent("opencode") {
		t.Fatal("stale managed entry must be present for resync and unwire")
	}
	if ProxyAgentWired("opencode") {
		t.Fatal("stale plugin URL must fail the strict readiness check")
	}

	if changed, _ := ConfigureOpenCodeProxy(); !changed {
		t.Fatal("migration should report a change")
	}
	if !OpenCodeProxyWired() {
		t.Fatal("expected wired after migration")
	}
	raw, _ := util.ReadFileSafe(config)
	if strings.Contains(raw, "python3.13") {
		t.Fatalf("stale URL survived migration: %s", raw)
	}
	plugins := testPluginEntries(t, raw)
	if len(plugins) != 2 || plugins[0] != "user-plugin" {
		t.Fatalf("plugin list = %#v, want foreign plugin plus one managed entry", plugins)
	}
	managed, ok := plugins[1].([]any)
	if !ok || len(managed) != 2 || managed[0] != openCodeTransportPluginURL() {
		t.Fatalf("managed entry = %#v, want URL %q", plugins[1], openCodeTransportPluginURL())
	}
	options, ok := managed[1].(*util.OrderedMap)
	if !ok {
		t.Fatalf("managed options wrong type %T", managed[1])
	}
	if got, _ := options.Get("proxyUrl"); got != proxyURL {
		t.Fatalf("proxyUrl = %v, want %q", got, proxyURL)
	}
	if got, _ := options.Get("byokGatewayUrl"); got != gateway {
		t.Fatalf("byokGatewayUrl = %v, want %q", got, gateway)
	}
	routes, ok := optionMap(t, options, "routes", "acme")
	if !ok || routes != "route-hdr" {
		t.Fatalf("routes preserved = %v, %v", routes, ok)
	}
	upstreams, ok := optionMap(t, options, "upstreams", "acme")
	if !ok || upstreams != "https://api.acme.test/v1" {
		t.Fatalf("upstreams preserved = %v, %v", upstreams, ok)
	}

	pluginPath := openCodeBYOKPluginPath()
	if !strings.Contains(filepath.ToSlash(pluginPath), "/lib/python3.12/site-packages/") {
		t.Fatalf("plugin path = %q, want python3.12 env", pluginPath)
	}
	if wrapper, ok := util.ReadFileSafe(pluginPath); !ok || wrapper != openCodeBYOKPluginSource() {
		t.Fatalf("plugin file missing or wrong: ok=%v content=%q", ok, wrapper)
	}

	cfgAfter, _ := util.ReadFileSafe(config)
	wrapperAfter, _ := util.ReadFileSafe(pluginPath)
	if changed, _ := ConfigureOpenCodeProxy(); changed {
		t.Fatal("second configure should be a no-op")
	}
	cfgAgain, _ := util.ReadFileSafe(config)
	wrapperAgain, _ := util.ReadFileSafe(pluginPath)
	if cfgAgain != cfgAfter || wrapperAgain != wrapperAfter {
		t.Fatal("second configure was not byte-identical")
	}

	if !RemoveOpenCodeProxy() {
		t.Fatal("remove failed")
	}
	raw, _ = util.ReadFileSafe(config)
	plugins = testPluginEntries(t, raw)
	if len(plugins) != 1 || plugins[0] != "user-plugin" {
		t.Fatalf("foreign plugin did not survive remove: %#v", plugins)
	}
	if strings.Contains(raw, "tokless-byok.js") {
		t.Fatalf("managed entry survived remove: %s", raw)
	}
	if util.Exists(pluginPath) {
		t.Fatalf("plugin file left behind at %s", pluginPath)
	}
}

func optionMap(t *testing.T, options *util.OrderedMap, key, child string) (any, bool) {
	t.Helper()
	value, ok := options.Get(key)
	if !ok {
		return nil, false
	}
	m, ok := value.(*util.OrderedMap)
	if !ok {
		return nil, false
	}
	return m.Get(child)
}

func TestOpenCodeUnwireRemovesStalePythonMinorEntry(t *testing.T) {
	skipOnWindows(t)
	env := pyMinorTestHome(t, "3.12")
	oldURL := pyMinorLegacyPluginURL(env, "3.14", "tokless-byok.js")
	proxyURL := strings.TrimSuffix(ProxyEndpointFor("opencode"), "/v1")
	seed := fmt.Sprintf(`{"tools":{"headroom_retrieve":false},"plugin":["user-plugin",[%q,{"proxyUrl":%q}]]}`, oldURL, proxyURL)
	config := util.OpenCodePathsResolved().Config
	if err := util.WriteFile(config, seed); err != nil {
		t.Fatal(err)
	}
	if !RemoveOpenCodeProxy() {
		t.Fatal("remove failed for stale entry")
	}
	raw, _ := util.ReadFileSafe(config)
	plugins := testPluginEntries(t, raw)
	if len(plugins) != 1 || plugins[0] != "user-plugin" {
		t.Fatalf("stale entry or removal wrong: %#v", plugins)
	}
}

// Only tokless's own plugin file inside the managed env may match; foreign
// entries must never be resynced or removed.
func TestIsManagedHeadroomPluginURLRejectsForeign(t *testing.T) {
	skipOnWindows(t)
	env := pyMinorTestHome(t, "3.12")
	const name = "tokless-byok.js"
	dist := "/site-packages/headroom/providers/opencode/_dist/"
	base := "file://" + filepath.ToSlash(filepath.Join(env, "lib", "python"))
	cases := map[string]bool{
		pyMinorLegacyPluginURL(env, "3.14", name):                   true,
		base + "3.13/../x" + dist + name:                            false,
		base + dist + name:                                          false,
		pyMinorLegacyPluginURL(env, "3.14", "tokless-byok.kilo.js"): false,
		pyMinorLegacyPluginURL(env, "3.14", name) + "?q":            false,
		"file:///elsewhere/lib/python3.14" + dist + name:            false,
		"user-plugin": false,
	}
	for url, want := range cases {
		if got := isManagedHeadroomPluginURL(url, name); got != want {
			t.Errorf("isManagedHeadroomPluginURL(%q) = %v, want %v", url, got, want)
		}
	}
}

// opencode2 sharing the v1 config must still see a stale-minor entry, so
// update resync and unwire reach it.
func TestOpenCodeV2SharedConfigSeesStalePythonMinor(t *testing.T) {
	skipOnWindows(t)
	env := pyMinorTestHome(t, "3.12")
	if !openCodeV2SharesV1Config() {
		t.Skip("v2 config dir does not fall back to the v1 dir in this environment")
	}
	oldURL := pyMinorLegacyPluginURL(env, "3.14", "tokless-byok.js")
	proxyURL := strings.TrimSuffix(ProxyEndpointFor("opencode"), "/v1")
	seed := fmt.Sprintf(`{"tools":{"headroom_retrieve":false},"plugin":[[%q,{"proxyUrl":%q}]]}`, oldURL, proxyURL)
	if err := util.WriteFile(util.OpenCodePathsResolved().Config, seed); err != nil {
		t.Fatal(err)
	}
	if ProxyAgentWired("opencode2") || !ProxyAgentPresent("opencode2") {
		t.Fatalf("opencode2 wired=%v present=%v, want false/true", ProxyAgentWired("opencode2"), ProxyAgentPresent("opencode2"))
	}
}

func TestKiloTransportEntryMigratesAcrossPythonMinor(t *testing.T) {
	skipOnWindows(t)
	env := pyMinorTestHome(t, "3.12")
	oldURL := pyMinorLegacyPluginURL(env, "3.13", "tokless-byok.kilo.js")
	config := util.KiloPathsResolved().Config
	if err := util.WriteFile(config, fmt.Sprintf(`{"plugin":["user-plugin",%q]}`, oldURL)); err != nil {
		t.Fatal(err)
	}
	if !ProxyAgentPresent("kilo") {
		t.Fatal("stale managed kilo entry must be present for resync and unwire")
	}
	if KiloProxyWired() {
		t.Fatal("stale kilo plugin URL must fail the strict readiness check")
	}

	if changed, _ := ConfigureKiloProxy(); !changed {
		t.Fatal("migration should report a change")
	}
	raw, _ := util.ReadFileSafe(config)
	if strings.Contains(raw, "python3.13") {
		t.Fatalf("stale URL survived migration: %s", raw)
	}
	plugins := testPluginEntries(t, raw)
	if len(plugins) != 2 || plugins[0] != "user-plugin" || plugins[1] != kiloTransportPluginEntry() {
		t.Fatalf("plugin list = %#v, want foreign plus %q", plugins, kiloTransportPluginEntry())
	}
	if !strings.Contains(kiloTransportPluginEntry(), "/lib/python3.12/site-packages/") {
		t.Fatalf("managed kilo entry = %q, want python3.12 env", kiloTransportPluginEntry())
	}
	wrapperPath := kiloTransportPluginPath()
	wrapper, ok := util.ReadFileSafe(wrapperPath)
	if !ok || !strings.Contains(wrapper, "ToklessBYOKPlugin(input, OPTIONS)") {
		t.Fatalf("kilo wrapper missing or wrong: ok=%v content=%q", ok, wrapper)
	}

	cfgAfter, _ := util.ReadFileSafe(config)
	wrapperAfter, _ := util.ReadFileSafe(wrapperPath)
	if changed, _ := ConfigureKiloProxy(); changed {
		t.Fatal("second configure should be a no-op")
	}
	cfgAgain, _ := util.ReadFileSafe(config)
	wrapperAgain, _ := util.ReadFileSafe(wrapperPath)
	if cfgAgain != cfgAfter || wrapperAgain != wrapperAfter {
		t.Fatal("second configure was not byte-identical")
	}

	if !RemoveKiloProxy() {
		t.Fatal("remove failed")
	}
	raw, _ = util.ReadFileSafe(config)
	plugins = testPluginEntries(t, raw)
	if len(plugins) != 1 || plugins[0] != "user-plugin" {
		t.Fatalf("foreign plugin did not survive remove: %#v", plugins)
	}
	if strings.Contains(raw, "tokless-byok.kilo.js") {
		t.Fatalf("managed entry survived remove: %s", raw)
	}
	if util.Exists(wrapperPath) {
		t.Fatalf("kilo wrapper left behind at %s", wrapperPath)
	}
}

func TestKiloUnwireRemovesStalePythonMinorEntry(t *testing.T) {
	skipOnWindows(t)
	env := pyMinorTestHome(t, "3.12")
	oldURL := pyMinorLegacyPluginURL(env, "3.14", "tokless-byok.kilo.js")
	config := util.KiloPathsResolved().Config
	if err := util.WriteFile(config, fmt.Sprintf(`{"plugin":["user-plugin",%q]}`, oldURL)); err != nil {
		t.Fatal(err)
	}
	if !RemoveKiloProxy() {
		t.Fatal("remove failed for stale entry")
	}
	raw, _ := util.ReadFileSafe(config)
	plugins := testPluginEntries(t, raw)
	if len(plugins) != 1 || plugins[0] != "user-plugin" {
		t.Fatalf("stale entry or removal wrong: %#v", plugins)
	}
}
