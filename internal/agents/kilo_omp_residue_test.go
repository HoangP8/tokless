package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// F4: when the transport-plugin removal fails after the native remove
// already deleted the kilo: routes, the rollback must restore the
// routes too - not just the config file and the stash. Otherwise the
// restored config points at routes that no longer exist.
func TestRemoveKiloProxyRollbackRestoresDeletedRoutes(t *testing.T) {
	kiloProxyTestHome(t)
	p := util.KiloPathsResolved()
	if err := util.EnsureDir(p.Dir); err != nil {
		t.Fatal(err)
	}
	upstream := normalizedHeadroomUpstream("https://api.acme.example/api/v1", "openai-completions")
	route, _, err := util.UpsertBYOKRoute("kilo:acme", "openai-chat", upstream)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = util.DeleteBYOKRoute("kilo:acme") })

	headers := util.NewOrderedMap()
	headers.Set(headroomBaseURLHeader, upstream)
	headers.Set("X-Tokless-Route", util.BYOKRouteHeader(route))
	options := util.NewOrderedMap()
	options.Set("baseURL", util.BYOKGatewayEndpoint())
	options.Set("headers", headers)
	provider := util.NewOrderedMap()
	provider.Set("options", options)
	providers := util.NewOrderedMap()
	providers.Set("acme", provider)
	cfg := util.NewOrderedMap()
	cfg.Set("provider", providers)
	if err := util.WriteFile(p.Config, util.StringifyJSON(cfg)); err != nil {
		t.Fatal(err)
	}
	if err := saveProxyRouteStash("kilo", map[string]proxyRouteStashEntry{
		"acme": {File: p.Config, Provider: "acme", BaseURL: "https://api.acme.example/api/v1", Upstream: upstream, BaseKey: "baseURL"},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = saveProxyRouteStash("kilo", nil) })

	// Transport plugin wired in opencode.jsonc, but its wrapper path is
	// a non-empty directory, so plugin removal fails after the native
	// remove has already run.
	opencodeConfig := filepath.Join(p.Dir, "opencode.jsonc")
	entryJSON, _ := json.Marshal(kiloTransportPluginEntry())
	if err := util.WriteFile(opencodeConfig, `{"plugin":[`+string(entryJSON)+`]}`); err != nil {
		t.Fatal(err)
	}
	wrapperDir := kiloTransportPluginPath()
	if err := util.EnsureDir(wrapperDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wrapperDir, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !kiloTransportPluginPresent() {
		t.Fatal("plugin entry not detected")
	}

	if RemoveKiloProxy() {
		t.Fatal("remove must report failure when plugin removal fails")
	}
	got, ok := util.ReadBYOKRoute("kilo:acme")
	if !ok {
		t.Fatal("rollback lost the kilo:acme route")
	}
	if got.Upstream != upstream {
		t.Fatalf("restored route upstream = %q, want %q", got.Upstream, upstream)
	}
	raw, _ := util.ReadFileSafe(p.Config)
	if !strings.Contains(raw, util.BYOKGatewayEndpoint()) {
		t.Fatalf("config not restored to wired state:\n%s", raw)
	}
}

// F8: configure->remove on a fresh OMP config (no previous model role)
// must not leave an empty `default:` role behind in the config.yml
// tokless itself created.
func TestOmpConfigureRemoveLeavesNoEmptyRole(t *testing.T) {
	ompProxyTestHome(t)
	models := "providers:\n"
	if err := util.WriteFile(ompModelsFile(), models); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed {
		t.Fatal("configure reported no change")
	}
	raw, _ := util.ReadFileSafe(ompConfigFile())
	if !strings.Contains(raw, "default: "+ompRoleTarget()) {
		t.Fatalf("role not written by configure:\n%s", raw)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != models && got != "" {
		t.Fatalf("models.yml not restored:\n%s", got)
	}
	raw, _ = util.ReadFileSafe(ompConfigFile())
	if strings.Contains(raw, "default:") || strings.Contains(raw, "modelRoles") {
		t.Fatalf("empty role residue left in config.yml:\n%q", raw)
	}
}
