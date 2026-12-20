package agents

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestAmpRtkPermissions(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	config := util.AmpPathsResolved().Config
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	commands := []string{"git", "ls"}
	if _, file := configureAmpRtkPermissions(commands, true); file != config {
		t.Fatalf("config path %q", file)
	}
	if !AmpRtkPermissionsWiredWith(commands, true) {
		t.Fatal("expected matching rules wired")
	}
	if configure, _ := configureAmpRtkPermissions(commands, true); configure {
		t.Fatal("re-add was not idempotent")
	}
	raw, _ := util.ReadFileSafe(config)
	cfg := util.TryParseJsonc(raw)
	v, _ := cfg.Get("amp.permissions")
	rules := v.([]any)
	got := []string{}
	for _, item := range rules {
		m := item.(*util.OrderedMap)
		mm, _ := m.Get("matches")
		cmd, _ := anyString(asOrdered(mm), "cmd")
		got = append(got, cmd)
	}
	if !reflect.DeepEqual(got, []string{"rtk git *", "rtk ls *"}) {
		t.Fatalf("rules %v", got)
	}
	if err := util.WriteFile(config, `{"amp.mcpServers":{"codegraph":{"type":"stdio"}},"amp.permissions":[{"tool":"Bash","matches":{"cmd":"rtk *"},"action":"allow"},{"tool":"Bash","matches":{"cmd":"rtk git *"},"action":"allow"},{"tool":"Bash","matches":{"cmd":"other"},"action":"allow"}]}`); err != nil {
		t.Fatal(err)
	}
	if !RemoveAmpRtkPermissionsWith(commands) {
		t.Fatal("expected owned rules removed")
	}
	raw, _ = util.ReadFileSafe(config)
	// The user's broad `rtk *` rule is foreign and must survive unwire;
	// only the managed `rtk git *` rule is removed.
	if raw == "" || !strings.Contains(raw, "other") || !strings.Contains(raw, "rtk *") || strings.Contains(raw, "rtk git *") {
		t.Fatalf("unexpected remaining rules: %s", raw)
	}
	_ = util.WriteFile(config, `{"amp":{"permissions":[]}}`)
	configureAmpRtkPermissions(nil, true)
	raw, _ = util.ReadFileSafe(config)
	if strings.Contains(raw, "rtk") {
		t.Fatalf("empty command list wrote rules: %s", raw)
	}
}

// Foreign rtk rules (broad `rtk *`, rules with extra keys, non-allow rules)
// survive wire and unwire and do not break the wired check. Managed-shape
// rules from an older rtk command set are dropped on wire and unwire, even
// when the command list is unavailable.
func TestAmpRtkPermissionsPreserveForeignRules(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	config := util.AmpPathsResolved().Config
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"amp.permissions":[` +
		`{"tool":"Bash","matches":{"cmd":"rtk *"},"action":"allow"},` +
		`{"tool":"Bash","matches":{"cmd":"rtk docker *"},"action":"allow"},` +
		`{"tool":"Bash","matches":{"cmd":"rtk git *","cwd":"/mine"},"action":"allow"},` +
		`{"tool":"Bash","matches":{"cmd":"rtk ls *"},"action":"ask"}]}`
	if err := util.WriteFile(config, seed); err != nil {
		t.Fatal(err)
	}
	commands := []string{"git", "ls"}
	if changed, _ := configureAmpRtkPermissions(commands, true); !changed {
		t.Fatal("configure did not add managed rules")
	}
	if !AmpRtkPermissionsWiredWith(commands, true) {
		t.Fatal("foreign rtk rules broke the wired check")
	}
	raw, _ := util.ReadFileSafe(config)
	for _, want := range []string{"rtk *", "/mine", `"ask"`, "rtk git *", "rtk ls *"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("configured rules missing %q: %s", want, raw)
		}
	}
	if strings.Contains(raw, "rtk docker *") {
		t.Fatalf("stale managed-shape rule survived wire: %s", raw)
	}
	if changed, _ := configureAmpRtkPermissions(commands, true); changed {
		t.Fatal("re-wire was not idempotent with foreign rules present")
	}
	// Unwire with the command list unavailable still removes every managed
	// rule shape; foreign rules stay.
	if !updateAmpRtkPermissions(true, nil, false) {
		t.Fatal("expected managed rules removed with unavailable command list")
	}
	raw, _ = util.ReadFileSafe(config)
	for _, want := range []string{"rtk *", "/mine", `"ask"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("foreign rule %q lost on unwire: %s", want, raw)
		}
	}
	// The managed allow rules are gone; only the extra-key git rule and the
	// ask ls rule remain.
	if strings.Count(raw, "rtk git *") != 1 || strings.Count(raw, "rtk ls *") != 1 {
		t.Fatalf("managed rules not removed exactly: %s", raw)
	}
	before := raw
	if updateAmpRtkPermissions(true, nil, false) {
		t.Fatal("second unavailable unwire reported a change")
	}
	if raw, _ := util.ReadFileSafe(config); raw != before {
		t.Fatalf("second unavailable unwire modified config: %s", raw)
	}
}

