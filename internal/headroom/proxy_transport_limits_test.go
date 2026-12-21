package headroom

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLLMResponseHeaderTimeoutDefaultExceedsOldBound(t *testing.T) {
	if llmResponseHeaderTimeout <= 60*time.Second {
		t.Fatalf("llmResponseHeaderTimeout = %v, want well above the old 60s bound", llmResponseHeaderTimeout)
	}
	transport, ok := routerTransport.(*http.Transport)
	if !ok {
		t.Fatalf("routerTransport = %T, want *http.Transport", routerTransport)
	}
	if transport.ResponseHeaderTimeout != llmResponseHeaderTimeout {
		t.Fatalf("router ResponseHeaderTimeout = %v, want %v", transport.ResponseHeaderTimeout, llmResponseHeaderTimeout)
	}
}

// TestByokTransportSlowHeadersSurvive uses test-scale timeout values: the
// upstream delays its response headers by 300ms. A transport bounded at
// 50ms (the scaled equivalent of the old, too-tight bound) fails, while
// the production transport at a 1s test-scale bound lets the slow
// non-streaming response through.
func TestByokTransportSlowHeadersSurvive(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	old := llmResponseHeaderTimeout
	defer func() { llmResponseHeaderTimeout = old }()

	llmResponseHeaderTimeout = 50 * time.Millisecond
	req, err := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newByokTransport().RoundTrip(req); err == nil {
		t.Fatal("50ms header bound should have cut off the 300ms upstream")
	}

	llmResponseHeaderTimeout = time.Second
	req, err = http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := newByokTransport().RoundTrip(req)
	if err != nil {
		t.Fatalf("slow upstream should survive under the raised bound: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"ok":true}` {
		t.Fatalf("body = %s", body)
	}
}

type stubRoundTripper struct {
	called bool
	body   []byte
}

func (s *stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	s.called = true
	if req.Body != nil {
		s.body, _ = io.ReadAll(req.Body)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		Request:    req,
	}, nil
}

func compatRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://upstream/v1/responses", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}
