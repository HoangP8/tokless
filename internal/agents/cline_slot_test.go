package agents

import (
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

const clineUserProviderSeed = `{"providers":{"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"sk-ZxWFEqTwUSER","model":"gpt-4o"},"updatedAt":"2026-10-17T09:36:31.592Z","tokenSource":"migration"}}}`

func clineProvidersOf(t *testing.T, raw string) *util.OrderedMap {
	t.Helper()
	cfg, err := util.ParseJsonc(raw)
	if err != nil {
		t.Fatalf("parse providers: %v", err)
	}
	value, ok := cfg.Get("providers")
	if !ok {
		t.Fatalf("no providers object in %s", raw)
	}
	providers, ok := value.(*util.OrderedMap)
	if !ok {
		t.Fatalf("providers is not an object in %s", raw)
	}
	return providers
}

func clineEntryBytes(providers *util.OrderedMap, name string) string {
	value, ok := providers.Get(name)
	if !ok {
		return ""
	}
	return util.StringifyJSON(value)
}

// A user-owned entry under the old reserved name must survive a wire byte-for-
// byte, while tokless takes a namespaced slot for its own provider.
func TestClineWiresNamespacedSlotBesideUserProvider(t *testing.T) {
	clineProxyTestHome(t)
	file := clineProvidersFile()
	if err := util.WriteFile(file, clineUserProviderSeed); err != nil {
		t.Fatal(err)
	}
	userBefore := clineEntryBytes(clineProvidersOf(t, clineUserProviderSeed), clineLegacyProviderName)

	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("configure did not wire the namespaced slot")
	}
	if !ClineProxyWired() {
		t.Fatal("cline proxy not wired")
	}
	raw, _ := util.ReadFileSafe(file)
	providers := clineProvidersOf(t, raw)
	if got := clineEntryBytes(providers, clineLegacyProviderName); got != userBefore {
		t.Fatalf("user-owned provider modified:\nwant %s\ngot  %s", userBefore, got)
	}
	managed, ok := providers.Get(clineProviderName)
	if !ok || !clineManagedValues(managed) {
		t.Fatalf("managed provider missing from %s slot:\n%s", clineProviderName, raw)
	}
	cfg, _ := util.ParseJsonc(raw)
	if selected, _ := cfg.Get("lastUsedProvider"); selected != clineProviderName {
		t.Fatalf("lastUsedProvider = %v, want %s", selected, clineProviderName)
	}
}

// A user-owned entry in the legacy slot is foreign data, not our slot, so it can
// never block `tokless proxy up` for every other wired agent.
func TestClineDetectReportsUserProviderAsUnconfiguredNotConflict(t *testing.T) {
	clineProxyTestHome(t)
	if err := util.WriteFile(clineProvidersFile(), clineUserProviderSeed); err != nil {
		t.Fatal(err)
	}
	got := DetectProxy("cline")
	if got.State == ProxyStateConflict || got.State == ProxyStateForeignBYOK {
		t.Fatalf("user-owned provider reported blocking state %s (%s)", got.State, got.Detail)
	}
	if got.State != ProxyStateUnconfigured {
		t.Fatalf("state = %s (%s), want %s", got.State, got.Detail, ProxyStateUnconfigured)
	}
	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("configure refused a user-owned legacy provider")
	}
	if wired := DetectProxy("cline"); wired.State != ProxyStateManaged {
		t.Fatalf("after configure state = %s (%s), want %s", wired.State, wired.Detail, ProxyStateManaged)
	}
}

