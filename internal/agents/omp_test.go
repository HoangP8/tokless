package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
	"gopkg.in/yaml.v3"
)

func setOmpTestHome(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	t.Helper()
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
}

func TestOmpPathsAndManifest(t *testing.T) {
	setOmpTestHome(t)
	want := filepath.Join(util.Home(), ".omp", "agent")
	if ompAgentDir() != want || ompMcpFile() != filepath.Join(want, "mcp.json") || ompExtensionsDir() != filepath.Join(want, "extensions") {
		t.Fatal("wrong OMP paths")
	}
	a := core.GetAgent("omp")
	if a == nil || a.Label != "Oh My Pi" || a.CLIBin != "omp" || a.Homepage != "https://github.com/can1357/oh-my-pi" {
		t.Fatal("wrong OMP manifest")
	}
}

func TestOmpAgentDirPrecedenceAndProfile(t *testing.T) {
	setOmpTestHome(t)
	t.Setenv("PI_CODING_AGENT_DIR", "~/pi-agent")
	t.Setenv("PI_CONFIG_DIR", "pi-config")
	t.Setenv("OMP_PROFILE", "work")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-config", "profiles", "work", "agent"); got != want {
		t.Fatalf("named profile must override PI_CODING_AGENT_DIR: %q", got)
	}
	t.Setenv("OMP_PROFILE", "default")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-agent"); got != want {
		t.Fatalf("default profile uses PI_CODING_AGENT_DIR: %q", got)
	}
	t.Setenv("PI_CODING_AGENT_DIR", "")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-config", "agent"); got != want {
		t.Fatalf("default profile path: %q", got)
	}
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "personal")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-config", "agent"); got != want {
		t.Fatalf("set empty OMP_PROFILE must override PI_PROFILE: %q", got)
	}
	t.Setenv("OMP_PROFILE", "personal")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-config", "profiles", "personal", "agent"); got != want {
		t.Fatalf("PI_PROFILE: %q", got)
	}
	if err := os.Unsetenv("OMP_PROFILE"); err != nil {
		t.Fatal(err)
	}
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-config", "profiles", "personal", "agent"); got != want {
		t.Fatalf("PI_PROFILE fallback: %q", got)
	}
	t.Setenv("OMP_PROFILE", "../unsafe")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), "pi-config", "agent"); got != want {
		t.Fatalf("invalid profile must use default: %q", got)
	}
	t.Setenv("OMP_PROFILE", "default")
	t.Setenv("PI_CONFIG_DIR", ".config/omp")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), ".config", "omp", "agent"); got != want {
		t.Fatalf("nested config root: %q", got)
	}
	absoluteRoot := filepath.Join(t.TempDir(), "omp")
	t.Setenv("PI_CONFIG_DIR", absoluteRoot)
	if got, want := ompAgentDir(), filepath.Join(absoluteRoot, "agent"); got != want {
		t.Fatalf("absolute config root: %q", got)
	}
	t.Setenv("PI_CONFIG_DIR", "~/.config/omp")
	if got, want := ompAgentDir(), filepath.Join(util.Home(), ".config", "omp", "agent"); got != want {
		t.Fatalf("tilde config root: %q", got)
	}
}

func TestConfigureOmpMcpPreservesConfigAndBoundsContextMode(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	_ = util.WriteFile(ompMcpFile(), `{"keep":true,"mcpServers":{"user":{"command":"keep"}}}`)
	if changed, _, _ := ConfigureOmpMcp("codegraph"); !changed {
		t.Fatal("codegraph not configured")
	}
	if changed, _, _ := ConfigureOmpMcp("codegraph"); changed {
		t.Fatal("codegraph not idempotent")
	}
	if changed, _, _ := ConfigureOmpMcp("context-mode"); !changed {
		t.Fatal("context-mode not configured")
	}
	raw, _ := util.ReadFileSafe(ompMcpFile())
	for _, want := range []string{"\"keep\"", "\"user\"", "\"type\":\"stdio\"", "run-mcp", "--agent", "omp", "--context-mode"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q: %s", want, raw)
		}
	}
	if strings.Contains(raw, "enabledTools") {
		t.Fatalf("OMP MCP schema must not contain enabledTools: %s", raw)
	}
	cfg := util.TryParseJsonc(raw)
	servers, _ := cfg.Get("mcpServers")
	codegraph, _ := servers.(*util.OrderedMap).Get("codegraph")
	contextMode, _ := servers.(*util.OrderedMap).Get("context-mode")
	for _, tc := range []struct {
		name  string
		entry any
		want  []string
	}{
		{"codegraph", codegraph, []string{"run-mcp", "--agent", "omp"}},
		{"context-mode", contextMode, []string{"run-mcp", "--context-mode"}},
	} {
		em := tc.entry.(*util.OrderedMap)
		args, _ := em.Get("args")
		got, ok := ompStrings(args)
		if !ok {
			t.Fatalf("%s invalid proxy args", tc.name)
		}
		if len(got) < len(tc.want) {
			t.Fatalf("%s proxy args: %v", tc.name, got)
		}
		for i, want := range tc.want {
			if got[i] != want {
				t.Fatalf("%s proxy args: %v", tc.name, got)
			}
		}
	}
	if !RemoveOmpMcp("codegraph") || OmpMcpHas("codegraph") || !OmpMcpHas("context-mode") {
		t.Fatal("surgical removal failed")
	}
}

