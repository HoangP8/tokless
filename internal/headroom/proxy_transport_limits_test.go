package headroom

import (
	"net/http"
	"testing"
)

func TestLLMTransportsWaitForSlowHeaders(t *testing.T) {
	for name, transport := range map[string]http.RoundTripper{"byok": newByokTransport(), "router": routerTransport} {
		if got := transport.(*http.Transport).ResponseHeaderTimeout; got != llmResponseHeaderTimeout {
			t.Errorf("%s ResponseHeaderTimeout = %v, want %v", name, got, llmResponseHeaderTimeout)
		}
	}
}