// A provider entry tokless wrote under the legacy name is still ours: it is
// detected as wired, migrated into the namespaced slot, and unwired cleanly.
func TestClineLegacyManagedProviderIsMigratedAndRemoved(t *testing.T) {
	clineProxyTestHome(t)
	t.Setenv("TOKLESS_PROXY_KEY", "tokless")
	file := clineProvidersFile()
	seed := `{"providers":{"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"` + proxyWireKey() + `","model":"` + clineProxyModel() + `","baseUrl":"` + ProxyEndpointFor("cline") + `"}}}}`
	if err := util.WriteFile(file, seed); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(clineProviderStateFile(), util.StringifyJSON(map[string]any{
		"provider":         nil,
		"lastUsedProvider": nil,
	})); err != nil {
		t.Fatal(err)
	}
	legacyRoute, err := util.NewBYOKRoute("cline:"+clineLegacyProviderName, "openai-chat", "https://legacy.example/api")
	if err != nil {
		t.Fatal(err)
	}
	if err := util.SaveBYOKRoutes([]util.BYOKRoute{legacyRoute}); err != nil {
		t.Fatal(err)
	}
	if !ClineProxyWired() {
		t.Fatal("legacy managed provider not detected as wired")
	}
	if got := DetectProxy("cline"); got.State != ProxyStateManaged {
		t.Fatalf("legacy wiring state = %s (%s), want %s", got.State, got.Detail, ProxyStateManaged)
	}
	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("legacy managed provider was not migrated")
	}
	raw, _ := util.ReadFileSafe(file)
	providers := clineProvidersOf(t, raw)
	if _, ok := providers.Get(clineLegacyProviderName); ok {
		t.Fatalf("legacy slot still present after migration:\n%s", raw)
	}
	if _, ok := providers.Get(clineProviderName); !ok {
		t.Fatalf("namespaced slot missing after migration:\n%s", raw)
	}
	if route, ok := util.ReadBYOKRoute("cline:" + clineProviderName); !ok || route.Upstream != "https://legacy.example/api" {
		t.Fatalf("BYOK route not migrated onto the namespaced slot: ok=%v route=%+v", ok, route)
	}
	if route, ok := util.ReadBYOKRoute("cline:" + clineLegacyProviderName); ok {
		t.Fatalf("legacy BYOK route left behind: %+v", route)
	}
	if !RemoveClineProxy() {
		t.Fatal("remove failed for migrated legacy wiring")
	}
	if ClineProxyWired() {
		t.Fatal("cline still wired after removal")
	}
	raw, _ = util.ReadFileSafe(file)
	if got := clineProvidersOf(t, raw); got.Len() != 0 {
		t.Fatalf("providers not drained after removal:\n%s", raw)
	}
	if util.Exists(clineProviderStateFile()) {
		t.Fatal("provider stash file still present")
	}
}

func TestClineLegacyDefaultModelStaysManaged(t *testing.T) {
	for _, tc := range []struct {
		name, modelEnv string
	}{
		{"unset", ""},
		{"custom", "custom-proxy-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clineProxyTestHome(t)
			t.Setenv("TOKLESS_PROXY_MODEL", tc.modelEnv)
			if tc.modelEnv == "" && clineProxyModel() != clineDefaultModel {
				t.Fatalf("default model = %q, want %q", clineProxyModel(), clineDefaultModel)
			}
			file := clineProvidersFile()
			seed := `{"providers":{"` + clineProviderName + `":{"settings":{"provider":"` + clineProviderType + `","apiKey":"` + proxyWireKey() + `","model":"` + clineDefaultModel + `","baseUrl":"` + ProxyEndpointFor("cline") + `"}}}}`
			if err := util.WriteFile(file, seed); err != nil {
				t.Fatal(err)
			}
			if !ClineProxyWired() {
				t.Fatal("legacy default-model entry not reported as wired")
			}
			if got := DetectProxy("cline"); got.State != ProxyStateManaged {
				t.Fatalf("legacy default-model state = %s (%s), want %s", got.State, got.Detail, ProxyStateManaged)
			}
			if !RemoveClineProxy() {
				t.Fatal("remove failed for legacy default-model entry")
			}
			raw, _ := util.ReadFileSafe(file)
			if providers := clineProvidersOf(t, raw); providers.Len() != 0 {
				t.Fatalf("providers not drained after removal:\n%s", raw)
			}
		})
	}
}

