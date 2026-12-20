package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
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

func TestOmpProxyForeignHeadroomProviderPreservedOnRemove(t *testing.T) {
	ompProxyTestHome(t)
	raw := "providers:\n  headroom:\n    name: Headroom\n    headers:\n      x-user: keep\n    models:\n      - id: user-model\n  openai:\n    baseUrl: https://api.openai.com/v1\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("foreign headroom provider not wired")
	}
	if !RemoveOmpProxy() || OmpProxyWired() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompModelsFile())
	for _, want := range []string{"  headroom:", "    name: Headroom", "      x-user: keep", "user-model", "  openai:", "https://api.openai.com/v1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("foreign provider content %q lost on unwire:\n%s", want, got)
		}
	}
	for _, gone := range []string{"apiKey: tokless", "discovery:", "openai-models-list"} {
		if strings.Contains(got, gone) {
			t.Fatalf("managed field %q survived unwire:\n%s", gone, got)
		}
	}
	if RemoveOmpProxy() {
		t.Fatal("second remove must be a no-op")
	}
	got, _ = util.ReadFileSafe(ompModelsFile())
	if !strings.Contains(got, "    name: Headroom") {
		t.Fatalf("foreign provider deleted by second remove:\n%s", got)
	}
}

func TestOmpProxyForeignDiscoveryExtrasPreservedOnRemove(t *testing.T) {
	ompProxyTestHome(t)
	raw := "providers:\n  headroom:\n    name: Headroom\n    discovery:\n      type: openai-models-list\n      refresh: 60\n"
	if err := util.WriteFile(ompModelsFile(), raw); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureOmpProxy(); !changed || !OmpProxyWired() {
		t.Fatal("configure failed")
	}
	if !RemoveOmpProxy() {
		t.Fatal("remove failed")
	}
	got, _ := util.ReadFileSafe(ompModelsFile())
	for _, want := range []string{"    name: Headroom", "    discovery:", "      refresh: 60"} {
		if !strings.Contains(got, want) {
			t.Fatalf("foreign discovery content %q lost on unwire:\n%s", want, got)
		}
	}
	if strings.Contains(got, "openai-models-list") {
		t.Fatalf("managed discovery type survived unwire:\n%s", got)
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

func TestOmpProxyRemoveWithoutStateLeavesForeignRole(t *testing.T) {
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
	if !RemoveOmpProxy() {
		t.Fatal("remove should strip the managed provider")
	}
	if got, _ := util.ReadFileSafe(ompConfigFile()); got != config {
		t.Fatalf("role with no ownership state must be left alone:\n%s", got)
	}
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