func TestRemoveOmpMcpRemovesProjectmem(t *testing.T) {
	setOmpTestHome(t)
	if changed, _, _ := ConfigureOmpMcp("projectmem"); !changed || !OmpMcpHas("projectmem") {
		t.Fatal("projectmem not configured")
	}
	if !RemoveOmpMcp("projectmem") || OmpMcpHas("projectmem") {
		t.Fatal("projectmem not removed")
	}
}

func TestOmpCodegraphTargetAcceptsWindowsNpxShim(t *testing.T) {
	if !ompCodegraphTarget([]string{"cmd", "/c", "npx.cmd", "--no-install", "@colbymchenry/codegraph", "serve", "--mcp"}) {
		t.Fatal("Windows npx shim must be recognized as managed CodeGraph target")
	}
}

func TestOmpProfileRejectsWindowsReservedNames(t *testing.T) {
	setOmpTestHome(t)
	for _, profile := range []string{"work.", "CON", "prn.md", "AUX", "NUL.txt", "COM0", "com0.json", "COM1", "com9.json", "LPT0", "lpt0.cfg", "LPT1", "lpt9.cfg"} {
		t.Run(profile, func(t *testing.T) {
			t.Setenv("OMP_PROFILE", profile)
			if got := ompProfile(); got != "" {
				t.Fatalf("invalid profile %q accepted as %q", profile, got)
			}
		})
	}
}

func TestOmpMcpRepairsDisabledManagedEntry(t *testing.T) {
	setOmpTestHome(t)
	if changed, _, _ := ConfigureOmpMcp("context-mode"); !changed {
		t.Fatal("configure")
	}
	raw, _ := util.ReadFileSafe(ompMcpFile())
	cfg := util.TryParseJsonc(raw)
	servers, _ := cfg.Get("mcpServers")
	entry, _ := servers.(*util.OrderedMap).Get("context-mode")
	entry.(*util.OrderedMap).Set("enabled", false)
	_ = util.WriteFile(ompMcpFile(), util.StringifyJSON(cfg))
	if OmpMcpHas("context-mode") {
		t.Fatal("disabled entry must not verify")
	}
	if changed, _, _ := ConfigureOmpMcp("context-mode"); !changed || !OmpMcpHas("context-mode") {
		t.Fatal("disabled managed entry not repaired")
	}
}

func TestOmpMcpPreservesMalformedArgs(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	raw := `{"mcpServers":{"codegraph":{"type":"stdio","command":"tokless","args":["run-mcp","--agent","omp",7,"serve","--mcp"]}}}`
	_ = util.WriteFile(ompMcpFile(), raw)
	if changed, _, _ := ConfigureOmpMcp("codegraph"); changed {
		t.Fatal("must not overwrite malformed user target")
	}
	if RemoveOmpMcp("codegraph") {
		t.Fatal("must not remove malformed user target")
	}
	got, _ := util.ReadFileSafe(ompMcpFile())
	if got != raw {
		t.Fatalf("malformed user target changed: %s", got)
	}
}

func TestOmpMcpPreservesUserServer(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	user := `{"type":"stdio","command":"user-server","args":["x"]}`
	_ = util.WriteFile(ompMcpFile(), `{"mcpServers":{"codegraph":`+user+`}}`)
	if changed, _, _ := ConfigureOmpMcp("codegraph"); changed {
		t.Fatal("must not overwrite user server")
	}
	if RemoveOmpMcp("codegraph") {
		t.Fatal("must not remove user server")
	}
	raw, _ := util.ReadFileSafe(ompMcpFile())
	if !strings.Contains(raw, "user-server") {
		t.Fatalf("user server lost: %s", raw)
	}
}