func TestClineManagedValuesAcceptsBothReservedSlots(t *testing.T) {
	clineProxyTestHome(t)
	endpoint := ProxyEndpointFor("cline")
	for _, name := range []string{clineProviderName, clineLegacyProviderName} {
		entry := util.NewOrderedMap()
		settings := util.NewOrderedMap()
		settings.Set("provider", clineProviderType)
		settings.Set("apiKey", proxyWireKey())
		settings.Set("model", clineProxyModel())
		settings.Set("baseUrl", endpoint)
		entry.Set("settings", settings)
		if !clineManagedValues(entry) {
			t.Fatalf("%s slot (%s): desired provider not recognized as managed", name, util.StringifyJSON(entry))
		}
	}
	routed := util.NewOrderedMap()
	routedSettings := util.NewOrderedMap()
	routedSettings.Set("provider", clineProviderType)
	routedSettings.Set("apiKey", "user-key")
	routedSettings.Set("model", "user-model")
	routedSettings.Set("baseUrl", endpoint)
	headers := util.NewOrderedMap()
	headers.Set(headroomBaseURLHeader, "https://api.user.test")
	routedSettings.Set("headers", headers)
	routed.Set("settings", routedSettings)
	if clineManagedValues(routed) {
		t.Fatal("routed provider without a registered BYOK route recognized as managed")
	}
	route, err := util.NewBYOKRoute("cline:"+clineProviderName, "openai-chat", "https://api.user.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := util.SaveBYOKRoutes([]util.BYOKRoute{route}); err != nil {
		t.Fatal(err)
	}
	if !clineManagedValues(routed) {
		t.Fatal("routed provider not recognized as managed")
	}
	foreign := util.NewOrderedMap()
	foreignSettings := util.NewOrderedMap()
	foreignSettings.Set("provider", clineProviderType)
	foreignSettings.Set("apiKey", "user-key")
	foreignSettings.Set("model", "gpt-4o")
	foreignSettings.Set("baseUrl", endpoint)
	foreign.Set("settings", foreignSettings)
	if clineManagedValues(foreign) {
		t.Fatal("user-owned provider sharing the endpoint recognized as managed")
	}
}

func TestClineRoutedProviderKeepsProviderTypeForBothSlots(t *testing.T) {
	endpoint := ProxyEndpointFor("cline")
	upstream := "https://api.user.test/v1"
	for _, providerType := range []string{clineProviderName, clineLegacyProviderName} {
		existing := util.NewOrderedMap()
		settings := util.NewOrderedMap()
		settings.Set("provider", providerType)
		settings.Set("apiKey", "user-key")
		settings.Set("model", "user-model")
		settings.Set("baseUrl", upstream)
		headers := util.NewOrderedMap()
		headers.Set("x-user", "keep")
		settings.Set("headers", headers)
		existing.Set("settings", settings)
		routed, ok, _ := clineRoutedProvider(existing, false)
		if !ok {
			t.Fatalf("%s provider: not routable", providerType)
		}
		routedSettings, _ := routed.Get("settings")
		routedMap, _ := routedSettings.(*util.OrderedMap)
		if got, _ := routedMap.Get("provider"); got != clineProviderType {
			t.Fatalf("%s provider: routed provider = %v, want %s", providerType, got, clineProviderType)
		}
		if got, _ := routedMap.Get("baseUrl"); got != endpoint {
			t.Fatalf("%s provider: routed baseUrl = %v, want %s", providerType, got, endpoint)
		}
		routedHeaders, _ := routedMap.Get("headers")
		routedHeaderMap, _ := routedHeaders.(*util.OrderedMap)
		if value, _ := routedHeaderMap.Get(headroomBaseURLHeader); value != "https://api.user.test" {
			t.Fatalf("%s provider: routed upstream header = %v", providerType, value)
		}
		if value, _ := routedHeaderMap.Get("x-user"); value != "keep" {
			t.Fatalf("%s provider: user header dropped", providerType)
		}
	}
}

