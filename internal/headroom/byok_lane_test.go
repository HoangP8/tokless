package headroom

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestBYOKLaneRequiresRouteToken(t *testing.T) {
	hits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if got := r.Header.Get(byokLaneAuthHeader); got != "" {
			t.Errorf("upstream saw the lane token %q", got)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	activeBYOKRoutes.Store(nil)
	lane := byokLaneHandler(BYOKRoute{ID: "openai-a", Token: "token-a"}, target)
	for token, want := range map[string]int{"": http.StatusBadGateway, "token-b": http.StatusBadGateway, "token-a": http.StatusCreated} {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		if token != "" {
			req.Header.Set(byokLaneAuthHeader, token)
		}
		rec := httptest.NewRecorder()
		lane.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("token %q status = %d, want %d", token, rec.Code, want)
		}
	}
	if hits != 1 {
		t.Errorf("upstream hits = %d, want 1", hits)
	}
}
