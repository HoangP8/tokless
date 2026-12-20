package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func setPiTestHome(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "1")
	t.Helper()
	util.SetHomeOverride(t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", "")
}

func TestPiAgentDir(t *testing.T) {
	setPiTestHome(t)
	if got := piAgentDir(); got != filepath.Join(util.Home(), ".pi", "agent") {
		t.Fatalf("default: %q", got)
	}
	t.Setenv("PI_CODING_AGENT_DIR", "/custom/pi")
	expected, _ := filepath.Abs("/custom/pi")
	if got := piAgentDir(); got != expected {
		t.Fatalf("abs override: %q", got)
	}
	t.Setenv("PI_CODING_AGENT_DIR", "~/mypi")
	if got := piAgentDir(); got != filepath.Join(util.Home(), "mypi") {
		t.Fatalf("tilde: %q", got)
	}
}

func TestPiRegistered(t *testing.T) {
	setPiTestHome(t)
	a := core.GetAgent("pi")
	if a == nil || a.CLIBin != "pi" {
		t.Fatal("pi not registered")
	}
}

func TestPiSourceIdentity(t *testing.T) {
	cases := []struct{ in, want string }{
		{"npm:pi-mcp-adapter@1.0.0", "npm:pi-mcp-adapter"},
		{"npm:@scope/pkg@1.0.0", "npm:@scope/pkg"},
		{"git:github.com/a/b@v1", "git:github.com/a/b"},
		{"https://github.com/a/b", "git:github.com/a/b"},
		{"", ""},
	}
	for _, c := range cases {
		if got := piSourceIdentity(c.in); got != c.want {
			t.Errorf("piSourceIdentity(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestPiPackagesAddRemove(t *testing.T) {
	setPiTestHome(t)
	if !piPackagesAdd(PiSrcMcpAdapter) {
		t.Fatal("add")
	}
	if piPackagesAdd(PiSrcMcpAdapter) {
		t.Fatal("idempotent")
	}
	if !PiSourceHas(PiSrcMcpAdapter) {
		t.Fatal("has")
	}
	if !piPackagesRemove(PiSrcMcpAdapter) {
		t.Fatal("remove")
	}
	if PiSourceHas(PiSrcMcpAdapter) {
		t.Fatal("gone")
	}
}

func TestPiInstallSource_TestMode(t *testing.T) {
	setPiTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	if !PiInstallSource(PiSrcMcpAdapter) {
		t.Fatal("install")
	}
	if !PiSourceHas(PiSrcMcpAdapter) {
		t.Fatal("missing after install")
	}
	// unpin
	cfg, _ := piPackagesLoad()
	cfg.Set("packages", []any{"npm:pi-mcp-adapter@2.5.4"})
	_ = util.WriteFile(piSettingsFile(), util.StringifyJSON(cfg))
	if !PiInstallSource(PiSrcMcpAdapter) {
		t.Fatal("unpin install")
	}
	if got := PiPackageSettingsSource(PiSrcMcpAdapter); got != PiSrcMcpAdapter {
		t.Fatalf("still pinned: %q", got)
	}
}

func TestPiPurgeCodegraph(t *testing.T) {
	setPiTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	piPackagesAdd("npm:@vndv/pi-codegraph")
	piPackagesAdd("npm:pi-mcp-adapter")
	piPackagesAdd("npm:user-other")
	if PiPurgeCodegraphPackages() != 1 {
		t.Fatal("purge count")
	}
	if PiSourceHas("npm:@vndv/pi-codegraph") {
		t.Fatal("legacy remains")
	}
	if !PiSourceHas("npm:pi-mcp-adapter") || !PiSourceHas("npm:user-other") {
		t.Fatal("must keep adapter + user")
	}
}

func TestPiPackageList(t *testing.T) {
	list := PiPackageList()
	if len(list) != 1 || list[0] != PiSrcMcpAdapter {
		t.Fatalf("%v", list)
	}
}

func TestConfigurePiMcp(t *testing.T) {
	setPiTestHome(t)
	changed, f := ConfigurePiMcp("codegraph")
	if !changed || f == "" {
		t.Fatal("configure")
	}
	if !PiMcpHas("codegraph") {
		t.Fatal("has")
	}
	raw, _ := util.ReadFileSafe(f)
	if !strings.Contains(raw, "codegraph") || !strings.Contains(raw, "serve") {
		t.Fatalf("%s", raw)
	}
	if changed2, _ := ConfigurePiMcp("codegraph"); changed2 {
		t.Fatal("idempotent")
	}
	ConfigurePiMcp("context-mode")
	if !RemovePiMcp("codegraph") {
		t.Fatal("remove")
	}
	if PiMcpHas("codegraph") || !PiMcpHas("context-mode") {
		t.Fatal("surgical remove")
	}
	RemovePiMcp("context-mode")
	if PiMcpHas("context-mode") {
		t.Fatal("empty")
	}
}

func TestConfigurePiMcpBuiltinFormatAndMigration(t *testing.T) {
	setPiTestHome(t)
	legacy := util.NewOrderedMap()
	spawn := piMcpSpawn("projectmem")
	legacy.Set("command", spawn.Command)
	legacy.Set("args", append(append([]string{}, spawn.Args...), "serve", "--mcp"))
	legacy.Set("lifecycle", "lazy")
	legacy.Set("directTools", true)
	env := util.NewOrderedMap()
	env.Set("KEEP_ME", "1")
	legacy.Set("env", env)
	user := util.NewOrderedMap()
	user.Set("command", "npx")
	user.Set("lifecycle", "lazy")
	servers := util.NewOrderedMap()
	servers.Set("projectmem", legacy)
	servers.Set("mine", user)
	cfg := util.NewOrderedMap()
	settings := util.NewOrderedMap()
	settings.Set("toolPrefix", "server")
	settings.Set("idleTimeout", 30)
	settings.Set("directTools", false)
	cfg.Set("settings", settings)
	cfg.Set("mcpServers", servers)
	_ = util.EnsureDir(filepath.Dir(piMcpFile()))
	_ = util.WriteFile(piMcpFile(), util.StringifyJSON(cfg))

	if changed, _ := ConfigurePiMcp("projectmem"); !changed {
		t.Fatal("legacy adapter entry not migrated")
	}
	raw, _ := util.ReadFileSafe(piMcpFile())
	got := util.TryParseJsonc(raw)
	sv, _ := got.Get("mcpServers")
	pm, _ := sv.(*util.OrderedMap).Get("projectmem")
	em := pm.(*util.OrderedMap)
	if !piMcpEntryMatches(em, spawn) {
		t.Fatalf("entry not in built-in format: %s", raw)
	}
	if strings.Contains(util.StringifyJSON(em), "serve") {
		t.Fatalf("pjm-mcp must not get serve --mcp: %s", raw)
	}
	if !strings.Contains(util.StringifyJSON(em), "KEEP_ME") {
		t.Fatalf("extra keys on the migrated entry were dropped: %s", raw)
	}
	mine, _ := sv.(*util.OrderedMap).Get("mine")
	mm := mine.(*util.OrderedMap)
	if mc, _ := mm.Get("command"); mc != "npx" {
		t.Fatalf("user-owned entry lost its command: %s", util.StringifyJSON(mm))
	}
	if _, ok := mm.Get("lifecycle"); !ok {
		t.Fatal("adapter lifecycle key stripped from a foreign server; strip must hit only the migrated entry")
	}
	if _, ok := got.Get("settings"); !ok {
		t.Fatal("adapter top-level settings block stripped; foreign settings must be preserved")
	}
	if changed, _ := ConfigurePiMcp("projectmem"); changed {
		t.Fatal("not idempotent")
	}
}

func TestPiRemoveMcpAdapter(t *testing.T) {
	setPiTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	piPackagesAdd(PiSrcMcpAdapter)
	piPackagesAdd("npm:user-other")
	if !PiRemoveMcpAdapter() || PiSourceHas(PiSrcMcpAdapter) || !PiSourceHas("npm:user-other") {
		t.Fatal("adapter not removed surgically")
	}
	if !PiRemoveMcpAdapter() {
		t.Fatal("second call must be a no-op success")
	}
}

func TestPiUpdatePackages_Unpins(t *testing.T) {
	setPiTestHome(t)
	t.Setenv("TOKLESS_TEST", "1")
	cfg, _ := piPackagesLoad()
	cfg.Set("packages", []any{"npm:pi-mcp-adapter@2.5.4", "npm:user-pkg@1.0.0"})
	_ = util.WriteFile(piSettingsFile(), util.StringifyJSON(cfg))
	PiUpdatePackages()
	if got := PiPackageSettingsSource(PiSrcMcpAdapter); got != PiSrcMcpAdapter {
		t.Fatalf("adapter pin: %q", got)
	}
	if !PiSourceHas("npm:user-pkg") {
		t.Fatal("user package lost")
	}
}

func TestPiSettingsUnparseablePreserved(t *testing.T) {
	setPiTestHome(t)
	_ = util.EnsureDir(piAgentDir())
	broken := "{\n  \"theme\": \"dark\",\n  \"packages\": [\"npm:user-pkg\"],\n  \"defaultModel\": \"user/model\"\n"
	_ = util.WriteFile(piSettingsFile(), broken)
	if piPackagesAdd(PiSrcMcpAdapter) {
		t.Fatal("add must refuse an unparseable settings.json")
	}
	if PiInstallSource(PiSrcMcpAdapter) {
		t.Fatal("install must refuse an unparseable settings.json")
	}
	if piPackagesRemove("npm:user-pkg") {
		t.Fatal("remove must refuse an unparseable settings.json")
	}
	if PiRemoveSource("npm:user-pkg") {
		t.Fatal("remove source must not claim success when absence cannot be proven")
	}
	if !PiRemoveMcpAdapter() {
		t.Fatal("adapter removal must succeed without touching an unparseable settings.json")
	}
	if got, _ := util.ReadFileSafe(piSettingsFile()); got != broken {
		t.Fatalf("unparseable settings.json was overwritten:\n%s", got)
	}
}

func TestPiSettingsNonArrayPackagesPreserved(t *testing.T) {
	setPiTestHome(t)
	_ = util.EnsureDir(piAgentDir())
	nonArray := `{"theme":"dark","packages":"npm:user-pkg"}`
	_ = util.WriteFile(piSettingsFile(), nonArray)
	if piPackagesAdd(PiSrcMcpAdapter) {
		t.Fatal("add must not replace a non-array packages value")
	}
	if piPackagesRemove("npm:user-pkg") {
		t.Fatal("remove must not replace a non-array packages value")
	}
	if PiInstallSource(PiSrcMcpAdapter) {
		t.Fatal("install must refuse a non-array packages value")
	}
	if !PiRemoveMcpAdapter() {
		t.Fatal("adapter removal must succeed when packages is non-array")
	}
	if got, _ := util.ReadFileSafe(piSettingsFile()); got != nonArray {
		t.Fatalf("non-array packages settings were overwritten:\n%s", got)
	}
}

func TestPiSettingsUnreadablePreserved(t *testing.T) {
	setPiTestHome(t)
	_ = util.EnsureDir(piSettingsFile())
	if piPackagesAdd(PiSrcMcpAdapter) {
		t.Fatal("add must refuse when settings.json exists but cannot be read")
	}
	if PiInstallSource(PiSrcMcpAdapter) {
		t.Fatal("install must refuse when settings.json exists but cannot be read")
	}
	if PiRemoveSource(PiSrcMcpAdapter) {
		t.Fatal("remove source must refuse when settings.json cannot be read")
	}
	if !PiRemoveMcpAdapter() {
		t.Fatal("adapter removal must succeed when settings.json cannot be read")
	}
}

func TestConfigurePiMcpUnreadableFileNoWrite(t *testing.T) {
	setPiTestHome(t)
	if err := util.EnsureDir(piMcpFile()); err != nil {
		t.Fatal(err)
	}
	changed, file := ConfigurePiMcp("codegraph")
	if changed || file != piMcpFile() {
		t.Fatalf("ConfigurePiMcp = %v, %q; want false, %q", changed, file, piMcpFile())
	}
	if info, err := os.Stat(piMcpFile()); err != nil || !info.IsDir() {
		t.Fatalf("unreadable mcp.json was replaced: %v", err)
	}
}

func TestPiMcpAdapterConfigureIgnoresUnparseableSettings(t *testing.T) {
	setPiTestHome(t)
	if err := util.EnsureDir(piAgentDir()); err != nil {
		t.Fatal(err)
	}
	broken := "{\n  \"theme\": \"dark\",\n  \"packages\": [\"npm:user-pkg\"]\n"
	if err := util.WriteFile(piSettingsFile(), broken); err != nil {
		t.Fatal(err)
	}
	adapter := McpAdapterFor("pi")
	if adapter == nil {
		t.Fatal("pi mcp adapter missing")
	}
	reply := adapter.ConfigureMcp("codegraph")
	if reply.Err != nil || !reply.Changed || reply.File != piMcpFile() {
		t.Fatalf("ConfigureMcp = %+v; want changed pi mcp config", reply)
	}
	if got, _ := util.ReadFileSafe(piSettingsFile()); got != broken {
		t.Fatalf("unparseable settings.json was overwritten:\n%s", got)
	}
	if !PiMcpBounded("codegraph") {
		t.Fatal("codegraph was not wired into mcp.json")
	}
}

func TestPiRemoveSourceAbsentIsSuccess(t *testing.T) {
	setPiTestHome(t)
	if !PiRemoveSource(PiSrcMcpAdapter) {
		t.Fatal("removing an absent source from a readable settings.json is a no-op success")
	}
}

func TestConfigurePiMcpForeignEntryRefusedNoWrite(t *testing.T) {
	setPiTestHome(t)
	_ = util.EnsureDir(filepath.Dir(piMcpFile()))
	raw := `{"settings":{"toolPrefix":"server"},"mcpServers":{"codegraph":{"command":"user-server","args":["x"],"lifecycle":"lazy"},"mine":{"command":"npx","lifecycle":"lazy","directTools":true}}}`
	_ = util.WriteFile(piMcpFile(), raw)
	changed, _ := ConfigurePiMcp("codegraph")
	if changed {
		t.Fatal("foreign entry must not report a successful wire")
	}
	if PiMcpBounded("codegraph") {
		t.Fatal("foreign entry must not verify as bounded")
	}
	if got, _ := util.ReadFileSafe(piMcpFile()); got != raw {
		t.Fatalf("foreign mcp.json was rewritten (strip must not hit other servers):\n%s", got)
	}

	nonMap := `{"mcpServers":{"codegraph":"user-server","mine":{"command":"npx","lifecycle":"lazy"}}}`
	_ = util.WriteFile(piMcpFile(), nonMap)
	if changed, _ := ConfigurePiMcp("codegraph"); changed {
		t.Fatal("non-map entry must not report a successful wire")
	}
	if got, _ := util.ReadFileSafe(piMcpFile()); got != nonMap {
		t.Fatalf("non-map mcp.json was rewritten:\n%s", got)
	}
}