// The namespaced slot itself stays conflict-protected: foreign content there is
// never overwritten, and it is the only slot that can block wiring.
func TestClineNamespacedSlotReportsConflictWithoutOverwrite(t *testing.T) {
	clineProxyTestHome(t)
	file := clineProvidersFile()
	seed := `{"providers":{"` + clineProviderName + `":{"settings":{"provider":"` + clineProviderType + `","apiKey":"user-key","model":"gpt-4o","baseUrl":"https://api.user.test/v1"}}}}`
	if err := util.WriteFile(file, seed); err != nil {
		t.Fatal(err)
	}
	got := DetectProxy("cline")
	if got.State != ProxyStateConflict || got.Detail != "reserved provider differs" {
		t.Fatalf("state = %s (%s), want %s (%s)", got.State, got.Detail, ProxyStateConflict, "reserved provider differs")
	}
	if changed, _ := ConfigureClineProxy(); changed {
		t.Fatal("foreign namespaced slot was adopted")
	}
	if raw, _ := util.ReadFileSafe(file); raw != seed {
		t.Fatalf("foreign namespaced slot changed:\n%s", raw)
	}
	if ClineProxyWired() {
		t.Fatal("foreign namespaced slot counted as wired")
	}
}

// A user-owned provider that shares the proxy endpoint must survive wiring and
// unwiring under every name, including the old reserved one.
func TestClineNeverOverwritesUserProviderSharingEndpoint(t *testing.T) {
	clineProxyTestHome(t)
	file := clineProvidersFile()
	endpoint := ProxyEndpointFor("cline")
	seed := `{"lastUsedProvider":"openai-compatible","providers":{` +
		`"openai-compatible":{"settings":{"provider":"` + clineProviderType + `","apiKey":"user-key","model":"gpt-4o","baseUrl":"` + endpoint + `"},"tokenSource":"manual"},` +
		`"user-direct":{"settings":{"provider":"` + clineProviderType + `","apiKey":"user-key","model":"gpt-4o","baseUrl":"` + endpoint + `"},"tokenSource":"manual"}}}`
	if err := util.WriteFile(file, seed); err != nil {
		t.Fatal(err)
	}
	providers := clineProvidersOf(t, seed)
	wantLegacy := clineEntryBytes(providers, clineLegacyProviderName)
	wantDirect := clineEntryBytes(providers, "user-direct")

	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("configure refused with user providers sharing the endpoint")
	}
	if !ClineProxyWired() {
		t.Fatal("cline proxy not wired")
	}
	raw, _ := util.ReadFileSafe(file)
	after := clineProvidersOf(t, raw)
	if got := clineEntryBytes(after, clineLegacyProviderName); got != wantLegacy {
		t.Fatalf("legacy-named user provider overwritten:\nwant %s\ngot  %s", wantLegacy, got)
	}
	if got := clineEntryBytes(after, "user-direct"); got != wantDirect {
		t.Fatalf("user provider overwritten:\nwant %s\ngot  %s", wantDirect, got)
	}
	if _, ok := after.Get(clineProviderName); !ok {
		t.Fatalf("namespaced slot not written:\n%s", raw)
	}
	if !RemoveClineProxy() {
		t.Fatal("remove failed")
	}
	raw, _ = util.ReadFileSafe(file)
	after = clineProvidersOf(t, raw)
	if got := clineEntryBytes(after, clineLegacyProviderName); got != wantLegacy {
		t.Fatalf("user provider deleted by unwire:\n%s", raw)
	}
	if got := clineEntryBytes(after, "user-direct"); got != wantDirect {
		t.Fatalf("user provider deleted by unwire:\n%s", raw)
	}
	if _, ok := after.Get(clineProviderName); ok {
		t.Fatalf("managed provider left behind:\n%s", raw)
	}
}

