package headroom

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// writeAntigravitySandboxFixture installs headroom sources that route Antigravity to the sandbox host.
func writeAntigravitySandboxFixture(t *testing.T) []string {
	t.Helper()
	pkg := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai", "lib", "python3.12", "site-packages", "headroom")
	sandbox := "ANTIGRAVITY_DAILY_API_URL = \"https://daily-cloudcode-pa.sandbox.googleapis.com\"\n"
	files := map[string]string{
		// Already carries the tool-schema patch, so only the upstream fix may apply.
		filepath.Join(pkg, "proxy", "handlers", "gemini.py"): sandbox + "# " + cloudCodePatchMarker + "\n" +
			"    def _resolve_cloudcode_base_url(self, is_antigravity: bool) -> str:\n" +
			"        if is_antigravity:\n" +
			"            return ANTIGRAVITY_DAILY_API_URL\n" +
			"        return getattr(self, \"CLOUDCODE_API_URL\", DEFAULT_CLOUDCODE_API_URL).rstrip(\"/\")\n",
		filepath.Join(pkg, "providers", "cloudcode", "runtime.py"): sandbox +
			"def cloudcode_passthrough_target(user_agent: str | None, default_target: str) -> str:\n" +
			"    if is_antigravity_user_agent(user_agent):\n" +
			"        return ANTIGRAVITY_DAILY_API_URL\n" +
			"    return default_target\n",
	}
	var paths []string
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

// assertNoAntigravitySandboxRoute fails when a fixture still routes Antigravity to the sandbox host.
func assertNoAntigravitySandboxRoute(t *testing.T, paths []string) map[string]string {
	t.Helper()
	patched := map[string]string{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "return ANTIGRAVITY_DAILY_API_URL") {
			t.Fatalf("%s still routes Antigravity to the sandbox host:\n%s", filepath.Base(path), data)
		}
		patched[path] = string(data)
	}
	return patched
}

// Antigravity routes must honor --cloudcode-api-url, not Google's locked-down sandbox host (#76).
func TestApplyCloudCodePatchDropsAntigravitySandboxHost(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	paths := writeAntigravitySandboxFixture(t)
	if !applyCloudCodePatch() {
		t.Fatal("upstream fix not reported as a change")
	}
	patched := assertNoAntigravitySandboxRoute(t, paths)
	if applyCloudCodePatch() {
		t.Fatal("second run reported a change")
	}
	for path, want := range patched {
		if data, _ := os.ReadFile(path); string(data) != want {
			t.Fatalf("%s changed on second run", filepath.Base(path))
		}
	}
}

func TestPatchCloudCodeGeminiAlreadyPatchedIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gemini.py")
	input := "existing\n" + cloudCodePatchMarker + "\n"
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := patchCloudCodeGemini(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("already patched file reported changed")
	}
	output, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != input {
		t.Fatalf("file changed: %q", output)
	}
}

func TestPatchCloudCodeGeminiMissingAnchorLeavesFileUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gemini.py")
	input := "        contents = request_payload.get(\"contents\", [])\n        headers = dict(request.headers.items())\n"
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := patchCloudCodeGemini(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("missing-anchor file reported changed")
	}
	output, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != input {
		t.Fatalf("file changed: %q", output)
	}
}
