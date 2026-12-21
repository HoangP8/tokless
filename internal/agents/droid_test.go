package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func setTestHome(t *testing.T) {
	t.Helper()
	pinToklessProxyEnv(t)
	util.SetHomeOverride(t.TempDir())
	t.Setenv("TOKLESS_TEST", "1")
	t.Cleanup(func() { util.SetHomeOverride("") })
}

func TestDroidModelRouteRejectsNilHeaders(t *testing.T) {
	model := util.NewOrderedMap()
	model.Set("provider", droidProxyProviderKind)
	model.Set("model", "user-model")
	model.Set("baseUrl", "https://provider.example/v1")
	model.Set("apiKey", "user-key")
	model.Set("extraHeaders", (*util.OrderedMap)(nil))
	if _, _, _, ok := droidModelRoute(model); ok {
		t.Fatal("nil extraHeaders must be rejected")
	}
}

// --- MCP management ---

func TestConfigureDroidMcp_WritesEntry(t *testing.T) {
	setTestHome(t)
	changed, file := ConfigureDroidMcp("codegraph")
	if !changed {
		t.Fatal("expected changed=true on first configure")
	}
	if file == "" {
		t.Fatal("expected file path")
	}
	raw, _ := os.ReadFile(file)
	if len(raw) == 0 {
		t.Fatal("expected non-empty MCP config")
	}
}

// Verify enabledTools array written for Droid v0.170.0+ Deferred Context Engine.
func TestConfigureDroidMcp_WritesEnabledTools(t *testing.T) {
	setTestHome(t)
	_, file := ConfigureDroidMcp("codegraph")
	raw, _ := os.ReadFile(file)
	cfg := util.TryParseJsonc(string(raw))
	servers, _ := cfg.Get("mcpServers")
	sm, _ := servers.(*util.OrderedMap)
	entry, _ := sm.Get("codegraph")
	em, _ := entry.(*util.OrderedMap)
	et, ok := em.Get("enabledTools")
	if !ok {
		t.Fatal("expected enabledTools field in MCP entry")
	}
	arr, ok := et.([]any)
	if !ok {
		t.Fatalf("expected enabledTools to be array, got %T", et)
	}
	if len(arr) != len(CodegraphDroidToolNames) {
		t.Fatalf("expected %d tools, got %d", len(CodegraphDroidToolNames), len(arr))
	}
}

func TestConfigureDroidMcp_IdempotentWithEnabledTools(t *testing.T) {
	setTestHome(t)
	ConfigureDroidMcp("codegraph")
	changed, _ := ConfigureDroidMcp("codegraph")
	if changed {
		t.Fatal("expected idempotent with enabledTools present")
	}
}

func TestConfigureDroidMcp_Idempotent(t *testing.T) {
	setTestHome(t)
	ConfigureDroidMcp("codegraph")
	changed, _ := ConfigureDroidMcp("codegraph")
	if changed {
		t.Fatal("expected idempotent (no change on second call)")
	}
}

func TestDroidMcpHas_True(t *testing.T) {
	setTestHome(t)
	ConfigureDroidMcp("codegraph")
	if !DroidMcpHas("codegraph") {
		t.Fatal("expected DroidMcpHas to be true after configure")
	}
}

func TestDroidMcpHas_False(t *testing.T) {
	setTestHome(t)
	if DroidMcpHas("codegraph") {
		t.Fatal("expected DroidMcpHas to be false before configure")
	}
}

func TestRemoveDroidMcp(t *testing.T) {
	setTestHome(t)
	ConfigureDroidMcp("codegraph")
	ok := RemoveDroidMcp("codegraph")
	if !ok {
		t.Fatal("expected remove to return true")
	}
	if DroidMcpHas("codegraph") {
		t.Fatal("expected codegraph removed")
	}
}