func TestOmpMcpPreservesGenericToklessCollision(t *testing.T) {
	setOmpTestHome(t)
	_ = util.EnsureDir(ompAgentDir())
	for _, tc := range []struct {
		name   string
		toolID string
		args   string
	}{
		{"codegraph", "codegraph", `["run-mcp","--agent","omp","other-server"]`},
		{"context-mode", "context-mode", `["run-mcp","--context-mode","other-server"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = util.WriteFile(ompMcpFile(), `{"mcpServers":{"`+tc.toolID+`":{"type":"stdio","command":"tokless","args":`+tc.args+`}}}`)
			if changed, _, _ := ConfigureOmpMcp(tc.toolID); changed {
				t.Fatal("must not overwrite generic tokless collision")
			}
			if RemoveOmpMcp(tc.toolID) {
				t.Fatal("must not remove generic tokless collision")
			}
		})
	}
}

func TestOmpProxyForeignHeadroomRefusedPreservesFiles(t *testing.T) {
	fields := ompManagedHeadroomFields()
	cases := []struct {
		name   string
		models string
	}{
		{
			name:   "foreign provider",
			models: "providers:\n  headroom:\n    name: Headroom\n    headers:\n      x-user: keep\n    models:\n      - id: user-model\n  openai:\n    baseUrl: https://api.openai.com/v1\n",
		},
		{
			name:   "user discovery type and extras",
			models: "providers:\n  headroom:\n    name: Headroom\n    discovery:\n      type: " + ompDiscoveryType + "\n      refresh: 60\n",
		},
		{
			name:   "discovery without type",
			models: "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      refresh: 60\n",
		},
		{
			name:   "scalar discovery",
			models: "providers:\n  headroom:\n    name: Headroom\n    discovery: user-value\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ompProxyTestHome(t)
			config := "modelRoles:\n  default: user/model\n"
			if err := util.WriteFile(ompModelsFile(), tc.models); err != nil {
				t.Fatal(err)
			}
			if err := util.WriteFile(ompConfigFile(), config); err != nil {
				t.Fatal(err)
			}
			if changed, _ := ConfigureOmpProxy(); changed || OmpProxyWired() {
				t.Fatal("foreign headroom provider must refuse configure")
			}
			if got, _ := util.ReadFileSafe(ompModelsFile()); got != tc.models {
				t.Fatalf("models.yml changed on refused configure:\n%s", got)
			}
			if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
				t.Fatalf("config.yml changed on refused configure:\n%s", got)
			}
			if util.Exists(ompRoleStateFile()) {
				t.Fatal("refused configure must not write ownership state")
			}
			assertOmpHeadroomNoNull(t, tc.models)
		})
	}
}

func TestOmpProxyForeignDiscoveryTypeRefused(t *testing.T) {
	ompProxyTestHome(t)
	raw := "providers:\n  headroom:\n    name: Headroom\n    discovery:\n      type: user-discovery\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	config := "modelRoles:\n  default: user/model\n"
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); changed || OmpProxyWired() {
		t.Fatal("foreign discovery type must block configure")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != raw {
		t.Fatalf("models.yml changed on refused configure:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("config.yml changed on refused configure:\n%s", got)
	}
}

func TestOmpProxyScalarHeadroomRefused(t *testing.T) {
	ompProxyTestHome(t)
	raw := "providers:\n  headroom: user-value\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); changed {
		t.Fatal("scalar headroom provider must block configure")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != raw {
		t.Fatalf("scalar headroom provider changed:\n%s", got)
	}
}

func TestOmpProxyForeignRolePreservedOnRemove(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.WriteFile(ompModelsFile(), "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n  fallback: keep\n"
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	if changed, _ := ConfigureOmpProxy(); changed {
		t.Fatal("second configure should be a no-op")
	}
	if !RemoveOmpProxy() || OmpProxyWired() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompConfigFile())
	if got != config {
		t.Fatalf("foreign default role not preserved on unwire:\n%s", got)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("role state must be cleared after remove")
	}
	if RemoveOmpProxy() {
		t.Fatal("second remove must be a no-op")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("foreign default role deleted by second remove:\n%s", got)
	}
}

func TestOmpProxyRemoveWithoutStateLeavesForeignProviderAndRole(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	raw := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: openai-models-list\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n"
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if RemoveOmpProxy() {
		t.Fatal("remove without ownership state must not touch provider or role")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != raw {
		t.Fatalf("provider with no ownership state must be left alone:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("role with no ownership state must be left alone:\n%s", got)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("remove must not fabricate ownership state")
	}
	assertOmpHeadroomNoNull(t, raw)
}

func TestOmpProxyPreexistingExactProviderAndRolePreservedOnRemove(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	raw := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); changed {
		t.Fatal("already managed provider and role configure must be a no-op")
	}
	if !util.Exists(ompRoleStateFile()) {
		t.Fatal("preexisting provider/role ownership state not recorded")
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove should clear ownership state")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != raw {
		t.Fatalf("preexisting provider changed on remove:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("preexisting role changed on remove:\n%s", got)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("role state must be cleared after remove")
	}
	assertOmpWiredSchema(t, raw, config)
	if RemoveOmpProxy() {
		t.Fatal("second remove must be a no-op")
	}
}

func TestOmpProxyPreexistingExactProviderWithForeignExtrasPreservedOnRemove(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	raw := "providers:\n  headroom:\n    name: Headroom\n    headers:\n      x-user: keep\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n      refresh: 60\n    models:\n      - id: user-model\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); changed {
		t.Fatal("already managed provider configure must be a no-op")
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove should clear ownership state")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != raw {
		t.Fatalf("preexisting provider data stripped on remove:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("preexisting role changed on remove:\n%s", got)
	}
	assertOmpHeadroomNoNull(t, raw)
}

func TestOmpProxyRemovePreservesUserChangedRole(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.WriteFile(ompModelsFile(), "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), "modelRoles:\n  default: user/model\n"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	if err := util.WriteFile(ompConfigFile(), "modelRoles:\n  default: other/model\n"); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompConfigFile())
	if !strings.Contains(got, "default: other/model") {
		t.Fatalf("user-changed role overwritten on unwire:\n%s", got)
	}
}

func TestOmpProxyAbsentRoleRemovedNotEmptied(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.WriteFile(ompModelsFile(), "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), "modelRoles:\n  fallback: keep\n"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompConfigFile())
	if strings.Contains(got, "default:") || !strings.Contains(got, "fallback: keep") {
		t.Fatalf("absent prior role must be removed, siblings kept:\n%s", got)
	}
}

func TestOmpProxyLegacyRoleStateRestores(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	raw := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: openai-models-list\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), "modelRoles:\n  default: "+ompRoleTarget()+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), "user/model"); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompConfigFile())
	if !strings.Contains(got, "default: user/model") {
		t.Fatalf("legacy role state not restored:\n%s", got)
	}
}

func TestOmpYamlRemoveHeadroomKeepsComments(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	managed := "    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	cases := []struct {
		name          string
		raw           string
		comment       string
		headroomStays bool
		wantRemoved   bool
	}{
		{
			name:        "sibling comment before next provider",
			raw:         "providers:\n  headroom:\n" + managed + "  # sibling comment\n  openai:\n    baseUrl: https://api.openai.com/v1\n",
			comment:     "  # sibling comment",
			wantRemoved: true,
		},
		{
			name:        "trailing comment at EOF",
			raw:         "providers:\n  headroom:\n" + managed + "  # trailing comment",
			comment:     "  # trailing comment",
			wantRemoved: true,
		},
		{
			name:          "comment between discovery and models",
			raw:           "providers:\n  headroom:\n" + managed + "    # between discovery and models\n    models:\n      - id: user-model\n",
			comment:       "    # between discovery and models",
			headroomStays: true,
			wantRemoved:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := ompYamlRemoveHeadroom(tc.raw)
			if removed != tc.wantRemoved {
				t.Fatalf("remove = %v, want %v:\n%s", removed, tc.wantRemoved, got)
			}
			if !strings.Contains(got, tc.comment) {
				t.Fatalf("comment lost:\n%s", got)
			}
			assertOmpHeadroomNoNull(t, got)
			if tc.headroomStays {
				if got != tc.raw {
					t.Fatalf("adopted headroom block changed:\n%s", got)
				}
				if !strings.Contains(got, "  headroom:") {
					t.Fatalf("foreign models provider deleted:\n%s", got)
				}
				if !strings.Contains(got, "discovery:") {
					t.Fatalf("managed discovery removed from adopted provider:\n%s", got)
				}
				assertOmpWiredSchema(t, got, "modelRoles:\n  default: "+ompRoleTarget()+"\n")
			} else {
				if strings.Contains(got, "headroom:") || strings.Contains(got, "discovery:") {
					t.Fatalf("headroom block not deleted:\n%s", got)
				}
			}
		})
	}
}

func TestOmpProxyUnreadableStateOrConfigNoWrite(t *testing.T) {
	t.Run("role state", func(t *testing.T) {
		ompProxyTestHome(t)
		models := "models:\n  x: y\n"
		config := "modelRoles:\n  default: user/model\n"
		if err := util.WriteFile(ompModelsFile(), models); err != nil {
			t.Fatal(err)
		}
		if err := util.WriteFile(ompConfigFile(), config); err != nil {
			t.Fatal(err)
		}
		if err := util.EnsureDir(ompRoleStateFile()); err != nil {
			t.Fatal(err)
		}
		if changed, _ := ConfigureOmpProxy(); changed {
			t.Fatal("configure must refuse unreadable role state")
		}
		if got, _ := util.ReadFileSafe(ompModelsFile()); got != models {
			t.Fatalf("models.yml changed with unreadable role state:\n%s", got)
		}
		if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
			t.Fatalf("config.yml changed with unreadable role state:\n%s", got)
		}
	})
	t.Run("config", func(t *testing.T) {
		ompProxyTestHome(t)
		models := "models:\n  x: y\n"
		if err := util.WriteFile(ompModelsFile(), models); err != nil {
			t.Fatal(err)
		}
		if err := util.EnsureDir(ompConfigFile()); err != nil {
			t.Fatal(err)
		}
		if changed, _ := ConfigureOmpProxy(); changed {
			t.Fatal("configure must refuse unreadable config.yml")
		}
		if got, _ := util.ReadFileSafe(ompModelsFile()); got != models {
			t.Fatalf("models.yml changed with unreadable config.yml:\n%s", got)
		}
		if info, err := os.Stat(ompConfigFile()); err != nil || !info.IsDir() {
			t.Fatalf("unreadable config.yml was replaced: %v", err)
		}
	})
}

func TestOmpProxyFlowYAMLRefusedNoWrite(t *testing.T) {
	t.Run("flow providers", func(t *testing.T) {
		ompProxyTestHome(t)
		models := "providers: {openai: {baseUrl: https://api.openai.com/v1}}\n"
		config := "modelRoles:\n  default: user/model\n"
		if err := util.WriteFile(ompModelsFile(), models); err != nil {
			t.Fatal(err)
		}
		if err := util.WriteFile(ompConfigFile(), config); err != nil {
			t.Fatal(err)
		}
		if changed, _ := ConfigureOmpProxy(); changed {
			t.Fatal("flow providers must refuse configure")
		}
		if got, _ := util.ReadFileSafe(ompModelsFile()); got != models {
			t.Fatalf("flow providers changed:\n%s", got)
		}
		if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
			t.Fatalf("config changed on refused flow providers:\n%s", got)
		}
	})
	t.Run("flow modelRoles", func(t *testing.T) {
		ompProxyTestHome(t)
		models := "models:\n  x: y\n"
		config := "modelRoles: {default: user/model}\n"
		if err := util.WriteFile(ompModelsFile(), models); err != nil {
			t.Fatal(err)
		}
		if err := util.WriteFile(ompConfigFile(), config); err != nil {
			t.Fatal(err)
		}
		if changed, _ := ConfigureOmpProxy(); changed {
			t.Fatal("flow modelRoles must refuse configure")
		}
		if got, _ := util.ReadFileSafe(ompModelsFile()); got != models {
			t.Fatalf("models changed on refused flow modelRoles:\n%s", got)
		}
		if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
			t.Fatalf("flow modelRoles changed:\n%s", got)
		}
	})
}

func TestOmpProxyRoleStateKeptWhenRestoreWriteFails(t *testing.T) {
	ompProxyTestHome(t)
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n"
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ompRoleState{mode: "value", prev: "user/model"}.encode()); err != nil {
		t.Fatal(err)
	}
	oldWrite := ompWriteFile
	ompWriteFile = func(string, string) error { return os.ErrPermission }
	t.Cleanup(func() { ompWriteFile = oldWrite })
	if RemoveOmpProxy() {
		t.Fatal("failed restore write must not report success")
	}
	if !util.Exists(ompRoleStateFile()) {
		t.Fatal("role state deleted even though restore write failed")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("config changed despite failed restore write:\n%s", got)
	}
	ompWriteFile = oldWrite
	if !RemoveOmpProxy() {
		t.Fatal("retry should restore the role")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); !strings.Contains(got, "default: user/model") {
		t.Fatalf("role not restored on retry:\n%s", got)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("role state not cleared after successful restore")
	}
}

func TestOmpProxyRemoveMissingConfigClearsRoleState(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.WriteFile(ompRoleStateFile(), ompRoleState{mode: "value", prev: "user/model"}.encode()); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove should clear role state when config.yml is absent")
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("role state kept despite missing config.yml")
	}
	if util.Exists(ompConfigFile()) {
		t.Fatal("remove created config.yml")
	}
}

func TestOmpProxyRemoveUnreadableConfigKeepsRoleState(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.EnsureDir(ompConfigFile()); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ompRoleState{mode: "value", prev: "user/model"}.encode()); err != nil {
		t.Fatal(err)
	}
	if RemoveOmpProxy() {
		t.Fatal("remove must not report success when config.yml cannot be read")
	}
	if !util.Exists(ompRoleStateFile()) {
		t.Fatal("role state deleted although config.yml could not be restored")
	}
	if info, err := os.Stat(ompConfigFile()); err != nil || !info.IsDir() {
		t.Fatalf("unreadable config.yml was replaced: %v", err)
	}
}

func TestOmpRoleStateEncodeDecode(t *testing.T) {
	cases := []struct {
		name   string
		in     ompRoleState
		encode bool
		raw    string
		want   ompRoleState
	}{
		{name: "absent round-trip", in: ompRoleState{mode: "absent"}, encode: true, want: ompRoleState{mode: "absent"}},
		{name: "value round-trip", in: ompRoleState{mode: "value", prev: "user/model"}, encode: true, want: ompRoleState{mode: "value", prev: "user/model"}},
		{name: "empty value round-trip", in: ompRoleState{mode: "value"}, encode: true, want: ompRoleState{mode: "value"}},
		{name: "preexisting round-trip", in: ompRoleState{mode: "preexisting"}, encode: true, want: ompRoleState{mode: "preexisting"}},
		{name: "provider preexisting value round-trip", in: ompRoleState{mode: "value", prev: "user/model", providerPreexisting: true}, encode: true, want: ompRoleState{mode: "value", prev: "user/model", providerPreexisting: true}},
		{name: "provider preexisting absent round-trip", in: ompRoleState{mode: "absent", providerPreexisting: true}, encode: true, want: ompRoleState{mode: "absent", providerPreexisting: true}},
		{name: "unknown mode encode no-op", in: ompRoleState{mode: "bogus"}, encode: true, want: ompRoleState{mode: "preexisting"}},
		{name: "unknown mode decode no-op", raw: ompRoleStatePrefix + "bogus\nuser/model\n", want: ompRoleState{mode: "preexisting", providerPreexisting: true}},
		{name: "corrupt provider marker decode no-op", raw: ompProxyStatePrefix + "role=preexisting\nprovider=junk\n", want: ompRoleState{mode: "preexisting", providerPreexisting: true}},
		{name: "provider preexisting raw prev round-trip", in: ompRoleState{mode: "value", prev: ` "user/model" # note`, providerPreexisting: true}, encode: true, want: ompRoleState{mode: "value", prev: ` "user/model" # note`, providerPreexisting: true}},
		{name: "value trailing newline trimmed", raw: ompRoleStatePrefix + "value\nuser/model\n", want: ompRoleState{mode: "value", prev: "user/model"}},
		{name: "empty value raw", raw: ompRoleStatePrefix + "value\n", want: ompRoleState{mode: "value"}},
		{name: "legacy empty", raw: "", want: ompRoleState{mode: "absent"}},
		{name: "legacy value", raw: "user/model", want: ompRoleState{mode: "value", prev: "user/model"}},
		{name: "legacy target", raw: ompRoleTarget(), want: ompRoleState{mode: "preexisting"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.raw
			if tc.encode {
				raw = tc.in.encode()
			}
			if got := decodeOmpRoleState(raw); got != tc.want {
				t.Fatalf("decode(%q) = %+v, want %+v", raw, got, tc.want)
			}
		})
	}
}

func TestOmpProxyCorruptRoleStateNoInjection(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	modelsRaw := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n  fallback: keep\n"
	if err := util.WriteFile(ompModelsFile(), modelsRaw); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ompRoleStatePrefix+"bogus\n  default: injected\n"); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove should clear corrupt state")
	}
	got, _ := util.ReadFileSafe(ompConfigFile())
	if strings.Contains(got, "injected") {
		t.Fatalf("corrupt role state injected a line:\n%s", got)
	}
	if !strings.Contains(got, "default: "+ompRoleTarget()) {
		t.Fatalf("no-op corrupt state changed default role:\n%s", got)
	}
	if gotModels, _ := util.ReadFileSafe(ompModelsFile()); gotModels != modelsRaw {
		t.Fatalf("corrupt role state changed provider:\n%s", gotModels)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("corrupt state not cleared")
	}
}

