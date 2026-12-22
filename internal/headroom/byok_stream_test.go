package headroom

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

type slowBody struct{ io.ReadCloser }

func (b slowBody) Read(p []byte) (int, error) {
	time.Sleep(20 * time.Millisecond)
	return b.ReadCloser.Read(p[:min(len(p), 8)])
}

type slowBodyTransport struct{ http.RoundTripper }

func (t slowBodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Body = slowBody{r.Body}
	return t.RoundTripper.RoundTrip(r)
}

func TestBYOKKeepsStreamWhenReplyBeatsRequestBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.EnableFullDuplex()
		_, _ = io.WriteString(w, "first ")
		_ = rc.Flush()
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "last")
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	old := byokTransportFactory
	t.Cleanup(func() { byokTransportFactory = old; activeBYOKRoutes.Store(nil) })
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	route := BYOKRoute{ID: "a", Token: "token-a", Protocol: "openai-chat", Upstream: upstream.URL}
	if err := SaveBYOKRoutes([]BYOKRoute{route}); err != nil {
		t.Fatal(err)
	}
	byokTransportFactory = func() http.RoundTripper { return slowBodyTransport{&http.Transport{}} }
	for name, handler := range map[string]http.Handler{"lane": byokLaneHandler(route, target), "gateway": byokGatewayHandler(nil)} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(handler)
			defer server.Close()
			req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", strings.NewReader(strings.Repeat("x", 64)))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set(byokLaneAuthHeader, "token-a")
			req.Header.Set(byokRouteHeader, "a.token-a")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "first last" {
				t.Fatalf("stream = %q, %v", body, err)
			}
		})
	}
}
