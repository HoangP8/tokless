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

func writeGatewayRecord(t *testing.T, pid int) string {
	t.Helper()
	if err := util.EnsureDir(filepath.Dir(byokGatewayPIDPath())); err != nil {
		t.Fatal(err)
	}
	record := byokGatewayOwnership{PID: pid, Executable: "tokless", Args: []string{byokGatewayServeArg}, Start: "fingerprint"}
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

func TestStopBYOKGatewayKeepsRecordOfUnverifiedLiveGateway(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"service":"tokless-byok-gateway","status":"ok"}`))
	}))
	defer live.Close()
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", strconv.Itoa(live.Listener.Addr().(*net.TCPAddr).Port))
	recordPath := writeGatewayRecord(t, 999999)

	if err := StopBYOKGateway(); err == nil {
		t.Fatal("StopBYOKGateway = nil, want ownership error")
	}
	if _, err := os.Stat(recordPath); err != nil {
		t.Fatalf("ownership record not kept: %v", err)
	}
}

func TestStopBYOKGatewayRemovesRecordWhenGatewayGone(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", strconv.Itoa(freePort(t)))
	recordPath := writeGatewayRecord(t, 999999)

	if err := StopBYOKGateway(); err != nil {
		t.Fatalf("StopBYOKGateway with no live gateway: %v", err)
	}
	if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
		t.Fatalf("ownership record after stop: err=%v, want removed", err)
	}
}

func TestStopBYOKGatewayStopsDegradedGateway(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	oldIdentity, oldKill, oldGone := proxyIdentity, proxyKill, proxyGone
	t.Cleanup(func() {
		util.SetHomeOverride("")
		proxyIdentity, proxyKill, proxyGone = oldIdentity, oldKill, oldGone
	})
	degraded := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer degraded.Close()
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", strconv.Itoa(degraded.Listener.Addr().(*net.TCPAddr).Port))
	recordPath := writeGatewayRecord(t, os.Getpid())
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: "tokless", Args: []string{byokGatewayServeArg}, Start: "fingerprint"}, nil
	}
	killed := false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	proxyGone = func(*os.Process) bool { return killed }

	if err := StopBYOKGateway(); err != nil || !killed {
		t.Fatalf("StopBYOKGateway = %v, killed = %v", err, killed)
	}
	if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
		t.Fatalf("ownership record after stop: %v", err)
	}
}