func TestOmpProxyLegacyEmptyRoleStateRoundTrip(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	modelsRaw := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n  fallback: keep\n"
	if err := util.WriteFile(ompModelsFile(), modelsRaw); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ""); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	gotModels, _ := util.ReadFileSafe(ompModelsFile())
	if strings.Contains(gotModels, "headroom:") {
		t.Fatalf("managed headroom provider not removed:\n%s", gotModels)
	}
	assertOmpHeadroomNoNull(t, gotModels)
	gotConfig, _ := util.ReadFileSafe(ompConfigFile())
	if strings.Contains(gotConfig, "default:") || !strings.Contains(gotConfig, "fallback: keep") {
		t.Fatalf("legacy empty state must remove default role:\n%s", gotConfig)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("legacy empty state not cleared")
	}
}

func TestOmpProxyRewireAfterUserChangesRole(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.WriteFile(ompModelsFile(), "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), "modelRoles:\n  default: user/model\n"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("initial configure failed")
	}
	if err := util.WriteFile(ompConfigFile(), "modelRoles:\n  default: other/model\n"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("rewire after user role change failed")
	}
	if !RemoveOmpProxy() || OmpProxyWired() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompConfigFile())
	if !strings.Contains(got, "default: other/model") {
		t.Fatalf("latest user role not restored:\n%s", got)
	}
}

