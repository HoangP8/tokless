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

// Foreign rtk rules (broad `rtk *`, unmanaged subcommands, managed-looking
// rules with extra keys) survive wire and unwire and do not break the
// wired check.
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
	for _, want := range []string{"rtk *", "rtk docker *", "/mine", `"ask"`, "rtk git *", "rtk ls *"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("configured rules missing %q: %s", want, raw)
		}
	}
	if changed, _ := configureAmpRtkPermissions(commands, true); changed {
		t.Fatal("re-wire was not idempotent with foreign rules present")
	}
	if !RemoveAmpRtkPermissionsWith(commands) {
		t.Fatal("expected managed rules removed")
	}
	raw, _ = util.ReadFileSafe(config)
	for _, want := range []string{"rtk *", "rtk docker *", "/mine", `"ask"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("foreign rule %q lost on unwire: %s", want, raw)
		}
	}
	// The managed-shape git rule is gone; the extra-key git rule remains.
	if strings.Count(raw, "rtk git *") != 1 || strings.Count(raw, "rtk ls *") != 1 {
		t.Fatalf("managed rules not removed exactly: %s", raw)
	}
	// With the command list unavailable the managed set is unknown, so
	// unwire must not strip anything.
	before := raw
	if updateAmpRtkPermissions(true, nil, false) {
		t.Fatal("unavailable command list stripped rules")
	}
	if raw, _ := util.ReadFileSafe(config); raw != before {
		t.Fatalf("unavailable unwire modified config: %s", raw)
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

func TestAmpRtkPermissionsWiredRejectsStale(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	_, _ = configureAmpRtkPermissions([]string{"git"}, true)
	if AmpRtkPermissionsWiredWith([]string{"git", "ls"}, true) {
		t.Fatal("stale command list passed")
	}
}
