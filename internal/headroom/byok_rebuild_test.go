package headroom

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func TestBYOKGatewayServesExistingRoutesDuringRebuild(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	finish := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "o")
		if r.Header.Get("X-Slow") != "" {
			_ = http.NewResponseController(w).Flush()
			<-finish
		}
		_, _ = io.WriteString(w, "k")
	}))
	defer upstream.Close()
	old := byokTransportFactory
	byokTransportFactory = func() http.RoundTripper { return &http.Transport{MaxIdleConnsPerHost: 20} }
	t.Cleanup(func() { byokTransportFactory = old; activeBYOKRoutes.Store(nil) })
	const added = 5
	var tokens [added + 1]string
	for i := range tokens {
		var err error
		if tokens[i], err = util.NewRoutingToken(); err != nil {
			t.Fatal(err)
		}
	}
	routes := []BYOKRoute{{ID: "route-0", Token: tokens[0], Protocol: "openai-chat", Upstream: upstream.URL}}
	if err := SaveBYOKRoutes(routes); err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(freePort(t))
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", port)
	serveDone := make(chan error, 1)
	go func() { serveDone <- RunBYOKGatewayServe() }()
	t.Cleanup(func() {
		_ = StopBYOKGateway()
		select {
		case <-serveDone:
		case <-time.After(5 * time.Second):
		}
	})
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 20}}
	post := func(i int, slow string) error {
		req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+port+"/v1/chat/completions", strings.NewReader(`{}`))
		req.Header.Set(byokRouteHeader, "route-"+strconv.Itoa(i)+"."+tokens[i])
		req.Header.Set("X-Slow", slow)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err == nil && string(body) != "ok" {
			err = fmt.Errorf("%d %s", resp.StatusCode, body)
		}
		return err
	}
	waitFor := func(i int) {
		t.Helper()
		var err error
		// Slow disks take seconds to save the routing state.
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if err = post(i, ""); err == nil {
				return
			}
		}
		t.Fatalf("route-%d not served: %v", i, err)
	}
	waitFor(0)
	slow := make(chan error, 1)
	go func() { slow <- post(0, "yes") }()

	stop := make(chan struct{})
	var clients sync.WaitGroup
	var mu sync.Mutex
	failures, total := map[string]int{}, 0
	for i := 0; i < 8; i++ {
		clients.Add(1)
		go func() {
			defer clients.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				err := post(0, "")
				mu.Lock()
				total++
				if err != nil {
					failures[err.Error()]++
				}
				mu.Unlock()
				time.Sleep(time.Millisecond)
			}
		}()
	}
	stopClients := sync.OnceFunc(func() { close(stop); clients.Wait() })
	defer stopClients()
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	for i := 1; i <= added; i++ {
		routes = append(routes, BYOKRoute{ID: "route-" + strconv.Itoa(i), Token: tokens[i], Protocol: "openai-chat", Upstream: upstream.URL})
		if err := SaveBYOKRoutes(routes); err != nil {
			t.Fatal(err)
		}
		waitFor(i)
	}
	stopClients()
	// Past the point where the first lanes are closed.
	time.Sleep(1500 * time.Millisecond)
	release()
	if err := <-slow; err != nil {
		t.Errorf("stream opened before the changes: %v", err)
	}
	t.Logf("%d requests", total)
	if len(failures) != 0 {
		t.Fatalf("requests failed while routes were added: %v", failures)
	}
}

func TestBYOKWatcherAppliesRoutesWrittenBeforeItStarts(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride(""); activeBYOKRoutes.Store(nil) })
	token, err := util.NewRoutingToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveBYOKRoutes([]BYOKRoute{{ID: "route", Token: token, Protocol: "openai-chat", Upstream: "http://127.0.0.1:1"}}); err != nil {
		t.Fatal(err)
	}
	stop, done, changed := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	go func() {
		defer close(done)
		runBYOKWatcher(byokRoutesPath(), stop, 5*time.Millisecond, changed)
	}()
	defer func() { close(stop); <-done }()
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("routes written before the watcher started were not applied")
	}
}

func TestBYOKLaneRefusesChangedRoute(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride(""); activeBYOKRoutes.Store(nil) })
	served := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer served.Close()
	target, err := url.Parse(served.URL)
	if err != nil {
		t.Fatal(err)
	}
	old := byokTransportFactory
	byokTransportFactory = func() http.RoundTripper { return &http.Transport{Proxy: nil} }
	t.Cleanup(func() { byokTransportFactory = old })
	route := BYOKRoute{ID: "a", Token: "token-a", Protocol: "openai-chat", Upstream: served.URL}
	other := BYOKRoute{ID: "b", Token: "token-b", Protocol: "openai-chat", Upstream: served.URL}
	moved := route
	moved.Upstream = "https://api.example.com"
	lane := byokLaneHandler(route, target)
	for _, tc := range []struct {
		name   string
		routes []BYOKRoute
		want   int
	}{
		{"unchanged", []BYOKRoute{route, other}, http.StatusOK},
		{"new upstream", []BYOKRoute{moved, other}, http.StatusBadGateway},
		{"removed", []BYOKRoute{other}, http.StatusBadGateway},
	} {
		if err := SaveBYOKRoutes(tc.routes); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
		req.Header.Set(byokLaneAuthHeader, route.Token)
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