func TestOmpProxyRemoveAdoptsUserExtendedHeadroomProvider(t *testing.T) {
	ompProxyTestHome(t)
	config := "modelRoles:\n  default: user/model\n"
	if err := util.WriteFile(ompModelsFile(), "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	raw, _ := util.ReadFileSafe(ompModelsFile())
	extended := strings.Replace(raw, "    discovery:\n", "    models:\n      - id: user-model\n    discovery:\n", 1)
	if extended == raw {
		t.Fatalf("test setup failed to extend headroom provider:\n%s", raw)
	}
	if err := util.WriteFile(ompModelsFile(), extended); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove should restore role and clear state")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != extended {
		t.Fatalf("adopted provider changed on unwire:\n%s", got)
	}
	configAfter, _ := util.ReadFileSafe(ompConfigFile())
	if configAfter != config {
		t.Fatalf("role not restored on unwire:\n%s", configAfter)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("state not cleared after unwire")
	}
	assertOmpWiredSchema(t, extended, configAfter)

	if changed, _ := ConfigureOmpProxy(); !changed {
		t.Fatal("rewire should update the role")
	}
	if !RemoveOmpProxy() {
		t.Fatal("second remove failed")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != extended {
		t.Fatalf("adopted provider removed on second unwire:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("role not restored on second unwire:\n%s", got)
	}
	assertOmpWiredSchema(t, extended, config)
}

func TestOmpProxyRemoveModelsWriteFailureKeepsRoleState(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	models := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n  fallback: keep\n"
	if err := util.WriteFile(ompModelsFile(), models); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ompRoleState{mode: "value", prev: " user/model"}.encode()); err != nil {
		t.Fatal(err)
	}
	oldWrite := ompWriteFile
	ompWriteFile = func(path, content string) error {
		if path == ompModelsFile() {
			return os.ErrPermission
		}
		return oldWrite(path, content)
	}
	t.Cleanup(func() { ompWriteFile = oldWrite })
	if RemoveOmpProxy() {
		t.Fatal("models write failure must report failure")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != models {
		t.Fatalf("models.yml changed despite failed write:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("role restored despite models write failure:\n%s", got)
	}
	if !util.Exists(ompRoleStateFile()) {
		t.Fatal("role state deleted despite models write failure")
	}
	ompWriteFile = oldWrite
	if !RemoveOmpProxy() {
		t.Fatal("retry should succeed")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); !strings.Contains(got, "default: user/model") {
		t.Fatalf("role not restored on retry:\n%s", got)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("role state not cleared on retry")
	}
	gotModels, _ := util.ReadFileSafe(ompModelsFile())
	if strings.Contains(gotModels, "headroom:") {
		t.Fatalf("managed provider not removed on retry:\n%s", gotModels)
	}
	assertOmpHeadroomNoNull(t, gotModels)
}

func TestOmpProxyRemoveUnreadableModelsKeepsRoleState(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.EnsureDir(ompModelsFile()); err != nil {
		t.Fatal(err)
	}
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n  fallback: keep\n"
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ompRoleState{mode: "value", prev: " user/model"}.encode()); err != nil {
		t.Fatal(err)
	}
	if RemoveOmpProxy() {
		t.Fatal("unreadable models.yml must report failure")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("role restored despite unreadable models.yml:\n%s", got)
	}
	if !util.Exists(ompRoleStateFile()) {
		t.Fatal("role state deleted despite unreadable models.yml")
	}
	if info, err := os.Stat(ompModelsFile()); err != nil || !info.IsDir() {
		t.Fatalf("unreadable models.yml was replaced: %v", err)
	}
}

func TestOmpProxyRestoreRolePreservesRawValue(t *testing.T) {
	ompProxyTestHome(t)
	config := "modelRoles:\n  default: \"user/model\" # keep me\n  fallback: keep\n"
	if err := util.WriteFile(ompModelsFile(), "models:\n  x: y\n"); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("raw role value not restored:\n%s", got)
	}
}

func TestOmpProxyCorruptProviderMarkerLeavesProvider(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	models := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n  fallback: keep\n"
	if err := util.WriteFile(ompModelsFile(), models); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompRoleStateFile(), ompProxyStatePrefix+"role=preexisting\nprovider=junk\n"); err != nil {
		t.Fatal(err)
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove should clear corrupt state")
	}
	if got, _ := util.ReadFileSafe(ompModelsFile()); got != models {
		t.Fatalf("corrupt provider marker changed provider:\n%s", got)
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("corrupt provider marker changed role:\n%s", got)
	}
	if util.Exists(ompRoleStateFile()) {
		t.Fatal("corrupt state not cleared")
	}
}