// An entry with older (1.x) enabledTools is still tokless-owned and removable.
func TestRemoveDroidMcp_OldEnabledTools(t *testing.T) {
	setTestHome(t)
	spawn := util.McpSpawnForAgent("droid", "context-mode")
	cfg := util.NewOrderedMap()
	entry := util.NewOrderedMap()
	entry.Set("command", spawn.Command)
	entry.Set("args", util.StripContextModeFlags(spawn.Args))
	entry.Set("enabledTools", []string{"ctx_search"})
	servers := util.NewOrderedMap()
	servers.Set("context-mode", entry)
	cfg.Set("mcpServers", servers)
	if err := util.WriteFile(droidMcpFile(), util.StringifyJSON(cfg)); err != nil {
		t.Fatal(err)
	}
	if !RemoveDroidMcp("context-mode") {
		t.Fatal("old-shape entry with 1.x enabledTools must be removable")
	}
}

func TestRemoveDroidMcp_NotFound(t *testing.T) {
	setTestHome(t)
	if RemoveDroidMcp("codegraph") {
		t.Fatal("expected false when nothing to remove")
	}
}

// --- RTK hook ---

func TestInstallDroidRtkHook(t *testing.T) {
	setTestHome(t)
	if HasDroidRtkHook() {
		t.Fatal("expected no hook before install")
	}
	InstallDroidRtkHook()
	if !HasDroidRtkHook() {
		t.Fatal("expected hook after install")
	}
}

func TestDroidMalformedHooksRefuseAllManagedChanges(t *testing.T) {
	setTestHome(t)
	if err := util.WriteFile(droidHooksFile(), `{invalid`); err != nil {
		t.Fatal(err)
	}
	if InstallDroidRtkHook() {
		t.Fatal("malformed hooks must refuse RTK install")
	}
	if HasDroidRtkHook() || HasDroidCodegraphIndexHook() || HasDroidCtxModePreToolUse() {
		t.Fatal("malformed hooks must not report managed hooks")
	}
	InstallDroidCodegraphIndexHook()
	RemoveDroidCodegraphIndexHook()
	RemoveDroidCtxModePreToolUse()
	raw, _ := util.ReadFileSafe(droidHooksFile())
	if raw != `{invalid` {
		t.Fatalf("malformed hooks changed: %q", raw)
	}
}

func TestDroidWrongEventTypesRefuseManagedChanges(t *testing.T) {
	setTestHome(t)
	for _, raw := range []string{
		`{"PreToolUse":{}}`,
		`{"SessionStart":{}}`,
		`{"PreToolUse":[{"matcher":"Execute"}]}`,
	} {
		if err := util.WriteFile(droidHooksFile(), raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, "SessionStart") {
			InstallDroidCodegraphIndexHook()
			RemoveDroidCodegraphIndexHook()
		} else {
			InstallDroidRtkHook()
			RemoveDroidRtkHook()
		}
		got, _ := util.ReadFileSafe(droidHooksFile())
		before := util.TryParseJsonc(raw)
		after := util.TryParseJsonc(got)
		if before == nil || after == nil || util.StringifyJSON(before) != util.StringifyJSON(after) {
			t.Fatalf("malformed event config changed: before %q after %q", raw, got)
		}
	}
}

