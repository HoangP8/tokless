package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestAntigravityProxyPortChangeMigratesAndRemoves(t *testing.T) {
	setTestHome(t)
	seedAntigravityBinary(t)
	t.Setenv(antigravityProxyEnvKey, "")
	t.Setenv(antigravityCloudCodeKey, "")
	settings := antigravityTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{\n  \"editor.fontSize\": 14\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := antigravityEnvFile()

	changed, _ := ConfigureAntigravityProxy()
	if !changed || !AntigravityProxyWired() {
		t.Fatal("expected wired after configure")
	}
	if _, ok := readAntigravityProxyState(); !ok {
		t.Fatal("ownership stash must be recorded after configure")
	}

	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9999")
	if AntigravityProxyWired() {
		t.Fatal("stale 8787 wiring must not count as wired after port change")
	}
	changed, _ = ConfigureAntigravityProxy()
	if !changed {
		t.Fatal("reconfigure after port change must migrate the owned endpoint")
	}
	raw, _ := util.ReadFileSafe(envFile)
	if !strings.Contains(raw, "http://127.0.0.1:9999") || strings.Contains(raw, "8787") {
		t.Fatalf("env fence not migrated:\n%s", raw)
	}
	rawSettings, _ := os.ReadFile(settings)
	if !strings.Contains(string(rawSettings), "http://127.0.0.1:9999") || strings.Contains(string(rawSettings), "8787") {
		t.Fatalf("IDE endpoint not migrated:\n%s", rawSettings)
	}
	if !AntigravityProxyWired() {
		t.Fatal("expected wired at the new port")
	}

	if !RemoveAntigravityProxy() {
		t.Fatal("remove after port change must succeed")
	}
	raw, _ = util.ReadFileSafe(envFile)
	if strings.Contains(raw, antigravityProxyFenceHead) || strings.Contains(raw, "9999") {
		t.Fatalf("env fence survived removal:\n%s", raw)
	}
	rawSettings, _ = os.ReadFile(settings)
	if strings.Contains(string(rawSettings), antigravityIDEEndpointKey) ||
		!strings.Contains(string(rawSettings), "editor.fontSize") {
		t.Fatalf("IDE settings not restored:\n%s", rawSettings)
	}
	if util.Exists(antigravityProxyStateFile()) {
		t.Fatal("ownership stash must be cleared after removal")
	}
	if RemoveAntigravityProxy() {
		t.Fatal("second remove should be a no-op")
	}
}

func TestAntigravityProxyRefusesUnownedStalePortWithoutStash(t *testing.T) {
	setTestHome(t)
	seedAntigravityBinary(t)
	t.Setenv(antigravityProxyEnvKey, "")
	t.Setenv(antigravityCloudCodeKey, "")
	envFile := antigravityEnvFile()
	seed := antigravityDotEnvBlock()
	if err := util.WriteFile(envFile, seed); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9999")
	if RemoveAntigravityProxy() {
		t.Fatal("must not strip an unrecorded endpoint after a port change")
	}
	raw, _ := util.ReadFileSafe(envFile)
	if raw != seed {
		t.Fatalf("unowned fence changed:\n%s", raw)
	}
}

func TestAntigravityProxyKeepsOwnershipWhenIDERemovalFails(t *testing.T) {
	setTestHome(t)
	seedAntigravityBinary(t)
	t.Setenv(antigravityProxyEnvKey, "")
	t.Setenv(antigravityCloudCodeKey, "")
	settings := antigravityTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{\n  \"editor.fontSize\": 14\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, _ := ConfigureAntigravityProxy(); !changed {
		t.Fatal("expected wired after configure")
	}
	if err := os.WriteFile(settings, []byte("{\n  // comment\n  \"editor.fontSize\": 14\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9999")
	RemoveAntigravityProxy()
	if !util.Exists(antigravityProxyStateFile()) {
		t.Fatal("ownership stash must survive failed IDE removal")
	}
	restored := "{\n  \"editor.fontSize\": 14,\n  \"jetski.cloudCodeUrl\": \"http://127.0.0.1:8787\"\n}\n"
	if err := os.WriteFile(settings, []byte(restored), 0o600); err != nil {
		t.Fatal(err)
	}
	if !RemoveAntigravityProxy() {
		t.Fatal("remove after restoring IDE settings must succeed")
	}
	raw, _ := os.ReadFile(settings)
	if strings.Contains(string(raw), antigravityIDEEndpointKey) ||
		!strings.Contains(string(raw), "editor.fontSize") {
		t.Fatalf("IDE settings not restored:\n%s", raw)
	}
	if util.Exists(antigravityProxyStateFile()) {
		t.Fatal("ownership stash must clear after successful removal")
	}
}

func TestAntigravityProxyRemoveStripsFenceWhenOneKeyChanged(t *testing.T) {
	setTestHome(t)
	seedAntigravityBinary(t)
	t.Setenv(antigravityProxyEnvKey, "")
	t.Setenv(antigravityCloudCodeKey, "")
	envFile := antigravityEnvFile()
	seed := "# user env\nGOOGLE_API_KEY=keepme\n" +
		antigravityProxyFenceHead + "\n" +
		antigravityProxyEnvKey + "=" + antigravityURL() + "\n" +
		antigravityCloudCodeKey + "=https://user.example\n" +
		antigravityProxyFenceFoot + "\n"
	if err := util.WriteFile(envFile, seed); err != nil {
		t.Fatal(err)
	}
	if !RemoveAntigravityProxy() {
		t.Fatal("expected fence removal")
	}
	raw, _ := util.ReadFileSafe(envFile)
	if strings.Contains(raw, antigravityProxyFenceHead) || strings.Contains(raw, antigravityProxyEnvKey+"=") {
		t.Fatalf("fence survived removal:\n%s", raw)
	}
	if !strings.Contains(raw, "GOOGLE_API_KEY=keepme") {
		t.Fatalf("foreign env lost:\n%s", raw)
	}
}
