//go:build linux

package headroom

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func TestProxyAutostartUnitBody(t *testing.T) {
	body := proxyAutostartUnitBody("/home/u/.local/bin/tokless")
	bin := `/home/u/.local/bin/tokless`
	for _, want := range []string{
		"__proxy-run",
		bin,
		"WantedBy=default.target",
		"Type=simple",
		"Restart=on-failure",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("unit missing %q:\n%s", want, body)
		}
	}
	spaced := proxyAutostartUnitBody(`/tmp/tokless bin/tokless`)
	if !strings.Contains(spaced, `"/tmp/tokless bin/tokless"`) {
		t.Fatalf("spaces not quoted:\n%s", spaced)
	}
}

func TestStopProxyAutostartUnitPropagatesFailure(t *testing.T) {
	oldStop := stopProxyAutostartUnit
	t.Cleanup(func() { stopProxyAutostartUnit = oldStop })
	stopProxyAutostartUnit = func() error { return os.ErrPermission }
	if err := stopProxyAutostartUnit(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("stopProxyAutostartUnit = %v, want permission error", err)
	}
}

// systemd removes the old process itself, so its ownership record must be
// cleared too, or the next start restarts the healthy replacement.
func TestStartProxyRestartsSupervisedProxyOnceWhenAllowlistChanges(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	args := proxyArgs(8787)
	if err := util.WriteFile(proxyAutostartUnitPath(), proxyAutostartUnitBody(util.ToklessAbs())); err != nil {
		t.Fatal(err)
	}
	if err := writeProxySupervisedState(5380, bin, args, nil, "start"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(proxySupervisedFile())
	var st proxySupervisedState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	st.AllowedBaseURLs = "https://old.provider.com"
	stale, _ := json.Marshal(st)
	if err := os.WriteFile(proxySupervisedFile(), stale, 0o600); err != nil {
		t.Fatal(err)
	}

	livePID, stops, spawns := 5380, 0, 0
	oldStop := stopProxyAutostartUnit
	t.Cleanup(func() { stopProxyAutostartUnit = oldStop })
	stopProxyAutostartUnit = func() error { stops++; livePID = 0; return nil }
	proxyLiveZProbe = func(time.Duration) bool { return livePID != 0 }
	proxyGone = func(p *os.Process) bool { return p.Pid != livePID }
	proxyKill = func(p *os.Process) error {
		if p.Pid == livePID {
			livePID = 0
		}
		return nil
	}
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		if pid != livePID && pid != os.Getpid() {
			return processIdentityInfo{}, os.ErrProcessDone
		}
		return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
	}
	proxySpawn = func(cmd *exec.Cmd) error {
		spawns++
		livePID = 5380 + spawns
		cmd.Process = &os.Process{Pid: livePID}
		return nil
	}

	for i := 1; i <= 2; i++ {
		if err := StartProxy(); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if stops != 1 || spawns != 1 {
		t.Fatalf("supervisor stops = %d, spawns = %d, want 1 and 1", stops, spawns)
	}
}

func TestProxyAutostartConfiguredIncludesInactiveManagedUnit(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := util.WriteFile(filepath.Join(config, "systemd", "user", proxyAutostartUnit), proxyAutostartUnitBody(util.ToklessAbs())); err != nil {
		t.Fatal(err)
	}
	if !ProxyAutostartConfigured() {
		t.Fatal("managed inactive unit must count as configured")
	}
}

func TestProxyAutostartUnitPathIgnoresRelativeXDGConfigHome(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "relative-config")
	want := filepath.Join(util.Home(), ".config", "systemd", "user", proxyAutostartUnit)
	if got := proxyAutostartUnitPath(); got != want {
		t.Fatalf("proxyAutostartUnitPath() = %q, want %q", got, want)
	}
}

func fakeSystemctl(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "systemctl.log")
	script := `#!/bin/sh
echo "$@" >> "$SYSTEMCTL_LOG"
case "$*" in
  *is-active*)
    printf '%s\n' "$FAKE_IS_ACTIVE"
    if [ "$FAKE_IS_ACTIVE" = "active" ]; then exit 0; fi
    exit 3
    ;;
  *stop*)
    exit "${FAKE_STOP_EXIT:-0}"
    ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(binDir, "systemctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SYSTEMCTL_LOG", logPath)
	t.Setenv("PATH", binDir)
	return logPath
}

func writeByokGatewayUnit(t *testing.T) {
	t.Helper()
	unitDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unitPath := filepath.Join(unitDir, byokGatewayAutostartUnit)
	if err := os.WriteFile(unitPath, []byte("[Unit]\n# tokless-managed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSystemctlLog(t *testing.T, logPath string) string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(raw)
}

func TestStopByokGatewaySupervisorSkipsWhenUnitMissing(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	logPath := fakeSystemctl(t)
	if err := stopByokGatewaySupervisor(); err != nil {
		t.Fatalf("stopByokGatewaySupervisor() = %v, want nil", err)
	}
	if log := readSystemctlLog(t, logPath); log != "" {
		t.Fatalf("systemctl must not run when unit is absent, ran: %s", log)
	}
}

func TestStopByokGatewaySupervisorSkipsInactiveUnit(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeByokGatewayUnit(t)
	logPath := fakeSystemctl(t)
	t.Setenv("FAKE_IS_ACTIVE", "inactive")
	if err := stopByokGatewaySupervisor(); err != nil {
		t.Fatalf("stopByokGatewaySupervisor() = %v, want nil", err)
	}
	log := readSystemctlLog(t, logPath)
	if !strings.Contains(log, "is-active") {
		t.Fatalf("inactive unit must be probed with is-active, log: %s", log)
	}
	if strings.Contains(log, "stop ") {
		t.Fatalf("inactive unit must not be stopped, log: %s", log)
	}
}

func TestStopByokGatewaySupervisorStopsActiveUnit(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeByokGatewayUnit(t)
	logPath := fakeSystemctl(t)
	t.Setenv("FAKE_IS_ACTIVE", "active")
	if err := stopByokGatewaySupervisor(); err != nil {
		t.Fatalf("stopByokGatewaySupervisor() = %v, want nil", err)
	}
	log := readSystemctlLog(t, logPath)
	if !strings.Contains(log, "stop "+byokGatewayAutostartUnit) {
		t.Fatalf("active unit must be stopped, log: %s", log)
	}
}

func TestStopByokGatewaySupervisorPropagatesStopFailure(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeByokGatewayUnit(t)
	_ = fakeSystemctl(t)
	t.Setenv("FAKE_IS_ACTIVE", "active")
	t.Setenv("FAKE_STOP_EXIT", "1")
	if err := stopByokGatewaySupervisor(); err == nil {
		t.Fatal("systemctl stop failure must propagate")
	}
}

func TestProxyAutostartMechanismNamesHostMechanism(t *testing.T) {
	if got := ProxyAutostartMechanism(); !strings.Contains(got, proxyAutostartUnit) {
		t.Fatalf("ProxyAutostartMechanism() = %q, missing %q", got, proxyAutostartUnit)
	}
}