func TestOmpProxyTrailingCommentOnTopLevelKeys(t *testing.T) {
	modelCases := []struct {
		name string
		raw  string
	}{
		{name: "empty providers", raw: "providers: # note\n"},
		{name: "existing provider", raw: "providers: # note\n  openai:\n    baseUrl: https://api.openai.com/v1\n"},
	}
	configCases := []struct {
		name string
		raw  string
	}{
		{name: "empty modelRoles", raw: "modelRoles: # note\n"},
		{name: "existing role", raw: "modelRoles: # note\n  fallback: keep\n"},
	}
	for _, mc := range modelCases {
		for _, cc := range configCases {
			t.Run(mc.name+"/"+cc.name, func(t *testing.T) {
				ompProxyTestHome(t)
				if err := util.WriteFile(ompModelsFile(), mc.raw); err != nil {
					t.Fatal(err)
				}
				if err := util.WriteFile(ompConfigFile(), cc.raw); err != nil {
					t.Fatal(err)
				}
				if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
					t.Fatal("configure failed")
				}
				modelsAfter, _ := util.ReadFileSafe(ompModelsFile())
				configAfter, _ := util.ReadFileSafe(ompConfigFile())
				if !strings.Contains(modelsAfter, "providers: # note") {
					t.Fatalf("providers comment lost:\n%s", modelsAfter)
				}
				if !strings.Contains(configAfter, "modelRoles: # note") {
					t.Fatalf("modelRoles comment lost:\n%s", configAfter)
				}
				assertOmpWiredSchema(t, modelsAfter, configAfter)
				if !RemoveOmpProxy() {
					t.Fatal("remove failed")
				}
				modelsAfter, _ = util.ReadFileSafe(ompModelsFile())
				configAfter, _ = util.ReadFileSafe(ompConfigFile())
				if !strings.Contains(modelsAfter, "# note") || !strings.Contains(configAfter, "# note") {
					t.Fatalf("top-level comment lost on unwire:\nmodels:\n%s\nconfig:\n%s", modelsAfter, configAfter)
				}
				assertOmpTopLevelNotNil(t, modelsAfter, configAfter)
			})
		}
	}
}