func TestDroidMalformedHookElementsRefuseMutation(t *testing.T) {
	setTestHome(t)
	raw := `{"PreToolUse":["user-entry"]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	if InstallDroidRtkHook() {
		t.Fatal("malformed hook element must refuse install")
	}
	got, _ := util.ReadFileSafe(droidHooksFile())
	if got != raw {
		t.Fatalf("malformed hook element changed: %q", got)
	}
}

func TestHasDroidRtkHookRequiresExactManagedEntry(t *testing.T) {
	setTestHome(t)
	raw := `{"PreToolUse":[{"matcher":"Execute","hooks":[{"type":"command","command":"custom-wrapper rtk-hook droid"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	if HasDroidRtkHook() {
		t.Fatal("foreign wrapper must not count as managed hook")
	}
}

// Hooks written before quotePersisted hold the raw path; they are still ours.
// The legacy line is built from the raw path, so it is the same on every OS.
func TestHasDroidRtkHookLegacyUnquotedPathOwned(t *testing.T) {
	setTestHome(t)
	const exe = "/opt/work(2)/tokless"
	util.PinToklessPersisted(exe)
	defer util.PinToklessPersisted("")
	legacy := exe + " rtk-hook droid"
	if util.PersistedToklessCommand(exe, "rtk-hook", "droid") == legacy {
		t.Fatal("current install form must differ from legacy form")
	}
	raw := `{"PreToolUse":[{"matcher":"Execute","hooks":[{"type":"command","command":"` + legacy + `"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	if !HasDroidRtkHook() {
		t.Fatalf("legacy rtk hook not treated as owned:\n%s", raw)
	}
}

func TestInstallDroidRtkHook_Idempotent(t *testing.T) {
	setTestHome(t)
	InstallDroidRtkHook()
	raw1, _ := os.ReadFile(droidHooksFile())
	InstallDroidRtkHook()
	raw2, _ := os.ReadFile(droidHooksFile())
	if string(raw1) != string(raw2) {
		t.Fatal("expected idempotent (same content after double install)")
	}
}

func TestInstallDroidRtkHookMigratesBackslashAndDeduplicates(t *testing.T) {
	setTestHome(t)
	raw := `{"PreToolUse":[{"matcher":"Execute","hooks":[{"type":"command","command":"C:\\old\\tokless.exe rtk-hook droid"}]},{"matcher":"Execute","hooks":[{"type":"command","command":"D:\\old\\tokless.exe rtk-hook droid"}]},{"matcher":"Execute","hooks":[{"type":"command","command":"echo user"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}

	InstallDroidRtkHook()
	got, _ := os.ReadFile(droidHooksFile())
	if strings.Count(string(got), "rtk-hook droid") != 1 {
		t.Fatalf("managed hooks not deduplicated: %s", got)
	}
	if !strings.Contains(string(got), "echo user") {
		t.Fatalf("user hook removed: %s", got)
	}
}

func TestInstallDroidRtkHookPreservesWrapper(t *testing.T) {
	setTestHome(t)
	raw := `{"PreToolUse":[{"matcher":"Execute","hooks":[{"type":"command","command":"custom-wrapper rtk-hook droid"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	InstallDroidRtkHook()
	got, _ := os.ReadFile(droidHooksFile())
	if !strings.Contains(string(got), "custom-wrapper rtk-hook droid") || strings.Count(string(got), "rtk-hook droid") != 2 {
		t.Fatalf("wrapper claimed or managed hook missing: %s", got)
	}
}

func TestRemoveDroidRtkHook(t *testing.T) {
	setTestHome(t)
	InstallDroidRtkHook()
	RemoveDroidRtkHook()
	if HasDroidRtkHook() {
		t.Fatal("expected hook removed")
	}
}

func TestRemoveDroidRtkHookPreservesUserSiblings(t *testing.T) {
	setTestHome(t)
	managed := toklessCommand("rtk-hook", "droid")
	raw := `{"PreToolUse":[{"matcher":"Execute","hooks":[{"type":"command","command":"` + managed + `"},{"type":"command","command":"echo user"},{"type":"command","command":"custom-wrapper rtk-hook droid"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	RemoveDroidRtkHook()
	got, _ := os.ReadFile(droidHooksFile())
	if strings.Contains(string(got), `"command": "`+managed+`"`) || !strings.Contains(string(got), "echo user") || !strings.Contains(string(got), "custom-wrapper rtk-hook droid") {
		t.Fatalf("unexpected hooks after remove: %s", got)
	}
}

func TestRemoveDroidRtkHookPreservesDifferentMatcher(t *testing.T) {
	setTestHome(t)
	managed := toklessCommand("rtk-hook", "droid")
	raw := `{"PreToolUse":[{"matcher":"Other","hooks":[{"type":"command","command":"` + managed + `"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	RemoveDroidRtkHook()
	got, _ := util.ReadFileSafe(droidHooksFile())
	if !strings.Contains(got, managed) {
		t.Fatal("hook with different matcher was removed")
	}
}

// --- CodeGraph hook ---

func TestInstallDroidCodegraphIndexHook(t *testing.T) {
	setTestHome(t)
	if HasDroidCodegraphIndexHook() {
		t.Fatal("expected no hook before install")
	}
	InstallDroidCodegraphIndexHook()
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("expected hook after install")
	}
}

func TestRemoveDroidCodegraphIndexHook(t *testing.T) {
	setTestHome(t)
	InstallDroidCodegraphIndexHook()
	RemoveDroidCodegraphIndexHook()
	if HasDroidCodegraphIndexHook() {
		t.Fatal("expected hook removed")
	}
}

func TestRemoveDroidCodegraphIndexHookPreservesUserSibling(t *testing.T) {
	setTestHome(t)
	managed := toklessCommand("index", "--auto", "droid")
	raw := `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"` + managed + `"},{"type":"command","command":"echo user"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	RemoveDroidCodegraphIndexHook()
	got, _ := os.ReadFile(droidHooksFile())
	if strings.Contains(string(got), managed) || !strings.Contains(string(got), "echo user") {
		t.Fatalf("unexpected hooks after remove: %s", got)
	}
}

func TestInstallDroidCodegraphIndexHookMigratesBackslashAndDeduplicates(t *testing.T) {
	setTestHome(t)
	raw := `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"C:\\old\\tokless.exe index --auto droid"}]},{"matcher":"","hooks":[{"type":"command","command":"D:\\old\\tokless.exe index --auto droid"}]},{"matcher":"","hooks":[{"type":"command","command":"echo user"}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}

	InstallDroidCodegraphIndexHook()
	got, _ := os.ReadFile(droidHooksFile())
	if strings.Count(string(got), "index --auto droid") != 1 {
		t.Fatalf("managed hooks not deduplicated: %s", got)
	}
	if !strings.Contains(string(got), "echo user") {
		t.Fatalf("user hook removed: %s", got)
	}
}

// --- Context-Mode: no PreToolUse hook (MCP + AGENTS.md only) ---

func TestDroidContextModeHook_RemovedFromStaleInstall(t *testing.T) {
	setTestHome(t)
	InstallDroidRtkHook()
	RemoveDroidCtxModePreToolUse()
	if HasDroidCtxModePreToolUse() {
		t.Fatal("expected ctx-mode hook absent after Remove")
	}
}

// --- combined hooks ---

func TestDroidHooks_MultipleIndependent(t *testing.T) {
	setTestHome(t)
	InstallDroidRtkHook()
	InstallDroidCodegraphIndexHook()

	if !HasDroidRtkHook() {
		t.Fatal("rtk hook missing")
	}
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("codegraph hook missing")
	}
	if HasDroidCtxModePreToolUse() {
		t.Fatal("ctx-mode hook should never be installed (MCP-only)")
	}

	// Remove one, others remain
	RemoveDroidRtkHook()
	if HasDroidRtkHook() {
		t.Fatal("rtk hook should be removed")
	}
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("codegraph hook should remain")
	}
}

// --- flat hooks schema ---

func TestDroidHooks_FlatSchema(t *testing.T) {
	setTestHome(t)
	InstallDroidRtkHook()
	raw, _ := os.ReadFile(droidHooksFile())
	s := string(raw)
	if containsStr(s, `"hooks":{`) {
		t.Fatal("hooks.json must use flat schema, not nested")
	}
	if !containsStr(s, `"PreToolUse"`) {
		t.Fatal("expected top-level PreToolUse event")
	}
}

// --- agent manifest ---

func TestDroidRegistered(t *testing.T) {
	setTestHome(t)
	a := core.GetAgent("droid")
	if a == nil {
		t.Fatal("droid agent not registered")
	}
	if a.ID != "droid" {
		t.Fatalf("expected ID 'droid', got %q", a.ID)
	}
	if a.CLIBin != "droid" {
		t.Fatalf("expected CLIBin 'droid', got %q", a.CLIBin)
	}
	if a.ConfigDir() != filepath.Join(util.Home(), ".factory") {
		t.Fatalf("expected %s, got %q", filepath.Join(util.Home(), ".factory"), a.ConfigDir())
	}
}

func droidCodegraphSpawn() util.McpSpawn {
	return util.WrapAutoIndex("droid", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
}

func writeDroidMcpEntry(t *testing.T, toolID string, entry *util.OrderedMap) string {
	t.Helper()
	cfg := util.NewOrderedMap()
	servers := util.NewOrderedMap()
	servers.Set(toolID, entry)
	cfg.Set("mcpServers", servers)
	raw := util.StringifyJSON(cfg)
	if err := util.WriteFile(droidMcpFile(), raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestConfigureDroidMcp_RefusesForeignSameCommandEntry(t *testing.T) {
	spawn := droidCodegraphSpawn()
	cases := []struct {
		name   string
		mutate func(entry *util.OrderedMap)
	}{
		{"env and disabled", func(e *util.OrderedMap) {
			env := util.NewOrderedMap()
			env.Set("API_TOKEN", "user-secret")
			e.Set("env", env)
			e.Set("disabled", true)
		}},
		{"env only", func(e *util.OrderedMap) {
			env := util.NewOrderedMap()
			env.Set("API_TOKEN", "user-secret")
			e.Set("env", env)
		}},
		{"disabled only", func(e *util.OrderedMap) { e.Set("disabled", true) }},
		{"timeout only", func(e *util.OrderedMap) { e.Set("timeout", 30) }},
		{"custom args", func(e *util.OrderedMap) {
			e.Set("args", append(append([]string{}, spawn.Args...), "--user-flag"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setTestHome(t)
			entry := util.NewOrderedMap()
			entry.Set("command", spawn.Command)
			entry.Set("args", spawn.Args)
			entry.Set("enabledTools", CodegraphDroidToolNames)
			tc.mutate(entry)
			raw := writeDroidMcpEntry(t, "codegraph", entry)

			changed, _ := ConfigureDroidMcp("codegraph")
			if changed {
				t.Fatal("foreign same-command entry must not be replaced")
			}
			got, _ := util.ReadFileSafe(droidMcpFile())
			if got != raw {
				t.Fatalf("foreign entry changed:\n got: %s\nwant: %s", got, raw)
			}
		})
	}
}

func TestConfigureDroidMcp_UpdatesToklessShapedEntry(t *testing.T) {
	setTestHome(t)
	spawn := droidCodegraphSpawn()
	entry := util.NewOrderedMap()
	entry.Set("command", spawn.Command)
	entry.Set("args", spawn.Args)
	entry.Set("enabledTools", []string{"stale_tool"})
	raw := writeDroidMcpEntry(t, "codegraph", entry)

	changed, file := ConfigureDroidMcp("codegraph")
	if !changed || file == "" {
		t.Fatalf("tokless-shaped entry must still update: changed=%v file=%q", changed, file)
	}
	got, _ := util.ReadFileSafe(droidMcpFile())
	if got == raw {
		t.Fatal("tokless-shaped entry was not updated")
	}
	cfg := util.TryParseJsonc(got)
	servers, _ := cfg.Get("mcpServers")
	sm, _ := servers.(*util.OrderedMap)
	v, _ := sm.Get("codegraph")
	em, _ := v.(*util.OrderedMap)
	et, _ := em.Get("enabledTools")
	if !enabledToolsEq(et, CodegraphDroidToolNames) {
		t.Fatalf("enabledTools not refreshed: %v", et)
	}
	if _, exists := em.Get("env"); exists {
		t.Fatal("updated entry must not gain foreign keys")
	}
	if changed, _ := ConfigureDroidMcp("codegraph"); changed {
		t.Fatal("expected idempotent after update")
	}
}

func TestConfigureDroidMcp_RefreshesStaleBinaryTarget(t *testing.T) {
	setTestHome(t)
	spawn := droidCodegraphSpawn()
	entry := util.NewOrderedMap()
	entry.Set("command", spawn.Command)
	entry.Set("args", []string{"run-mcp", "--agent", "droid", "/old/node/bin/codegraph", "serve", "--mcp"})
	entry.Set("enabledTools", CodegraphDroidToolNames)
	raw := writeDroidMcpEntry(t, "codegraph", entry)

	changed, _ := ConfigureDroidMcp("codegraph")
	if !changed {
		t.Fatal("stale tokless-shaped target was not refreshed")
	}
	got, _ := util.ReadFileSafe(droidMcpFile())
	if got == raw {
		t.Fatal("stale target was not rewritten")
	}
	cfg := util.TryParseJsonc(got)
	servers, _ := cfg.Get("mcpServers")
	sm, _ := servers.(*util.OrderedMap)
	v, _ := sm.Get("codegraph")
	em, _ := v.(*util.OrderedMap)
	ea, _ := em.Get("args")
	if !argsEq(ea, spawn.Args) {
		t.Fatalf("args not refreshed: got %v want %v", ea, spawn.Args)
	}
}

func TestDroidHooks_ForeignSubstringDoesNotVerify(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"codegraph substring", `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"echo index --auto droid"}]}]}`},
		{"projectmem substring", `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"echo projectmem-hook claude"}]}]}`},
		{"codegraph wrapper", `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"custom-wrapper index --auto droid"}]}]}`},
		{"projectmem wrapper", `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"custom-wrapper projectmem-hook claude"}]}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setTestHome(t)
			if err := util.WriteFile(droidHooksFile(), tc.raw); err != nil {
				t.Fatal(err)
			}
			if HasDroidCodegraphIndexHook() {
				t.Fatal("foreign substring/wrapper hook must not verify as codegraph index hook")
			}
			if HasDroidProjectmemHook() {
				t.Fatal("foreign substring/wrapper hook must not verify as projectmem hook")
			}
		})
	}
}

