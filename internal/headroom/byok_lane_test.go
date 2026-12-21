package headroom

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// Per-lane BYOK listeners must refuse requests that never passed gateway
// authorization: no lane-auth token, a wrong token, a non-POST method, or
// a non-canonical path must never reach the route's upstream.
func TestBYOKLaneRejectsUnauthenticatedAndUnvalidated(t *testing.T) {
	var upstreamHits atomic.Int64
	var sawLaneAuth, sawRouteHeader atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		sawLaneAuth.Store(r.Header.Get(byokLaneAuthHeader))
		sawRouteHeader.Store(r.Header.Get(byokRouteHeader))
		w.WriteHeader(http.StatusCreated)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	route := BYOKRoute{ID: "openai-a", Token: "token-a", Protocol: "openai-chat", Upstream: upstream.URL}
	lane := httptest.NewServer(byokLaneHandler(route, target))
	defer lane.Close()
	client := lane.Client()

	post := func(path, laneAuth string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, lane.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if laneAuth != "" {
			req.Header.Set(byokLaneAuthHeader, laneAuth)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	if resp := post("/v1/chat/completions", ""); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("no token status = %d, want %d", resp.StatusCode, http.StatusBadGateway)
	}
	if resp := post("/v1/chat/completions", "token-b"); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("wrong token status = %d, want %d", resp.StatusCode, http.StatusBadGateway)
	}
	if resp := post("/any/path", "token-a"); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("unvalidated path status = %d, want %d", resp.StatusCode, http.StatusBadGateway)
	}
	if resp := post("/v1/chat/completions?debug=1", "token-a"); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("query status = %d, want %d", resp.StatusCode, http.StatusBadGateway)
	}
	req, err := http.NewRequest(http.MethodDelete, lane.URL+"/v1/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(byokLaneAuthHeader, "token-a")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE status = %d, want %d", resp.StatusCode, http.StatusMethodNotAllowed)
	}
	if hits := upstreamHits.Load(); hits != 0 {
		t.Fatalf("upstream hits = %d, want 0 for refused requests", hits)
	}

	if resp := post("/v1/chat/completions", "token-a"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("authorized status = %d, want %d", resp.StatusCode, http.StatusCreated)
	}
	if hits := upstreamHits.Load(); hits != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits)
	}
	if got := sawLaneAuth.Load(); got != "" {
		t.Fatalf("upstream saw lane-auth header %q, want stripped", got)
	}
	if got := sawRouteHeader.Load(); got != "" {
		t.Fatalf("upstream saw route header %q, want stripped", got)
	}
}

// The gateway -> lane hop must present the token: a request through
// byokLaneProxy reaches the upstream, while the same request sent
// directly to the lane is refused (covered above).
func TestBYOKLaneProxyPresentsRouteToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	route := BYOKRoute{ID: "openai-a", Token: "token-a", Protocol: "openai-chat", Upstream: upstream.URL}
	lane := httptest.NewServer(byokLaneHandler(route, target))
	defer lane.Close()
	laneTarget, err := url.Parse(lane.URL)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(byokLaneProxy(route, laneTarget))
	defer front.Close()
	req, err := http.NewRequest(http.MethodPost, front.URL+"/v1/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("gateway-to-lane status = %d, want %d", resp.StatusCode, http.StatusAccepted)
	}
}

// Lane servers must carry the gateway timeout set, not zero values.
func TestBYOKLaneServerTimeoutsMatchGateway(t *testing.T) {
	target, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	server := byokLaneServer(BYOKRoute{ID: "openai-a", Token: "token-a", Protocol: "openai-chat"}, target)
	if server.ReadHeaderTimeout != 10*time.Second || server.ReadTimeout != 30*time.Second || server.WriteTimeout != 0 || server.IdleTimeout != 90*time.Second {
		t.Fatalf("lane timeouts = %v/%v/%v/%v, want gateway set 10s/30s/0/90s",
			server.ReadHeaderTimeout, server.ReadTimeout, server.WriteTimeout, server.IdleTimeout)
	}
	if server.Handler == nil {
		t.Fatal("lane server handler is nil")
	}
}