func assertOmpTopLevelNotNil(t *testing.T, modelsRaw, configRaw string) {
	t.Helper()
	for name, raw := range map[string]string{"models.yml": modelsRaw, "config.yml": configRaw} {
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatalf("%s invalid YAML: %v\n%s", name, err, raw)
		}
		for _, key := range []string{"providers", "modelRoles"} {
			if v, exists := doc[key]; exists && v == nil {
				t.Fatalf("%s %s is null:\n%s", name, key, raw)
			}
		}
	}
}

func TestOmpProxyPresentOwnership(t *testing.T) {
	ompProxyTestHome(t)
	fields := ompManagedHeadroomFields()
	models := "providers:\n  headroom:\n    baseUrl: " + fields["baseUrl"] + "\n    apiKey: " + fields["apiKey"] + "\n    api: " + fields["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
	config := "modelRoles:\n  default: " + ompRoleTarget() + "\n"
	if err := util.WriteFile(ompModelsFile(), models); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteFile(ompConfigFile(), config); err != nil {
		t.Fatal(err)
	}
	if !OmpProxyWired() || !ProxyAgentWired("omp") {
		t.Fatal("exact preexisting config should be wired")
	}
	if ProxyAgentPresent("omp") {
		t.Fatal("no-state exact config must not be present")
	}
	if changed, _ := ConfigureOmpProxy(); changed {
		t.Fatal("exact preexisting configure must be a no-op")
	}
	if !util.Exists(ompRoleStateFile()) {
		t.Fatal("preexisting ownership record not written")
	}
	if ProxyAgentPresent("omp") {
		t.Fatal("fully preexisting ownership record must not be present")
	}
	if err := util.WriteFile(ompRoleStateFile(), ompRoleState{mode: "value", prev: " user/model"}.encode()); err != nil {
		t.Fatal(err)
	}
	if !ProxyAgentPresent("omp") {
		t.Fatal("tokless-owned role state must be present")
	}
	if err := os.Remove(ompRoleStateFile()); err != nil {
		t.Fatal(err)
	}
	if err := saveProxyRouteStash("omp", map[string]proxyRouteStashEntry{
		"openai": {Provider: "openai", BaseURL: "https://api.example/v1"},
	}); err != nil {
		t.Fatal(err)
	}
	if !ProxyAgentPresent("omp") {
		t.Fatal("non-empty route stash must be present")
	}
}

func TestConfigureOmpMcpUnreadableFileNoWrite(t *testing.T) {
	setOmpTestHome(t)
	if err := util.EnsureDir(ompMcpFile()); err != nil {
		t.Fatal(err)
	}
	changed, file, err := ConfigureOmpMcp("codegraph")
	if changed || file != ompMcpFile() || err != nil {
		t.Fatalf("ConfigureOmpMcp = %v, %q, %v; want false, %q, nil", changed, file, err, ompMcpFile())
	}
	if info, err := os.Stat(ompMcpFile()); err != nil || !info.IsDir() {
		t.Fatalf("unreadable mcp.json was replaced: %v", err)
	}
}

func TestOmpProxyProducedYAMLMatchesSchema(t *testing.T) {
	ompProxyTestHome(t)
	if err := util.WriteFile(ompModelsFile(), "models:\n  claude-sonnet:\n    id: claude-sonnet\n"); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	modelsRaw, _ := util.ReadFileSafe(ompModelsFile())
	configRaw, _ := util.ReadFileSafe(ompConfigFile())
	assertOmpWiredSchema(t, modelsRaw, configRaw)
}

func assertOmpHeadroomNoNull(t *testing.T, raw string) {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, raw)
	}
	providers, ok := doc["providers"].(map[string]any)
	if !ok {
		return
	}
	headroom, ok := providers["headroom"]
	if !ok {
		return
	}
	hm, ok := headroom.(map[string]any)
	if !ok || hm == nil {
		t.Fatalf("providers.headroom is null or not a map:\n%s", raw)
	}
	var check func(path string, v any)
	check = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				if child == nil {
					t.Fatalf("%s.%s is null:\n%s", path, k, raw)
				}
				check(path+"."+k, child)
			}
		case []any:
			for i, child := range x {
				if child == nil {
					t.Fatalf("%s[%d] is null:\n%s", path, i, raw)
				}
				check(fmt.Sprintf("%s[%d]", path, i), child)
			}
		}
	}
	check("providers.headroom", hm)
}

