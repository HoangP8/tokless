package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func seedAntigravityIDESettings(t *testing.T) string {
	t.Helper()
	settings := antigravityTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{\n  \"editor.fontSize\": 14\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return settings
}

func TestAntigravityIDEProxyMalformedSettingsNoPanic(t *testing.T) {
	setTestHome(t)
	settings := seedAntigravityIDESettings(t)
	if changed, err := configureAntigravityIDE(); err != nil || !changed {
		t.Fatalf("configure: changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(settings, []byte("{invalid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if AntigravityIDEProxyWired() {
		t.Fatal("malformed settings must not report wired")
	}
	if removeAntigravityIDE() {
		t.Fatal("malformed settings must not report removal")
	}
}

func TestAntigravityIDEProxyAdoptsStatelessEndpoint(t *testing.T) {
	setTestHome(t)
	settings := seedAntigravityIDESettings(t)
	if changed, err := configureAntigravityIDE(); err != nil || !changed {
		t.Fatalf("configure: changed=%v err=%v", changed, err)
	}
	if err := os.Remove(antigravityIDEStateFile()); err != nil {
		t.Fatal(err)
	}
	if changed, err := configureAntigravityIDE(); err != nil || changed {
		t.Fatalf("stateless reconfigure: changed=%v err=%v", changed, err)
	}
	state, ok := readAntigravityIDEState()
	if !ok {
		t.Fatal("adoption must restore the ownership state")
	}
	if state.HadValue {
		t.Fatal("adopted endpoint must not be recorded as a user value")
	}
	if !AntigravityIDEProxyWired() {
		t.Fatal("adopted endpoint must count as wired")
	}
	if !removeAntigravityIDE() {
		t.Fatal("remove of adopted endpoint failed")
	}
	raw, _ := os.ReadFile(settings)
	if strings.Contains(string(raw), antigravityIDEEndpointKey) {
		t.Fatalf("endpoint key survived removal:\n%s", raw)
	}
	if !strings.Contains(string(raw), "editor.fontSize") {
		t.Fatalf("user settings lost:\n%s", raw)
	}
	if util.Exists(antigravityIDEStateFile()) {
		t.Fatal("state file must be gone after removal")
	}
}

func TestAntigravityIDEProxyAdoptsStaleOwnedEndpoint(t *testing.T) {
	setTestHome(t)
	settings := seedAntigravityIDESettings(t)
	if changed, err := configureAntigravityIDE(); err != nil || !changed {
		t.Fatalf("configure: changed=%v err=%v", changed, err)
	}
	if err := os.Remove(antigravityIDEStateFile()); err != nil {
		t.Fatal(err)
	}
	if err := saveAntigravityProxyState(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9999")
	if changed, err := configureAntigravityIDE(); err != nil || !changed {
		t.Fatalf("stale adoption: changed=%v err=%v", changed, err)
	}
	state, ok := readAntigravityIDEState()
	if !ok {
		t.Fatal("adoption must restore the ownership state")
	}
	if state.HadValue {
		t.Fatal("stale adopted endpoint must not be recorded as a user value")
	}
	raw, _ := os.ReadFile(settings)
	if !strings.Contains(string(raw), "http://127.0.0.1:9999") {
		t.Fatalf("settings not migrated to current endpoint:\n%s", raw)
	}
	if !removeAntigravityIDE() {
		t.Fatal("remove of stale adopted endpoint failed")
	}
	raw, _ = os.ReadFile(settings)
	if strings.Contains(string(raw), antigravityIDEEndpointKey) ||
		!strings.Contains(string(raw), "editor.fontSize") {
		t.Fatalf("stale endpoint not removed cleanly:\n%s", raw)
	}
}
