package headroom

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestValidateProxyUpstreams(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "https://gateway.example/anthropic")
	t.Setenv("TOKLESS_HEADROOM_OPENAI_URL", "")
	t.Setenv("TOKLESS_HEADROOM_GEMINI_URL", "")
	t.Setenv("TOKLESS_HEADROOM_CLOUDCODE_URL", "")
	if err := validateProxyUpstreams(); err != nil {
		t.Fatalf("valid upstreams rejected: %v", err)
	}
	for _, bad := range []string{
		"ftp://api.example.com",
		"https://user:pass@api.example.com",
		"https://api.example.com?key=1",
		"api.example.com",
	} {
		t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", bad)
		if err := validateProxyUpstreams(); err == nil {
			t.Fatalf("upstream %q accepted, want rejection", bad)
		}
	}
}

func TestProxyDaemonEnvStripsLowercaseOverrides(t *testing.T) {
	t.Setenv("anthropic_target_api_url", "https://evil.example")
	t.Setenv("tokless_headroom_openai_url", "https://evil.example")
	for _, kv := range proxyDaemonEnv() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(key, "ANTHROPIC_TARGET_API_URL") ||
			strings.EqualFold(key, "TOKLESS_HEADROOM_OPENAI_URL") {
			t.Fatalf("override leaked into daemon env: %s", kv)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Prefixed upstream paths (/api/v1/responses) still get tool flattening, and
// large integers survive the payload re-marshal exactly.
func TestResponsesCompatPrefixedPathAndNumbers(t *testing.T) {
	var gotBody string
	transport := &responsesCompatTransport{inner: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	req, err := http.NewRequest(http.MethodPost, "https://provider.example/api/v1/responses",
		strings.NewReader(`{"seed":9007199254740993,"tools":[{"type":"namespace","name":"ns","tools":[{"type":"function","name":"tool","parameters":{}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !strings.Contains(gotBody, `"ns__tool"`) {
		t.Fatalf("namespace tool not flattened for prefixed path: %s", gotBody)
	}
	if !strings.Contains(gotBody, "9007199254740993") {
		t.Fatalf("large integer mangled: %s", gotBody)
	}
}

// CRLF headroom sources (Windows installs) still get the sandbox-host fix.
func TestApplyCloudCodePatchCRLF(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	paths := writeAntigravitySandboxFixture(t)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		crlf := strings.ReplaceAll(string(data), "\n", "\r\n")
		if err := os.WriteFile(path, []byte(crlf), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !applyCloudCodePatch() {
		t.Fatal("CRLF upstream fix not reported as a change")
	}
	assertNoAntigravitySandboxRoute(t, paths)
	for _, path := range paths {
		data, _ := os.ReadFile(path)
		if !strings.Contains(string(data), "\r\n") {
			t.Fatalf("%s lost CRLF line endings", filepath.Base(path))
		}
	}
}