func assertOmpWiredSchema(t *testing.T, modelsRaw, configRaw string) {
	t.Helper()
	var models map[string]any
	if err := yaml.Unmarshal([]byte(modelsRaw), &models); err != nil {
		t.Fatalf("models.yml invalid YAML: %v\n%s", err, modelsRaw)
	}
	var config map[string]any
	if err := yaml.Unmarshal([]byte(configRaw), &config); err != nil {
		t.Fatalf("config.yml invalid YAML: %v\n%s", err, configRaw)
	}
	providers, ok := models["providers"].(map[string]any)
	if !ok {
		t.Fatalf("models.yml missing providers map:\n%s", modelsRaw)
	}
	headroomAny, ok := providers["headroom"]
	if !ok {
		t.Fatalf("models.yml missing providers.headroom:\n%s", modelsRaw)
	}
	headroom, ok := headroomAny.(map[string]any)
	if !ok || headroom == nil {
		t.Fatalf("providers.headroom is null or not a map:\n%s", modelsRaw)
	}
	for _, key := range []string{"baseUrl", "api"} {
		if v, _ := headroom[key].(string); strings.TrimSpace(v) == "" {
			t.Fatalf("providers.headroom.%s missing:\n%s", key, modelsRaw)
		}
	}
	apiKey, _ := headroom["apiKey"].(string)
	auth, _ := headroom["auth"].(string)
	if strings.TrimSpace(apiKey) == "" && auth != "none" {
		t.Fatalf("providers.headroom needs apiKey or auth:none:\n%s", modelsRaw)
	}
	if discAny, ok := headroom["discovery"]; ok {
		disc, ok := discAny.(map[string]any)
		if !ok || disc == nil {
			t.Fatalf("providers.headroom.discovery is null or not a map:\n%s", modelsRaw)
		}
		if typ, _ := disc["type"].(string); strings.TrimSpace(typ) == "" {
			t.Fatalf("providers.headroom.discovery.type missing:\n%s", modelsRaw)
		}
	}
	if roles, ok := config["modelRoles"].(map[string]any); ok {
		if def, ok := roles["default"]; ok {
			if _, ok := def.(string); !ok {
				t.Fatalf("modelRoles.default is not a string:\n%s", configRaw)
			}
		}
	}
}