func TestClineProxyModelEnvChangesConfiguredModel(t *testing.T) {
	clineProxyTestHome(t)
	t.Setenv("TOKLESS_PROXY_KEY", "tokless")
	t.Setenv("TOKLESS_PROXY_MODEL", "custom-proxy-model")
	file := clineProvidersFile()
	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("configure did not wire the namespaced slot")
	}
	raw, _ := util.ReadFileSafe(file)
	providers := clineProvidersOf(t, raw)
	managed, ok := providers.Get(clineProviderName)
	if !ok || !clineManagedValues(managed) {
		t.Fatalf("managed provider missing or not recognized:\n%s", raw)
	}
	managedMap, _ := managed.(*util.OrderedMap)
	settings, _ := managedMap.Get("settings")
	settingsMap, _ := settings.(*util.OrderedMap)
	if got, _ := settingsMap.Get("model"); got != "custom-proxy-model" {
		t.Fatalf("configured model = %v, want TOKLESS_PROXY_MODEL value", got)
	}
	if !ClineProxyWired() {
		t.Fatal("cline proxy not wired with custom proxy model")
	}
	if !RemoveClineProxy() {
		t.Fatal("remove failed for custom-model wiring")
	}
}

func TestClineForeignNamespacedEntryNotManagedOrRemoved(t *testing.T) {
	clineProxyTestHome(t)
	file := clineProvidersFile()
	seed := `{"providers":{"` + clineProviderName + `":{"settings":{"provider":"` + clineProviderType + `","apiKey":"sk-foreign-own-key","model":"gpt-4o","baseUrl":"` + ProxyEndpointFor("cline") + `"}}}}`
	if err := util.WriteFile(file, seed); err != nil {
		t.Fatal(err)
	}
	providers := clineProvidersOf(t, seed)
	entry, _ := providers.Get(clineProviderName)
	if clineManagedValues(entry) {
		t.Fatal("foreign tokless-headroom entry recognized as managed")
	}
	if ClineProxyWired() {
		t.Fatal("foreign tokless-headroom entry reported as wired")
	}
	if got := DetectProxy("cline"); got.State == ProxyStateManaged {
		t.Fatalf("foreign entry reported %s (%s)", got.State, got.Detail)
	}
	if RemoveClineProxy() {
		t.Fatal("remove deleted a foreign entry without ownership state")
	}
	if raw, _ := util.ReadFileSafe(file); raw != seed {
		t.Fatalf("foreign entry changed by remove:\n%s", raw)
	}
}

// A genuinely tokless-owned entry (exact desired values) is still detected
// and removed even when the ownership state file is absent.
func TestClineOwnedEntryDetectedAndRemovedWithoutState(t *testing.T) {
	clineProxyTestHome(t)
	file := clineProvidersFile()
	seed := `{"lastUsedProvider":"` + clineProviderName + `","providers":{"` + clineProviderName + `":` + util.StringifyJSON(clineDesiredProvider()) + `}}`
	if err := util.WriteFile(file, seed); err != nil {
		t.Fatal(err)
	}
	if util.Exists(clineProviderStateFile()) {
		t.Fatal("test must start without an ownership state file")
	}
	if !ClineProxyWired() {
		t.Fatal("owned entry not reported as wired")
	}
	if got := DetectProxy("cline"); got.State != ProxyStateManaged {
		t.Fatalf("owned entry state = %s (%s), want %s", got.State, got.Detail, ProxyStateManaged)
	}
	if !RemoveClineProxy() {
		t.Fatal("remove failed for owned entry without ownership state")
	}
	raw, _ := util.ReadFileSafe(file)
	if _, ok := clineProvidersOf(t, raw).Get(clineProviderName); ok {
		t.Fatalf("owned entry left behind after removal:\n%s", raw)
	}
}