func TestDroidHooks_ExactFixtureVerifies(t *testing.T) {
	setTestHome(t)
	cg := toklessCommand("index", "--auto", "droid")
	pm := toklessCommand("projectmem-hook", "claude")
	if cg == "" || pm == "" {
		t.Skip("no persisted tokless command in test env")
	}
	raw := `{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"` + cg + `","timeout":120},{"type":"command","command":"` + pm + `","timeout":15}]}]}`
	if err := util.WriteFile(droidHooksFile(), raw); err != nil {
		t.Fatal(err)
	}
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("exact codegraph fixture must verify")
	}
	if !HasDroidProjectmemHook() {
		t.Fatal("exact projectmem fixture must verify")
	}
	for _, bad := range []string{
		`{"SessionStart":[{"matcher":"Other","hooks":[{"type":"command","command":"` + cg + `"}]}]}`,
		`{"SessionStart":[{"matcher":"","hooks":[{"type":"prompt","command":"` + cg + `"}]}]}`,
	} {
		if err := util.WriteFile(droidHooksFile(), bad); err != nil {
			t.Fatal(err)
		}
		if HasDroidCodegraphIndexHook() {
			t.Fatalf("non-exact hook must not verify: %s", bad)
		}
	}
}

func TestInstallDroidHooks_GenuineHooksVerify(t *testing.T) {
	setTestHome(t)
	if !InstallDroidCodegraphIndexHook() {
		t.Fatal("codegraph index hook install failed")
	}
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("installed codegraph index hook must verify")
	}
	if !InstallDroidProjectmemHook() {
		t.Fatal("projectmem hook install failed")
	}
	if !HasDroidProjectmemHook() {
		t.Fatal("installed projectmem hook must verify")
	}
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("codegraph hook must survive projectmem install")
	}
	RemoveDroidProjectmemHook()
	if HasDroidProjectmemHook() {
		t.Fatal("projectmem hook must not verify after remove")
	}
	if !HasDroidCodegraphIndexHook() {
		t.Fatal("codegraph hook must survive projectmem remove")
	}
}

// --- helpers ---

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && containsSubstr(s, sub))
}

func containsSubstr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