// A rule tokless wrote for a command rtk later dropped is still recognized
// and cleaned up on rewire and unwire.
func TestAmpRtkPermissionsRewireCleansDrift(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	config := util.AmpPathsResolved().Config
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	if changed, _ := configureAmpRtkPermissions([]string{"git", "docker"}, true); !changed {
		t.Fatal("initial configure did not write")
	}
	if changed, _ := configureAmpRtkPermissions([]string{"git"}, true); !changed {
		t.Fatal("drift rewire did not change")
	}
	raw, _ := util.ReadFileSafe(config)
	if strings.Contains(raw, "rtk docker *") || !strings.Contains(raw, "rtk git *") {
		t.Fatalf("rewire did not clean drifted rule: %s", raw)
	}
	if !AmpRtkPermissionsWiredWith([]string{"git"}, true) {
		t.Fatal("rewired permissions not reported wired")
	}
	if AmpRtkPermissionsWiredWith([]string{"git", "docker"}, true) {
		t.Fatal("stale command list passed after cleanup")
	}
}

// Unwire with no config (or no permissions key) is a no-op and creates
// nothing.
func TestAmpRtkPermissionsUnwireAbsentConfigNoop(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	config := util.AmpPathsResolved().Config
	if RemoveAmpRtkPermissionsWith([]string{"git"}) {
		t.Fatal("unwire of absent config reported a change")
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatalf("unwire created config: %v", err)
	}
	if changed, _ := configureAmpRtkPermissions(nil, true); changed {
		t.Fatal("empty configure reported a change")
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatalf("empty configure created config: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"amp.mcpServers":{}}`
	if err := util.WriteFile(config, seed); err != nil {
		t.Fatal(err)
	}
	if RemoveAmpRtkPermissionsWith([]string{"git"}) {
		t.Fatal("unwire without permissions key reported a change")
	}
	if raw, _ := util.ReadFileSafe(config); raw != seed {
		t.Fatalf("unwire without permissions key modified config: %s", raw)
	}
}

func TestAmpRtkPermissionsWiredRejectsStaleAndExtraManaged(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	config := util.AmpPathsResolved().Config
	_, _ = configureAmpRtkPermissions([]string{"git"}, true)
	if AmpRtkPermissionsWiredWith([]string{"git", "ls"}, true) {
		t.Fatal("missing managed rule passed wired check")
	}
	// An extra managed-shape rule from an older rtk command set means the
	// config needs a rewire.
	raw, _ := util.ReadFileSafe(config)
	cfg := util.TryParseJsonc(raw)
	v, _ := cfg.Get("amp.permissions")
	rules, _ := v.([]any)
	extra := util.NewOrderedMap()
	extra.Set("tool", "Bash")
	matches := util.NewOrderedMap()
	matches.Set("cmd", "rtk docker *")
	extra.Set("matches", matches)
	extra.Set("action", "allow")
	cfg.Set("amp.permissions", append(rules, extra))
	if err := util.WriteJSONC(config, raw, cfg); err != nil {
		t.Fatal(err)
	}
	if AmpRtkPermissionsWiredWith([]string{"git"}, true) {
		t.Fatal("extra stale managed rule passed wired check")
	}
}
