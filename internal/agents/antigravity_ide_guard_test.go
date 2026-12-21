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

// A malformed IDE settings.json must not panic the wired check (used by
// doctor/status) or the remove path: TryParseJsonc returns nil there.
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

// Losing the IDE ownership state file must not make configure record the
// proxy URL as the user's original value: the endpoint is adopted as a
// tokless-written value, so removal deletes the key outright.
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
