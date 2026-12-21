package headroom

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func writeStaleGatewayRecord(t *testing.T) string {
	t.Helper()
	if err := util.EnsureDir(filepath.Dir(byokGatewayPIDPath())); err != nil {
		t.Fatal(err)
	}
	record := byokGatewayOwnership{PID: 999999, Executable: "tokless", Args: []string{byokGatewayServeArg}, Start: "stale-fingerprint"}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(byokGatewayPIDPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return byokGatewayPIDPath()
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

// When a gateway answers /livez but its ownership record does not
// verify, StopBYOKGateway must keep the record: deleting it would
// orphan the live gateway. The record is removed only once the gateway
// is confirmed gone.
func TestStopBYOKGatewayPreservesRecordWhenLiveButUnverifiable(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/livez" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"service":"tokless-byok-gateway","status":"ok"}`))
	}))
	defer live.Close()
	liveURL, err := net.ResolveTCPAddr("tcp", live.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", strconv.Itoa(liveURL.Port))
	recordPath := writeStaleGatewayRecord(t)

	err = StopBYOKGateway()
	if err == nil {
		t.Fatal("StopBYOKGateway = nil, want ownership-verification error")
	}
	if _, statErr := os.Stat(recordPath); statErr != nil {
		t.Fatalf("ownership record after failed verification: %v, want preserved", statErr)
	}
}

// With no gateway answering, the stale record is stale for real:
// StopBYOKGateway succeeds and removes it.
func TestStopBYOKGatewayRemovesRecordWhenGatewayGone(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", strconv.Itoa(freePort(t)))
	recordPath := writeStaleGatewayRecord(t)

	if err := StopBYOKGateway(); err != nil {
		t.Fatalf("StopBYOKGateway with no live gateway: %v", err)
	}
	if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
		t.Fatalf("ownership record after stop: err=%v, want removed", err)
	}
}