// An entry carrying the headroom header but with a model/apiKey that do not
// match the desired values — and no registered BYOK route backing the header
// upstream — is not managed, wired, or removable.
func TestClineHeaderEntryWithMismatchedModelKeyNotManaged(t *testing.T) {
	clineProxyTestHome(t)
	file := clineProvidersFile()
	mk := func(apiKey, model string) string {
		return `{"providers":{"` + clineProviderName + `":{"settings":{"provider":"` + clineProviderType + `","apiKey":"` + apiKey + `","model":"` + model + `","baseUrl":"` + ProxyEndpointFor("cline") + `","headers":{"` + headroomBaseURLHeader + `":"https://api.user.test"}}}}}`
	}
	for _, seed := range []string{
		mk("sk-foreign-own-key", "gpt-4o"),
		// Even with the desired model/apiKey, a header whose upstream has no
		// registered BYOK route is not the desired entry (which has no header).
		mk(proxyWireKey(), clineProxyModel()),
	} {
		if err := util.WriteFile(file, seed); err != nil {
			t.Fatal(err)
		}
		providers := clineProvidersOf(t, seed)
		entry, _ := providers.Get(clineProviderName)
		if clineManagedValues(entry) {
			t.Fatalf("header entry with unproven upstream recognized as managed:\n%s", seed)
		}
		if ClineProxyWired() {
			t.Fatalf("header entry reported as wired:\n%s", seed)
		}
		if RemoveClineProxy() {
			t.Fatalf("remove deleted a header entry without ownership state:\n%s", seed)
		}
		if raw, _ := util.ReadFileSafe(file); raw != seed {
			t.Fatalf("header entry changed by remove:\n%s", raw)
		}
	}
}

func clineEntrySettings(t *testing.T, name string) (entry, settings *util.OrderedMap) {
	t.Helper()
	raw, _ := util.ReadFileSafe(clineProvidersFile())
	v, _ := clineProvidersOf(t, raw).Get(name)
	entry, _ = v.(*util.OrderedMap)
	settings, ok := clineSettingsOf(v)
	if !ok {
		t.Fatalf("no %s entry:\n%s", name, raw)
	}
	return entry, settings
}

// Issue #133: disable must work without the env values used at wiring time.
func TestClineRemovesEntryWithoutOriginalEnv(t *testing.T) {
	clineProxyTestHome(t)
	t.Setenv("TOKLESS_PROXY_MODEL", "custom-model")
	t.Setenv("TOKLESS_PROXY_KEY", "custom-key")
	seed := `{"version":1,"lastUsedProvider":"openai-compatible","providers":{"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"user-key","model":"user-model","baseUrl":"https://api.user.test/v1"}}}}`
	if err := util.WriteFile(clineProvidersFile(), seed); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("configure failed")
	}
	if _, settings := clineEntrySettings(t, clineProviderName); settingsValue(settings, "apiKey") != "custom-key" || settingsValue(settings, "model") != "custom-model" {
		t.Fatalf("explicit env values not used: %s", util.StringifyJSON(settings))
	}
	t.Setenv("TOKLESS_PROXY_MODEL", "")
	t.Setenv("TOKLESS_PROXY_KEY", "")
	if got := DetectProxy("cline"); !ClineProxyWired() || got.State != ProxyStateManaged {
		t.Fatalf("not recognized without env: %s", got.State)
	}
	if changed, _ := ConfigureClineProxy(); changed {
		t.Fatal("second configure should be a no-op")
	}
	if !RemoveClineProxy() {
		t.Fatal("remove failed without the original env values")
	}
	raw, _ := util.ReadFileSafe(clineProvidersFile())
	got, _ := util.ParseJsonc(raw)
	want, _ := util.ParseJsonc(seed)
	if !jsonValueEqual(got, want) {
		t.Fatalf("config not restored:\n%s", raw)
	}
}

// Cline rejects and overwrites providers.json when version or updatedAt is
// missing, and only uses an entry whose settings.provider matches its name.
func TestClineEntryHasShapeClineAccepts(t *testing.T) {
	oldEntry := `{"settings":{"provider":"openai-compatible","apiKey":"tokless","model":"` + clineDefaultModel + `","baseUrl":"` + ProxyEndpointFor("cline") + `"}}`
	user := `"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"user-key","model":"user-model","baseUrl":"https://api.user.test/v1"}}`
	for _, tc := range []struct {
		name, seed, state, key string
	}{
		{"no file", "", "", "custom-key"},
		{"user provider", `{"version":1,"lastUsedProvider":"openai-compatible","providers":{` + user + `}}`, "", "user-key"},
		{"entry from older version", `{"version":1,"lastUsedProvider":"tokless-headroom","providers":{` + user + `,"tokless-headroom":` + oldEntry + `}}`, `{"provider":null,"lastUsedProvider":"openai-compatible"}`, "user-key"},
		{"older entry with custom model", `{"version":1,"lastUsedProvider":"tokless-headroom","providers":{` + user + `,"tokless-headroom":` + strings.Replace(oldEntry, clineDefaultModel, "custom-model", 1) + `}}`, `{"provider":null,"lastUsedProvider":"openai-compatible"}`, "user-key"},
		{"older entry without state", `{"version":1,"lastUsedProvider":"tokless-headroom","providers":{"openai-compatible":{"settings":{"provider":"openai-compatible","model":"user-model"}},"tokless-headroom":` + oldEntry + `}}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clineProxyTestHome(t)
			if tc.key == "custom-key" {
				t.Setenv("TOKLESS_PROXY_KEY", tc.key)
			}
			for file, content := range map[string]string{clineProvidersFile(): tc.seed, clineProviderStateFile(): tc.state} {
				if content != "" {
					if err := util.WriteFile(file, content); err != nil {
						t.Fatal(err)
					}
				}
			}
			if changed, _ := ConfigureClineProxy(); !changed {
				t.Fatal("configure failed")
			}
			entry, settings := clineEntrySettings(t, clineProviderName)
			updatedAt, _ := entry.Get("updatedAt")
			if s, _ := updatedAt.(string); s == "" || settingsValue(settings, "provider") != clineProviderName || (tc.key != "" && settingsValue(settings, "apiKey") != tc.key) {
				t.Fatalf("unusable entry: %s", util.StringifyJSON(entry))
			}
			if got := DetectProxy("cline"); got.State != ProxyStateManaged {
				t.Fatalf("state = %s", got.State)
			}
			raw, _ := util.ReadFileSafe(clineProvidersFile())
			cfg, _ := util.ParseJsonc(raw)
			if _, ok := cfg.Get("version"); !ok {
				t.Fatalf("version missing:\n%s", raw)
			}
			if changed, _ := ConfigureClineProxy(); changed {
				t.Fatal("second configure should be a no-op")
			}
			if !RemoveClineProxy() || ClineProxyWired() {
				t.Fatal("remove failed")
			}
			if _, ok := util.ReadBYOKRoute("cline:" + clineProviderName); ok {
				t.Fatal("BYOK route left behind")
			}
		})
	}
}

func TestClineRoutesUserProvider(t *testing.T) {
	for _, tc := range []struct {
		name, base, model   string
		wired               bool
		upstream, pathValue any
	}{
		{"v1 base", `"baseUrl":"https://api.user.test/api/v1"`, "", true, "https://api.user.test/api", nil},
		{"no base", `"timeout":1`, "", true, "https://api.openai.com", nil},
		{"loopback http", `"baseUrl":"http://127.0.0.1:1234/v1"`, "", true, "http://127.0.0.1:1234", nil},
		{"base without v1", `"baseUrl":"https://api.user.test/v1beta/openai"`, "", true, "https://api.user.test/v1beta/openai", "/chat/completions"},
		{"model override", `"baseUrl":"https://api.user.test/v1"`, "custom-model", true, "https://api.user.test", nil},
		{"already proxied", `"baseUrl":"` + ProxyEndpointFor("cline") + `"`, "", true, nil, nil},
		{"lan http", `"baseUrl":"http://192.168.1.5:8000/v1"`, "", false, nil, nil},
		{"odd https port", `"baseUrl":"https://api.user.test:9443/v1"`, "", false, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clineProxyTestHome(t)
			t.Setenv("TOKLESS_PROXY_MODEL", tc.model)
			seed := `{"version":1,"lastUsedProvider":"openai-compatible","providers":{"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"user-key","model":"user-model",` + tc.base + `}}}}`
			if err := util.WriteFile(clineProvidersFile(), seed); err != nil {
				t.Fatal(err)
			}
			if changed, _ := ConfigureClineProxy(); changed != tc.wired || ClineProxyWired() != tc.wired {
				t.Fatalf("changed=%v wired=%v, want %v", changed, ClineProxyWired(), tc.wired)
			}
			if !tc.wired {
				if raw, _ := util.ReadFileSafe(clineProvidersFile()); raw != seed || util.Exists(clineProviderStateFile()) {
					t.Fatalf("unroutable provider changed:\n%s", raw)
				}
				return
			}
			_, settings := clineEntrySettings(t, clineProviderName)
			headers, _ := settingsValue(settings, "headers").(*util.OrderedMap)
			if headers == nil {
				headers = util.NewOrderedMap()
			}
			model := "user-model"
			if tc.model != "" {
				model = tc.model
			}
			if settingsValue(headers, headroomBaseURLHeader) != tc.upstream || settingsValue(headers, "x-headroom-original-path") != tc.pathValue ||
				settingsValue(settings, "apiKey") != "user-key" || settingsValue(settings, "model") != model {
				t.Fatalf("wrong route: %s", util.StringifyJSON(settings))
			}
			raw, _ := util.ReadFileSafe(clineProvidersFile())
			if err := util.WriteFile(clineProvidersFile(), strings.ReplaceAll(raw, model, "changed-in-cline")); err != nil {
				t.Fatal(err)
			}
			if !RemoveClineProxy() || ClineProxyWired() {
				t.Fatal("remove failed after the model changed inside Cline")
			}
		})
	}
}

// Without a user provider or key our entry could only fail, so Cline is left alone.
func TestClineWithoutProviderIsNotWired(t *testing.T) {
	clineProxyTestHome(t)
	if changed, _ := ConfigureClineProxy(); changed || ClineProxyWired() || util.Exists(clineProvidersFile()) || util.Exists(clineProviderStateFile()) {
		t.Fatal("placeholder provider was wired")
	}
	old := `{"lastUsedProvider":"tokless-headroom","providers":{"tokless-headroom":{"settings":{"provider":"openai-compatible","apiKey":"tokless","model":"` + clineDefaultModel + `","baseUrl":"` + ProxyEndpointFor("cline") + `"}}}}`
	if err := util.WriteFile(clineProvidersFile(), old); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(clineProviderStateFile(), `{"provider":null,"lastUsedProvider":null}`); err != nil {
		t.Fatal(err)
	}
	ConfigureClineProxy()
	if raw, _ := util.ReadFileSafe(clineProvidersFile()); strings.Contains(raw, clineProviderName) {
		t.Fatalf("broken entry from an older version left behind:\n%s", raw)
	}
}

func TestClineRemoveKeepsProviderSelectedAfterWiring(t *testing.T) {
	clineProxyTestHome(t)
	if err := util.WriteFile(clineProvidersFile(), `{"version":1,"lastUsedProvider":"openai-compatible","providers":{"anthropic":{},"openai-compatible":{"settings":{"provider":"openai-compatible","apiKey":"k","model":"m"}}}}`); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureClineProxy(); !changed {
		t.Fatal("configure failed")
	}
	raw, _ := util.ReadFileSafe(clineProvidersFile())
	if err := util.WriteFile(clineProvidersFile(), strings.Replace(raw, `"lastUsedProvider": "`+clineProviderName+`"`, `"lastUsedProvider": "anthropic"`, 1)); err != nil {
		t.Fatal(err)
	}
	if !RemoveClineProxy() {
		t.Fatal("remove failed")
	}
	raw, _ = util.ReadFileSafe(clineProvidersFile())
	cfg, _ := util.ParseJsonc(raw)
	if got, _ := cfg.Get("lastUsedProvider"); got != "anthropic" {
		t.Fatalf("active provider = %v, want anthropic", got)
	}
}
