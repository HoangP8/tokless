package headroom

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/testhome"
	"github.com/HoangP8/tokless/internal/util"
)

func isolateProxyOps(t *testing.T) {
	t.Helper()
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "")
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "")
	t.Setenv("TOKLESS_HEADROOM_OPENAI_URL", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(util.Home(), ".config"))
	oldProbe, oldSpawn := proxyLiveZProbe, proxySpawn
	oldIdentity, oldKill := proxyIdentity, proxyKill
	oldWrite, oldGone := proxyWrite, proxyGone
	oldWait := proxyWait
	oldSleep := proxySleep
	oldNow := proxyNow
	oldCopilotProbe := copilotProxyLiveProbe
	oldGrokProbe := grokProxyLiveZProbe
	oldServingPID, oldProcessEnv := proxyServingPIDProbe, proxyProcessEnv
	oldFind := proxyFindProcess
	oldChildExited := proxyChildExited
	proxyFindProcess = func(pid int) (*os.Process, error) { return &os.Process{Pid: pid}, nil }
	proxyWait = func(*os.Process) error { return os.ErrProcessDone }
	proxyChildExited = func(*os.Process) (bool, string) { return false, "" }
	t.Cleanup(func() {
		proxyLiveZProbe, proxySpawn = oldProbe, oldSpawn
		grokProxyLiveZProbe = oldGrokProbe
		proxyIdentity, proxyKill = oldIdentity, oldKill
		proxyWrite, proxyGone = oldWrite, oldGone
		proxyWait = oldWait
		proxySleep = oldSleep
		proxyNow = oldNow
		copilotProxyLiveProbe = oldCopilotProbe
		proxyServingPIDProbe, proxyProcessEnv = oldServingPID, oldProcessEnv
		proxyFindProcess = oldFind
		proxyChildExited = oldChildExited
		util.SetHomeOverride("")
		activeBYOKRoutes.Store(nil)
	})
}

func proxyTestBin(t *testing.T) string {
	t.Helper()
	util.SetHomeOverride(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(util.Home(), ".config"))
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("test headroom"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestProxyPortDefaults(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "")
	if got := ProxyPort(); got != 8787 {
		t.Fatalf("ProxyPort = %d, want 8787", got)
	}
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9123")
	if got := ProxyPort(); got != 9123 {
		t.Fatalf("ProxyPort = %d, want 9123", got)
	}
	if got := ProxyURL(); got != "http://127.0.0.1:9123" {
		t.Fatalf("ProxyURL = %q", got)
	}
}

func TestEnsureProxyUpSkipsWhenRoutingDisabled(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	if err := util.SetProxyRoutingEnabled(false); err != nil {
		t.Fatal(err)
	}
	proxySpawn = func(*exec.Cmd) error { t.Fatal("proxy started while routing disabled"); return nil }
	if err := EnsureProxyUp(); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureProxyUpReturnsStartFailure(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return false }
	if err := util.SetProxyRoutingEnabled(true); err != nil {
		t.Fatal(err)
	}
	proxySpawn = func(*exec.Cmd) error { return errors.New("start failed") }
	if err := EnsureProxyUp(); err == nil || !strings.Contains(err.Error(), "start failed") {
		t.Fatalf("EnsureProxyUp error = %v, want start failure", err)
	}
}

func captureHeadroomStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	os.Stdout = old
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out := <-done
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEnsureProxyUpQuietKeepsStdoutClean(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	live := false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: proxyArgs(ProxyPort()), Start: "start"}, nil
	}
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		cmd.Process = &os.Process{Pid: 5371}
		return nil
	}
	proxyWrite = func(string, proxyOwnership) error { return nil }
	util.SetLogStderr(true)
	t.Cleanup(func() { util.SetLogStderr(false) })
	var runErr error
	out := captureHeadroomStdout(t, func() {
		runErr = EnsureProxyUp()
	})
	if runErr != nil {
		t.Fatalf("EnsureProxyUp: %v", runErr)
	}
	if out != "" {
		t.Fatalf("EnsureProxyUp wrote to stdout: %q", out)
	}
}

func TestAcquireProxyStartLockCreatesRuntimeDirectory(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	release, err := acquireProxyStartLock(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := os.Stat(util.HeadroomPathsResolved().Root); err != nil {
		t.Fatalf("runtime directory missing: %v", err)
	}
}

func TestAcquireProxyLifecycleLockLivesOutsidePurgeRoot(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	release, err := AcquireProxyLifecycleLock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if filepath.Dir(proxyLifecycleLock()) == util.HeadroomPathsResolved().Root {
		t.Fatal("lifecycle lock must not live under purge root")
	}
	if _, err := os.Stat(proxyLifecycleLock()); err != nil {
		t.Fatalf("lifecycle lock missing: %v", err)
	}
}

func TestProxyLiveZRejectsNonHeadroomService(t *testing.T) {
	for _, service := range []string{"other-service", "", "headroom"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"service":%q}`, service)
		}))
		port := server.Listener.Addr().(*net.TCPAddr).Port
		t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", fmt.Sprint(port))
		want := service == "headroom-proxy"
		if got := proxyLiveZ(1e9); got != want {
			t.Fatalf("service %q: proxyLiveZ = %v, want %v", service, got, want)
		}
		server.Close()
	}
}

func TestProxyOwnershipRecordIsJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy.pid")
	if err := writeProxyOwnership(path, proxyOwnership{PID: 41, Executable: "/bin/old-headroom", Args: []string{"proxy"}, Start: "start-41"}); err != nil {
		t.Fatal(err)
	}
	want := proxyOwnership{PID: 42, Executable: "/bin/headroom", Args: []string{"proxy", "--port", "8787"}, Start: "start-42"}
	if err := writeProxyOwnership(path, want); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got proxyOwnership
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.PID != want.PID || got.Executable != want.Executable || !equalStrings(got.Args, want.Args) || got.Start != want.Start {
		t.Fatalf("record = %+v, want %+v", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("ownership mode = %o, want 600", mode)
		}
	}
}

func TestProcessIdentityMatchesDirectInvocation(t *testing.T) {
	requireProcessIdentity(t)
	bin := proxyTestBin(t)
	t.Cleanup(func() { util.SetHomeOverride("") })
	args := []string{"proxy", "--port", "8787"}
	identity := processIdentityInfo{Executable: bin, Args: args, Start: "start"}
	if !identity.matches(bin, args) {
		t.Fatal("direct executable invocation did not match")
	}
}

func TestProcessIdentityMatchesPythonConsoleScript(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "headroom")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"proxy", "--port", "8787"}
	identity := processIdentityInfo{Executable: "/usr/bin/python3", Args: append([]string{launcher}, args...), Start: "start"}
	if !identity.matches(launcher, args) {
		t.Fatal("python console-script invocation did not match")
	}
}

func TestProcessIdentityMatchesHeadroomReexec(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	toolDir := filepath.Join(root, "tools", "headroom-ai", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(toolDir, 0o755); err != nil {
		t.Fatal(err)
	}
	interpreter := filepath.Join(toolDir, "python3")
	if err := os.WriteFile(interpreter, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	console := filepath.Join(toolDir, "headroom")
	if err := os.WriteFile(console, []byte("#!"+interpreter+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(binDir, "headroom")
	if err := os.Symlink(console, launcher); err != nil {
		t.Fatal(err)
	}
	args := []string{"proxy", "--port", "8787", "--verbose"}
	identity := processIdentityInfo{
		Executable: interpreter,
		Args:       append([]string{"-m", "headroom.cli"}, args...),
		Start:      "start",
	}
	if !identity.matches(launcher, args) {
		t.Fatal("headroom re-exec invocation did not match")
	}
	otherInterpreter := filepath.Join(t.TempDir(), "python3")
	if err := os.WriteFile(otherInterpreter, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := processIdentityInfo{
		Executable: otherInterpreter,
		Args:       append([]string{"-m", "headroom.cli"}, args...),
		Start:      "start",
	}
	if foreign.matches(launcher, args) {
		t.Fatal("re-exec with an unrelated interpreter was accepted")
	}
	short := processIdentityInfo{
		Executable: interpreter,
		Args:       append([]string{"-m", "headroom.cli"}, args[1:]...),
		Start:      "start",
	}
	if short.matches(launcher, args) {
		t.Fatal("re-exec with different proxy args was accepted")
	}
}

func TestProcessIdentityRejectsWrongConsoleScript(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "headroom")
	wrong := filepath.Join(t.TempDir(), "other")
	for _, path := range []string{launcher, wrong} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"proxy", "--port", "8787"}
	identity := processIdentityInfo{Executable: "/usr/bin/python3", Args: append([]string{wrong}, args...), Start: "start"}
	if identity.matches(launcher, args) {
		t.Fatal("wrong console script was accepted")
	}
}

func TestProcessIdentityRecordRecheckRequiresExactIdentity(t *testing.T) {
	record := proxyOwnership{PID: 42, Executable: "/usr/bin/python3", Args: []string{"headroom", "proxy"}, Start: "start"}
	identity := processIdentityInfo{Executable: record.Executable, Args: append([]string(nil), record.Args...), Start: record.Start}
	if !identity.matchesRecord(record) {
		t.Fatal("exact identity did not match record")
	}
	for name, mutate := range map[string]func(*processIdentityInfo){
		"changed interpreter": func(p *processIdentityInfo) { p.Executable = "/usr/bin/python3.12" },
		"missing argument":    func(p *processIdentityInfo) { p.Args = p.Args[:1] },
		"extra argument":      func(p *processIdentityInfo) { p.Args = append(p.Args, "extra") },
		"reordered arguments": func(p *processIdentityInfo) {
			p.Args[0], p.Args[1] = p.Args[1], p.Args[0]
		},
		"changed argument": func(p *processIdentityInfo) { p.Args[1] = "other" },
		"changed start":    func(p *processIdentityInfo) { p.Start = "recycled-start" },
	} {
		changed := identity
		changed.Args = append([]string(nil), identity.Args...)
		mutate(&changed)
		if changed.matchesRecord(record) {
			t.Errorf("%s matched ownership record", name)
		}
	}
}

func TestRollbackProxyWaitFailureRetainsOwnershipRecord(t *testing.T) {
	isolateProxyOps(t)
	path := filepath.Join(t.TempDir(), "proxy.pid")
	if err := writeProxyOwnership(path, proxyOwnership{PID: 4245, Executable: "/bin/headroom", Args: []string{"proxy"}, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	captured := processIdentityInfo{Executable: "/bin/headroom", Args: []string{"proxy"}, Start: "start"}
	proxyIdentity = func(int) (processIdentityInfo, error) { return captured, nil }
	proxyKill = func(*os.Process) error { return nil }
	proxyWait = func(*os.Process) error { return errors.New("wait failed") }
	now := time.Unix(100, 0)
	proxyNow = func() time.Time { return now }
	proxySleep = func(time.Duration) { now = now.Add(proxyStopTimeout) }

	err := rollbackProxy(&os.Process{Pid: 4245}, path, errors.New("startup failed"))
	if err == nil || !strings.Contains(err.Error(), "wait failed") {
		t.Fatalf("rollbackProxy error = %v", err)
	}
	if _, ok := util.ReadFileSafe(path); !ok {
		t.Fatal("ownership record removed after rollback timeout")
	}
}

func TestRollbackProxyKillFailureSkipsWaitAndRetainsOwnershipRecord(t *testing.T) {
	isolateProxyOps(t)
	path := filepath.Join(t.TempDir(), "proxy.pid")
	if err := writeProxyOwnership(path, proxyOwnership{PID: 4246, Executable: "/bin/headroom", Args: []string{"proxy"}, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	waited := false
	proxyKill = func(*os.Process) error { return errors.New("kill failed") }
	proxyWait = func(*os.Process) error { waited = true; return nil }

	err := rollbackProxy(&os.Process{Pid: 4246}, path, errors.New("startup failed"))
	if err == nil || !strings.Contains(err.Error(), "kill failed") {
		t.Fatalf("rollbackProxy error = %v", err)
	}
	if waited {
		t.Fatal("rollbackProxy waited after kill failure")
	}
	if _, ok := util.ReadFileSafe(path); !ok {
		t.Fatal("ownership record removed after kill failure")
	}
}

func TestRollbackProxyRefusesVerifiedReplacementIdentity(t *testing.T) {
	isolateProxyOps(t)
	proc := &os.Process{Pid: 4247}
	expected := processIdentityInfo{Executable: "/bin/headroom", Args: []string{"proxy"}, Start: "original"}
	identity := processIdentityInfo{Executable: "/bin/replacement", Args: []string{"proxy"}, Start: "replacement"}
	killed := false
	proxyIdentity = func(int) (processIdentityInfo, error) { return identity, nil }
	proxyKill = func(*os.Process) error { killed = true; return nil }

	if err := rollbackProxyWithIdentity(proc, "", &expected, errors.New("identity mismatch")); err == nil {
		t.Fatal("rollbackProxyWithIdentity returned nil")
	}
	if killed {
		t.Fatal("verified replacement process was killed")
	}
}

func TestStopProxyRefusesMismatchedIdentity(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}, nil
	}
	record := proxyOwnership{PID: 4242, Executable: bin, Args: []string{"proxy"}, Start: "old-start"}
	if err := writeProxyOwnership(pidFile, record); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: []string{"proxy"}, Start: "recycled-start"}, nil
	}
	killed := false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	if err := StopProxy(); err == nil {
		t.Fatal("StopProxy unexpectedly accepted recycled identity")
	}
	if killed {
		t.Fatal("StopProxy killed mismatched process")
	}
	if _, ok := util.ReadFileSafe(pidFile); !ok {
		t.Fatal("ownership record removed after identity mismatch")
	}
}

func TestStopProxyRefusesUnavailableIdentity(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	record := proxyOwnership{PID: 4243, Executable: bin, Args: []string{"proxy"}, Start: "start"}
	if err := writeProxyOwnership(pidFile, record); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) { return processIdentityInfo{}, errors.New("unavailable") }
	proxyGone = func(*os.Process) bool { return false }
	killed := false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	if err := StopProxy(); err == nil {
		t.Fatal("StopProxy unexpectedly accepted unavailable identity")
	}
	if killed {
		t.Fatal("StopProxy killed unavailable process")
	}
	if _, ok := util.ReadFileSafe(pidFile); !ok {
		t.Fatal("ownership record removed after unavailable identity")
	}
}

func TestStopProxySelfHealsStaleRecord(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	record := proxyOwnership{PID: 4245, Executable: bin, Args: []string{"proxy"}, Start: "start"}
	if err := writeProxyOwnership(pidFile, record); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) { return processIdentityInfo{}, errors.New("unavailable") }
	proxyGone = func(*os.Process) bool { return true }
	proxyLiveZProbe = func(time.Duration) bool { return false }
	killed := false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	if err := StopProxy(); err != nil {
		t.Fatalf("StopProxy should self-heal stale record: %v", err)
	}
	if killed {
		t.Fatal("StopProxy killed a process that is already gone")
	}
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("stale ownership record was not removed")
	}
}

func TestStopProxyTimeoutRetainsOwnershipRecord(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	record := proxyOwnership{PID: 4244, Executable: bin, Args: []string{"proxy"}, Start: "start"}
	if err := writeProxyOwnership(pidFile, record); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: []string{"proxy"}, Start: "start"}, nil
	}
	proxyKill = func(*os.Process) error { return nil }
	proxyGone = func(*os.Process) bool { return false }
	proxyLiveZProbe = func(time.Duration) bool { return false }
	now := time.Unix(100, 0)
	proxyNow = func() time.Time { return now }
	proxySleep = func(time.Duration) { now = now.Add(proxyStopTimeout) }
	if err := StopProxy(); err == nil || !strings.Contains(err.Error(), "did not stop") {
		t.Fatalf("StopProxy error = %v", err)
	}
	if _, ok := util.ReadFileSafe(pidFile); !ok {
		t.Fatal("ownership record removed after stop timeout")
	}
}

func TestStartProxyRecordWriteFailureRollsBack(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error { cmd.Process = &os.Process{Pid: 5252}; return nil }
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}, nil
	}
	proxyWrite = func(string, proxyOwnership) error { return errors.New("disk full") }
	proxyGone = func(*os.Process) bool { return true }
	kills, waits := 0, 0
	proxyKill = func(*os.Process) error { kills++; return nil }
	proxyWait = func(*os.Process) error { waits++; return nil }
	proxySleep = func(time.Duration) {}
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "ownership record") {
		t.Fatalf("StartProxy error = %v", err)
	}
	if kills != 1 {
		t.Fatalf("rollback kills = %d, want 1", kills)
	}
	if waits != 1 {
		t.Fatalf("rollback waits = %d, want 1", waits)
	}
	pidFile, _ := proxyFiles()
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("ownership record remains after rollback")
	}
}

func TestPersistProxyRuntimeProviderClearing(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9123")
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "https://api.example.test")
	t.Setenv("TOKLESS_PROXY_PROVIDER", "")

	if err := persistProxyRuntime(9123); err != nil {
		t.Fatal(err)
	}
	st, ok := util.ReadProxyRuntime()
	if !ok || st.Port != 9123 || st.Provider != "" {
		t.Fatalf("initial persisted runtime = %+v (ok=%v), want port 9123 provider empty", st, ok)
	}

	t.Setenv("TOKLESS_PROXY_PROVIDER", "apibox")
	if err := persistProxyRuntime(9123); err != nil {
		t.Fatal(err)
	}
	st, _ = util.ReadProxyRuntime()
	if st.Provider != "apibox" {
		t.Fatalf("provider not persisted = %+v", st)
	}

	t.Setenv("TOKLESS_PROXY_PROVIDER", "")
	if err := persistProxyRuntime(9123); err != nil {
		t.Fatal(err)
	}
	st, _ = util.ReadProxyRuntime()
	if st.Provider != "" {
		t.Fatalf("explicitly cleared provider must not persist, got %+v", st)
	}
}

func TestPersistProxyRuntimeTargetClearing(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	unsetEnvForTest(t, "CLOUDCODE_TARGET_API_URL")
	t.Setenv("TOKLESS_HEADROOM_GEMINI_URL", "https://gemini.example.test")
	t.Setenv("TOKLESS_HEADROOM_CLOUDCODE_URL", "https://cloudcode.example.test")
	if err := persistProxyRuntime(8787); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_HEADROOM_GEMINI_URL", "")
	t.Setenv("TOKLESS_HEADROOM_CLOUDCODE_URL", "")
	gemini, cloudcode := ProxyUpstreamGeminiURLs()
	if gemini != "" || cloudcode != "" {
		t.Fatalf("explicitly cleared upstream targets = %q, %q", gemini, cloudcode)
	}
	args := strings.Join(proxyArgs(8787), " ")
	if strings.Contains(args, "--gemini-api-url") {
		t.Fatalf("cleared Gemini target remained in args: %s", args)
	}
	if !strings.Contains(args, "--cloudcode-api-url "+defaultCloudCodeTargetURL) {
		t.Fatalf("cleared Cloud Code target must fall back to the default: %s", args)
	}
}

func TestProxyUpstreamURLsUsePersistedValuesOnlyWhenEnvUnset(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	os.Unsetenv("TOKLESS_HEADROOM_ANTHROPIC_URL")
	os.Unsetenv("TOKLESS_HEADROOM_OPENAI_URL")
	os.Unsetenv("TOKLESS_HEADROOM_GEMINI_URL")
	os.Unsetenv("TOKLESS_HEADROOM_CLOUDCODE_URL")
	if err := util.SaveHeadroomProxyRuntime(util.ProxyRuntime{
		Port:         8787,
		AnthropicURL: "https://old.anthropic.example",
		OpenAIURL:    "https://old.openai.example",
		GeminiURL:    "https://old.gemini.example",
		CloudCodeURL: "https://old.cloudcode.example",
	}); err != nil {
		t.Fatal(err)
	}
	a, o := ProxyUpstreamURLs()
	if a != "https://old.anthropic.example" || o != "https://old.openai.example" {
		t.Fatalf("unset env upstreams = %q, %q; want old values", a, o)
	}
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "")
	t.Setenv("TOKLESS_HEADROOM_OPENAI_URL", "https://new.openai.example")
	a, o = ProxyUpstreamURLs()
	if a != "https://api.anthropic.com" || o != "https://new.openai.example" {
		t.Fatalf("explicit env upstreams = %q, %q; want defaults/new value", a, o)
	}
}

func TestAcquireProxyStartLockSerializes(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	release, err := acquireProxyStartLock(time.Now)
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}
	got := make(chan error, 1)
	go func() {
		r2, err := acquireProxyStartLock(time.Now)
		if err == nil {
			r2()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("second acquire completed while lock held: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	release()
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("acquire after release failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second acquire never completed after release")
	}
}

func TestAcquireProxyStartLockStealsStale(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	now := time.Unix(300, 0)
	lock := proxyStartLock()
	if err := os.WriteFile(lock, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lock, time.Unix(100, 0), time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	release, err := acquireProxyStartLock(func() time.Time { return now })
	if err != nil {
		t.Fatalf("stale lock not stolen: %v", err)
	}
	release()
	if util.Exists(lock) {
		t.Fatal("lock file left behind after release")
	}
}

func TestAcquireProxyStartLockStealsDeadHolder(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	proxyGone = func(*os.Process) bool { return true }
	now := time.Unix(300, 0)
	clock := func() time.Time { now = now.Add(time.Second); return now }
	lock := proxyStartLock()
	if err := os.WriteFile(lock, []byte("424242-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := acquireProxyStartLock(clock)
	if err != nil {
		t.Fatalf("lock held by dead process not stolen: %v", err)
	}
	release()
	if util.Exists(lock) {
		t.Fatal("lock file left behind after release")
	}
}

func TestStartProxyReadinessTimeoutRollsBack(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 5253}
		return nil
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{
			Executable: bin,
			Args:       proxyArgs(8787),
			Start:      "start",
		}, nil
	}
	killed, waited := false, false
	proxyKill = func(*os.Process) error {
		killed = true
		return nil
	}
	proxyWait = func(*os.Process) error { waited = true; return nil }
	proxyGone = func(*os.Process) bool { return killed }
	now := time.Unix(100, 0)
	proxyNow = func() time.Time { return now }
	proxySleep = func(time.Duration) { now = now.Add(headroomProxyReadyTimeout) }

	err := StartProxy()
	if err == nil || !strings.Contains(err.Error(), "did not become ready") {
		t.Fatalf("StartProxy error = %v", err)
	}
	if !killed {
		t.Fatal("readiness timeout did not kill child")
	}
	if !waited {
		t.Fatal("readiness timeout did not wait for child")
	}
	pidFile, _ := proxyFiles()
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("ownership record remains after readiness timeout rollback")
	}
}

func TestStartProxyIdentityFailureRollsBackDirectChild(t *testing.T) {
	tests := []struct {
		name     string
		identity func(string) processIdentityInfo
		wantErr  string
	}{
		{name: "lookup error", identity: func(string) processIdentityInfo { return processIdentityInfo{} }, wantErr: "identity lookup failed"},
		{name: "mismatch", identity: func(bin string) processIdentityInfo {
			return processIdentityInfo{Executable: bin, Args: []string{"proxy", "wrong"}, Start: "start"}
		}, wantErr: "identity could not be verified"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateProxyOps(t)
			bin := proxyTestBin(t)
			proxyLiveZProbe = func(time.Duration) bool { return false }
			proxySpawn = func(cmd *exec.Cmd) error { cmd.Process = &os.Process{Pid: 5255}; return nil }
			identityCalls := 0
			proxyIdentity = func(int) (processIdentityInfo, error) {
				identityCalls++
				if tt.name == "lookup error" {
					return processIdentityInfo{}, errors.New(tt.wantErr)
				}
				return tt.identity(bin), nil
			}
			killed, waited := false, false
			proxyKill = func(*os.Process) error { killed = true; return nil }
			proxyWait = func(*os.Process) error { waited = true; return nil }
			now := time.Unix(100, 0)
			proxyNow = func() time.Time { return now }
			proxySleep = func(time.Duration) { now = now.Add(proxyIdentityTimeout) }

			err := StartProxy()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("StartProxy error = %v", err)
			}
			if tt.name == "lookup error" && (!killed || !waited) {
				t.Fatalf("unverified direct child cleanup kill=%v wait=%v", killed, waited)
			}
			if tt.name == "mismatch" && (killed || waited) {
				t.Fatalf("rollback kill=%v wait=%v, must not touch mismatched process", killed, waited)
			}
			if identityCalls != 1 {
				t.Fatalf("proxyIdentity calls = %d, want 1", identityCalls)
			}
			pidFile, _ := proxyFiles()
			if _, ok := util.ReadFileSafe(pidFile); ok {
				t.Fatal("ownership record remains after identity rollback")
			}
		})
	}
}

func TestStartProxyReadinessRollbackIgnoresChangedIdentity(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 5254}
		return nil
	}
	args := proxyArgs(8787)
	launchIdentity := processIdentityInfo{Executable: bin, Args: args, Start: "start"}
	identityCalls := 0
	proxyIdentity = func(int) (processIdentityInfo, error) {
		identityCalls++
		return launchIdentity, nil
	}
	proxyWrite = func(path string, record proxyOwnership) error {
		return writeProxyOwnership(path, record)
	}
	killed, waited := false, false
	proxyKill = func(*os.Process) error {
		killed = true
		return nil
	}
	proxyWait = func(*os.Process) error { waited = true; return nil }
	now := time.Unix(100, 0)
	proxyNow = func() time.Time { return now }
	proxySleep = func(time.Duration) { now = now.Add(headroomProxyReadyTimeout) }

	err := StartProxy()
	if err == nil || !strings.Contains(err.Error(), "did not become ready") {
		t.Fatalf("StartProxy error = %v", err)
	}
	if !killed {
		t.Fatal("readiness timeout did not kill child")
	}
	if !waited {
		t.Fatal("changed-identity readiness timeout did not wait for child")
	}
	pidFile, _ := proxyFiles()
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("ownership record remains after rollback")
	}
	if identityCalls != 3 {
		t.Fatalf("proxyIdentity calls = %d, want 3 (launch, readiness, rollback identity checks)", identityCalls)
	}
}

func TestStartProxyReusesHeadroomProbe(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}, nil
	}
	if err := writeProxySupervisedState(os.Getpid(), bin, proxyArgs(8787), nil, "start"); err != nil {
		t.Fatal(err)
	}
	spawned, wrote := false, false
	proxySpawn = func(*exec.Cmd) error { spawned = true; return nil }
	proxyWrite = func(string, proxyOwnership) error { wrote = true; return nil }
	if err := StartProxy(); err != nil {
		t.Fatal(err)
	}
	if spawned || wrote {
		t.Fatalf("reused proxy spawned=%v wrote=%v", spawned, wrote)
	}
}

func TestStartProxyRefusesStaleArgsDaemon(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	oldArgs := []string{"proxy", "--port", "8787"}
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5355, Executable: bin, Args: oldArgs, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	live := true
	killed, spawned, wrote := false, false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case 5355:
			return processIdentityInfo{Executable: bin, Args: oldArgs, Start: "start"}, nil
		case 5356:
			return processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyKill = func(*os.Process) error { live = false; killed = true; return nil }
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		spawned = true
		cmd.Process = &os.Process{Pid: 5356}
		return nil
	}
	proxyWrite = func(string, proxyOwnership) error { wrote = true; return nil }
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "stale arguments") {
		t.Fatalf("StartProxy error = %v, want stale-arguments refusal", err)
	}
	if killed || spawned || wrote {
		t.Fatalf("stale-args daemon was modified: killed=%v spawned=%v wrote=%v", killed, spawned, wrote)
	}
}

func TestStartProxyAdoptsCompatibleOrphanedProxy(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5370, Executable: bin, Args: proxyArgs(8787), Start: "start"}); err != nil {
		t.Fatal(err)
	}
	servingIdentity := processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 5371, true }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case 5370:
			return processIdentityInfo{}, errors.New("process gone")
		case 5371:
			return servingIdentity, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	allowed := headroomAllowedBaseURLs()
	proxyProcessEnv = func(int) map[string]string {
		return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": allowed}
	}
	spawned, killed := false, false
	proxySpawn = func(*exec.Cmd) error { spawned = true; return nil }
	proxyKill = func(*os.Process) error { killed = true; return nil }
	if err := StartProxy(); err != nil {
		t.Fatalf("StartProxy should adopt compatible orphan: %v", err)
	}
	if spawned || killed {
		t.Fatalf("adoption must not spawn or kill: spawned=%v killed=%v", spawned, killed)
	}
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		t.Fatal("adoption did not rewrite ownership record")
	}
	var record proxyOwnership
	if json.Unmarshal([]byte(raw), &record) != nil || record.PID != 5371 {
		t.Fatalf("ownership record = %+v, want pid 5371", record)
	}
}

func TestStartProxyRefusesAdoptionWhenAllowlistDiffers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5372, Executable: bin, Args: proxyArgs(8787), Start: "start"}); err != nil {
		t.Fatal(err)
	}
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 5373, true }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case 5372:
			return processIdentityInfo{}, errors.New("process gone")
		case 5373:
			return processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyProcessEnv = func(int) map[string]string {
		return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": "http://127.0.0.1:9999"}
	}
	wrote := false
	proxyWrite = func(string, proxyOwnership) error { wrote = true; return nil }
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "without tokless ownership") {
		t.Fatalf("StartProxy error = %v, want ownership refusal", err)
	}
	if wrote {
		t.Fatal("adoption wrote an ownership record for a foreign proxy")
	}
}

func TestStartProxyRefusesAdoptionWhenArgsDiffer(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5374, Executable: bin, Args: proxyArgs(8787), Start: "start"}); err != nil {
		t.Fatal(err)
	}
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 5375, true }
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: []string{"proxy", "--port", "8787"}, Start: "start"}, nil
	}
	allowed := headroomAllowedBaseURLs()
	proxyProcessEnv = func(int) map[string]string {
		return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": allowed}
	}
	wrote := false
	proxyWrite = func(string, proxyOwnership) error { wrote = true; return nil }
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "without tokless ownership") {
		t.Fatalf("StartProxy error = %v, want ownership refusal", err)
	}
	if wrote {
		t.Fatal("adoption wrote an ownership record for a mismatched proxy")
	}
}

func TestStartProxyRefusesAdoptionWhenServingPIDUnavailable(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5376, Executable: bin, Args: proxyArgs(8787), Start: "start"}); err != nil {
		t.Fatal(err)
	}
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 0, false }
	wrote := false
	proxyWrite = func(string, proxyOwnership) error { wrote = true; return nil }
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "without tokless ownership") {
		t.Fatalf("StartProxy error = %v, want ownership refusal", err)
	}
	if wrote {
		t.Fatal("adoption wrote an ownership record without a serving PID")
	}
}

func TestStartProxyRefusesOwnedDaemonWhenPortChanges(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9123")
	pidFile, _ := proxyFiles()
	oldArgs := proxyArgs(8787)
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5360, Executable: bin, Args: oldArgs, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	spawned := false
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: oldArgs, Start: "start"}, nil
	}
	proxySpawn = func(*exec.Cmd) error {
		spawned = true
		return nil
	}
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "stale arguments") {
		t.Fatalf("StartProxy error = %v, want stale-arguments refusal", err)
	}
	if spawned {
		t.Fatal("port change spawned a second proxy")
	}
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok || !strings.Contains(raw, `"pid":5360`) {
		t.Fatalf("old ownership record was overwritten: %s", raw)
	}
}

func TestClearProxyStateCanPreserveRuntimeForHandoff(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	state := util.ProxyRuntime{
		Port:         9123,
		AnthropicURL: "https://anthropic.example",
		OpenAIURL:    "https://openai.example",
		GeminiURL:    "https://gemini.example",
		CloudCodeURL: "https://cloudcode.example",
		Provider:     "apibox",
	}
	if err := util.SaveHeadroomProxyRuntime(state); err != nil {
		t.Fatal(err)
	}
	if err := clearProxyStateWithRuntime("", false); err != nil {
		t.Fatal(err)
	}
	got, ok := util.ReadProxyRuntime()
	if !ok || got != state {
		t.Fatalf("handoff runtime = %+v (ok=%v), want %+v", got, ok, state)
	}
	if err := clearProxyStateWithRuntime("", true); err != nil {
		t.Fatal(err)
	}
	if _, ok := util.ReadProxyRuntime(); ok {
		t.Fatal("normal cleanup retained runtime")
	}
}

func TestStopHeadroomProxyRefusesReplacementRecordCleanup(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	original := proxyOwnership{PID: 5361, Executable: bin, Args: proxyArgs(8787), Start: "start"}
	if err := writeProxyOwnership(pidFile, original); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: original.Args, Start: original.Start}, nil
	}
	proxyKill = func(*os.Process) error {
		return writeProxyOwnership(pidFile, proxyOwnership{PID: 5362, Executable: bin, Args: original.Args, Start: "replacement"})
	}
	proxyWait = func(*os.Process) error { return nil }
	proxyGone = func(*os.Process) bool { return true }
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxyNow = func() time.Time { return time.Unix(100, 0) }

	if err := stopHeadroomDaemonWithRuntime(true); err == nil || !strings.Contains(err.Error(), "replacement record") {
		t.Fatalf("stopHeadroomDaemonWithRuntime error = %v", err)
	}
	if raw, ok := util.ReadFileSafe(pidFile); !ok || !strings.Contains(raw, `"pid":5362`) {
		t.Fatal("replacement ownership record was removed")
	}
}

func TestProxyArgsMatchRecorded(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	proxyIdentity = func(int) (processIdentityInfo, error) {
		raw, _ := util.ReadFileSafe(pidFile)
		var record proxyOwnership
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return processIdentityInfo{}, err
		}
		return processIdentityInfo{Executable: record.Executable, Args: record.Args, Start: record.Start}, nil
	}

	if proxyArgsMatchRecorded(8787) {
		t.Fatal("absent record must not claim ownership of hand-started headroom")
	}
	want := proxyArgs(8787)
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5357, Executable: bin, Args: want, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	if !proxyArgsMatchRecorded(8787) {
		t.Fatal("matching record not recognized")
	}
	full := append([]string{bin}, want...)
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5357, Executable: bin, Args: full, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	if !proxyArgsMatchRecorded(8787) {
		t.Fatal("launcher-prefixed ownership args must match bare proxyArgs")
	}
	stale := append(append([]string{}, want[:len(want)-1]...), "bogus")
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5357, Executable: bin, Args: stale, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	if proxyArgsMatchRecorded(8787) {
		t.Fatal("stale args must not match current proxyArgs")
	}
	if err := os.WriteFile(pidFile, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if proxyArgsMatchRecorded(8787) {
		t.Fatal("malformed ownership record must not match current proxyArgs")
	}
	if err := os.WriteFile(pidFile, []byte(`{"pid":5357,"executable":"`+bin+`","args":[],"start_fingerprint":"start"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if proxyArgsMatchRecorded(8787) {
		t.Fatal("empty ownership args must not match current proxyArgs")
	}
}

func TestProxySupervisedStateRequiresMatchingProcess(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	if err := writeProxySupervisedState(5357, bin, proxyArgs(8787), nil, "start"); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{}, errors.New("process gone")
	}
	if proxySupervisedArgsMatch(8787) {
		t.Fatal("stale supervised state must not claim ownership")
	}
}

func TestStopSupervisedDaemonRefusesMismatchedProcess(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	if err := writeProxySupervisedState(5358, bin, proxyArgs(8787), nil, "start"); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: []string{"other"}}, nil
	}
	proxyGone = func(*os.Process) bool { return false }
	killed := false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	if err := stopSupervisedDaemon(); err == nil {
		t.Fatal("stopSupervisedDaemon accepted mismatched process")
	}
	if killed {
		t.Fatal("mismatched supervised process was killed")
	}
}

func TestStopSupervisedDaemonClearsStateAfterStop(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	if err := writeProxySupervisedState(5359, bin, proxyArgs(8787), nil, "start"); err != nil {
		t.Fatal(err)
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: proxyArgs(8787), Start: "start"}, nil
	}
	proxyKill = func(*os.Process) error { return nil }
	proxyGone = func(*os.Process) bool { return true }
	proxyLiveZProbe = func(time.Duration) bool { return false }
	if err := stopSupervisedDaemon(); err != nil {
		t.Fatalf("stopSupervisedDaemon = %v", err)
	}
	if _, ok := util.ReadFileSafe(proxySupervisedFile()); ok {
		t.Fatal("supervised state survived successful stop")
	}
}

func TestStartProxyDoesNotReuseNonHeadroomProbe(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return false }
	spawned := false
	proxySpawn = func(cmd *exec.Cmd) error { spawned = true; cmd.Process = &os.Process{Pid: 5353}; return nil }
	proxyIdentity = func(int) (processIdentityInfo, error) { return processIdentityInfo{}, errors.New("not headroom") }
	proxyGone = func(*os.Process) bool { return true }
	proxyKill = func(*os.Process) error { return nil }
	if err := StartProxy(); err == nil {
		t.Fatal("StartProxy reused non-headroom probe")
	}
	if !spawned {
		t.Fatal("StartProxy did not attempt spawn after non-headroom probe")
	}
}

func TestStartProxyRefusesLiveUnownedProxy(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	proxyTestBin(t)
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxySpawn = func(*exec.Cmd) error {
		t.Fatal("live unowned proxy must not be replaced")
		return nil
	}
	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "without tokless ownership") {
		t.Fatalf("StartProxy error = %v, want unowned-proxy refusal", err)
	}
}

func TestProxyDaemonEnvSetsResolveTimeout(t *testing.T) {
	t.Setenv("HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S", "")
	got := proxyDaemonEnv()
	found := ""
	for _, value := range got {
		if strings.HasPrefix(value, "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S=") {
			if found != "" {
				t.Fatalf("duplicate resolve timeout: %q and %q", found, value)
			}
			found = value
		}
	}
	if found != "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S="+headroomUpstreamResolveTimeout {
		t.Fatalf("resolve timeout = %q, want %q", found, "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S="+headroomUpstreamResolveTimeout)
	}

	t.Setenv("HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S", "12")
	got = proxyDaemonEnv()
	found = ""
	for _, value := range got {
		if strings.HasPrefix(value, "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S=") {
			if found != "" {
				t.Fatalf("duplicate resolve timeout: %q and %q", found, value)
			}
			found = value
		}
	}
	if found != "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S=12" {
		t.Fatalf("resolve timeout override = %q, want HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S=12", found)
	}
}

func TestProxyPortIgnoresInvalidEnv(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	for _, raw := range []string{"abc", "-1", "0", "70000", " 8a "} {
		t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", raw)
		if got := ProxyPort(); got != 8787 {
			t.Fatalf("ProxyPort(%q) = %d, want 8787", raw, got)
		}
	}
}

func TestProxyOpenAIURL(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9123")
	if got := ProxyOpenAIURL(); got != "http://127.0.0.1:9123/v1" {
		t.Fatalf("ProxyOpenAIURL = %q, want http://127.0.0.1:9123/v1", got)
	}
}

func TestProxyUpstreamURLsDefaultsAndEnv(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "")
	t.Setenv("TOKLESS_HEADROOM_OPENAI_URL", "")
	a, o := ProxyUpstreamURLs()
	if a != defaultAnthropicTargetURL || o != defaultOpenAITargetURL {
		t.Fatalf("defaults = %q, %q", a, o)
	}
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "https://custom.anthropic")
	t.Setenv("TOKLESS_HEADROOM_OPENAI_URL", "https://custom.openai/v1")
	a, o = ProxyUpstreamURLs()
	if a != "https://custom.anthropic" || o != "https://custom.openai/v1" {
		t.Fatalf("overrides = %q, %q", a, o)
	}
}

func TestProxyArgsFromRuntimeIgnoresAmbientEnvironment(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	if err := util.SaveHeadroomProxyRuntime(util.ProxyRuntime{
		Port:         19787,
		AnthropicURL: "https://stored.anthropic",
		OpenAIURL:    "https://stored.openai",
		GeminiURL:    "https://stored.gemini",
		CloudCodeURL: "https://stored.cloudcode",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9123")
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "https://ambient.anthropic")
	args := proxyArgsFromRuntime(proxyPortFromRuntime())
	want := []string{"--port", "19787", "--anthropic-api-url", "https://stored.anthropic", "--openai-api-url", "https://stored.openai", "--gemini-api-url", "https://stored.gemini", "--cloudcode-api-url", "https://stored.cloudcode"}
	for _, value := range want {
		if !proxyArgsContains(args, value) {
			t.Fatalf("runtime args missing %q: %v", value, args)
		}
	}
}

func proxyArgsContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestResolveHeadroomBinPrefersManaged(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("headroom"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveHeadroomBin(); got != bin {
		t.Fatalf("ResolveHeadroomBin = %q, want %q", got, bin)
	}
	_ = os.Remove(bin)
	if got := ResolveHeadroomBin(); got != "" {
		t.Fatalf("ResolveHeadroomBin without managed bin = %q, want empty", got)
	}
}

func TestProxyDaemonEnvIncludesAllowedBaseURLs(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	if err := util.SaveBYOKRoutes([]util.BYOKRoute{
		{ID: "opencode:test", Token: "testtoken", Protocol: "openai-chat", Upstream: "https://api.testprovider.com/v1"},
	}); err != nil {
		t.Fatal(err)
	}
	env := proxyDaemonEnv()
	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "HEADROOM_ALLOWED_BASE_URLS=") {
			found = true
			if !strings.Contains(kv, "https://api.testprovider.com") {
				t.Fatalf("HEADROOM_ALLOWED_BASE_URLS missing upstream exact origin: %s", kv)
			}
			if !strings.Contains(kv, "http://127.0.0.1:18787") {
				t.Fatalf("HEADROOM_ALLOWED_BASE_URLS missing byok gateway exact origin: %s", kv)
			}
			parts := strings.Split(strings.TrimPrefix(kv, "HEADROOM_ALLOWED_BASE_URLS="), ",")
			for _, part := range parts {
				if part == "127.0.0.1" || part == "localhost" {
					t.Fatalf("HEADROOM_ALLOWED_BASE_URLS contains over-permissive bare host: %s", part)
				}
				if part == "api.testprovider.com" {
					t.Fatalf("HEADROOM_ALLOWED_BASE_URLS contains bare hostname without scheme: %s", part)
				}
			}
		}
	}
	if !found {
		t.Fatalf("HEADROOM_ALLOWED_BASE_URLS not in proxyDaemonEnv: %v", env)
	}
}

func TestHeadroomUpstreamGuardExactOriginAndSlowDNSBypass(t *testing.T) {
	util.SetHomeOverride(testhome.RealHome()) // headroom is installed in the real home
	python := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai", "bin", "python3")
	util.SetHomeOverride("")
	if _, err := os.Stat(python); err != nil {
		t.Skip("headroom python not found")
	}
	script := `
import os, sys
from concurrent.futures import TimeoutError

os.environ["HEADROOM_ALLOWED_BASE_URLS"] = "http://127.0.0.1:18787,http://localhost:18787,https://api.customprovider.ai"
from headroom.proxy.upstream_guard import is_safe_upstream_url
import headroom.proxy.upstream_guard as guard

# Mock resolver pool so any DNS call raises TimeoutError (simulating 6s timeout)
class SlowResolver:
    def submit(self, *args, **kwargs):
        class Future:
            def result(self, timeout=None):
                raise TimeoutError("DNS resolution timed out")
        return Future()

guard._RESOLVER_POOL = SlowResolver()

# 1. Allowlisted exact origins MUST succeed without hitting resolver
assert is_safe_upstream_url("https://api.customprovider.ai") is True, "exact origin https://api.customprovider.ai must pass"
assert is_safe_upstream_url("https://api.customprovider.ai/api/v1/chat/completions") is True, "subpath must pass"
assert is_safe_upstream_url("http://127.0.0.1:18787") is True, "gateway loopback must pass"

# 2. Insecure or wrong-port variants MUST be rejected
assert is_safe_upstream_url("http://api.customprovider.ai") is False, "insecure http variant must be rejected"
assert is_safe_upstream_url("http://127.0.0.1:22") is False, "arbitrary loopback port must be rejected"
assert is_safe_upstream_url("http://127.0.0.1:80") is False, "arbitrary loopback port 80 must be rejected"

# 3. Unallowlisted host must hit resolver and fail closed when DNS times out
assert is_safe_upstream_url("https://unallowlisted.slowdns.example.com") is False, "unallowlisted slow DNS host must fail closed"

print("PASS: Upstream guard exact origin and slow DNS bypass verified")
`
	cmd := exec.Command(python, "-c", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("python upstream guard test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "PASS: Upstream guard exact origin and slow DNS bypass verified") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}

func TestStartProxyRestartsWhenAllowedBaseURLsChange(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	byokGatewayState.Lock()
	oldListener := byokGatewayState.listener
	byokGatewayState.listener = &net.TCPListener{}
	byokGatewayState.Unlock()
	t.Cleanup(func() {
		byokGatewayState.Lock()
		byokGatewayState.listener = oldListener
		byokGatewayState.Unlock()
	})
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	args := proxyArgs(8787)
	oldAllowed := "http://127.0.0.1:18787,http://localhost:18787,https://old.provider.com"
	if err := writeProxyOwnership(pidFile, proxyOwnership{
		PID:             5370,
		Executable:      bin,
		Args:            args,
		Start:           "start",
		AllowedBaseURLs: oldAllowed,
	}); err != nil {
		t.Fatal(err)
	}
	if err := util.SaveBYOKRoutes([]util.BYOKRoute{
		{ID: "opencode:new", Token: "newtoken", Protocol: "openai-chat", Upstream: "https://new.provider.com/v1"},
	}); err != nil {
		t.Fatal(err)
	}
	live := true
	killed, spawned, wrote := false, false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case os.Getpid(), 5370, 5371:
			return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 5370 {
			killed = true
			live = false
			return nil
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		spawned = true
		cmd.Process = &os.Process{Pid: 5371}
		return nil
	}
	proxyWrite = func(path string, record proxyOwnership) error {
		wrote = true
		if !strings.Contains(record.AllowedBaseURLs, "https://new.provider.com") {
			t.Fatalf("restarted proxy recorded stale allowed urls: %s", record.AllowedBaseURLs)
		}
		return nil
	}
	if err := StartProxy(); err != nil {
		t.Fatalf("StartProxy with updated allowlist failed: %v", err)
	}
	if !killed {
		t.Fatalf("expected old daemon to be killed on allowlist update")
	}
	if !spawned {
		t.Fatalf("expected new daemon to be spawned with updated allowlist")
	}
	if !wrote {
		t.Fatalf("expected new ownership record to be written with updated allowlist")
	}
}

func TestCanonicalAllowlistOriginRejectsInvalidEntries(t *testing.T) {
	cases := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"https://api.customprovider.ai", "https://api.customprovider.ai", false},
		{"https://api.customprovider.ai:443", "https://api.customprovider.ai", false},
		{"HTTPS://API.CustomProvider.AI:443/", "https://api.customprovider.ai", false},
		{"http://127.0.0.1:18787", "http://127.0.0.1:18787", false},
		{"http://localhost:80", "http://localhost", false},
		{"http://localhost:8080", "http://localhost:8080", false},
		{"ws://127.0.0.1:80", "ws://127.0.0.1", false},
		{"ws://127.0.0.1:8080", "ws://127.0.0.1:8080", false},
		{"wss://api.customprovider.ai:443", "wss://api.customprovider.ai", false},
		{"wss://api.customprovider.ai:9443", "wss://api.customprovider.ai:9443", false},
		{"http://[::1]:8080", "http://[::1]:8080", false},
		{"http://[::1]:80", "http://[::1]", false},
		{"https://[2001:db8::1]:443", "https://[2001:db8::1]", false},
		{"https://[2001:db8::1]:8443", "https://[2001:db8::1]:8443", false},
		{"https://user:pass@api.customprovider.ai", "", true},
		{"http://user@127.0.0.1:18787", "", true},
		{"https://api.customprovider.ai?param=1", "", true},
		{"https://api.customprovider.ai#section", "", true},
		{"https://api.customprovider.ai/other/subpath", "", true},
		{"bare-host.com", "", true},
		{"ftp://example.com", "", true},
		{"file:///local/path", "", true},
		{"https://", "", true},
		{"", "", true},
		{"://bad-url", "", true},
		{"https://api.customprovider.ai:", "", true},
		{"https://api.customprovider.ai:0", "", true},
		{"https://api.customprovider.ai:65536", "", true},
		{"https://api.customprovider.ai:invalidport", "", true},
		{"http://[::1%eth0]:8080", "", true},
		{"http://[invalid-ipv6]:8080", "", true},
		{"http://host with spaces:8080", "", true},
	}
	for _, tc := range cases {
		got, err := canonicalAllowlistOrigin(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("canonicalAllowlistOrigin(%q) err = %v, wantErr = %v", tc.input, err, tc.wantErr)
		}
		if got != tc.want {
			t.Errorf("canonicalAllowlistOrigin(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestStartProxyFailsClosedOnCorruptRouteRegistry(t *testing.T) {
	isolateProxyOps(t)
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	routesFile := filepath.Join(util.HeadroomPathsResolved().Root, "byok.routes.json")
	if err := os.MkdirAll(filepath.Dir(routesFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesFile, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := StartProxy()
	if err == nil || !strings.Contains(err.Error(), "failed to parse configured BYOK route registry") {
		t.Fatalf("StartProxy on corrupt routes want fail-closed error, got: %v", err)
	}
}

func TestStartProxyRestartsSupervisedDaemonWhenAllowlistChanges(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	byokGatewayState.Lock()
	oldListener := byokGatewayState.listener
	byokGatewayState.listener = &net.TCPListener{}
	byokGatewayState.Unlock()
	t.Cleanup(func() {
		byokGatewayState.Lock()
		byokGatewayState.listener = oldListener
		byokGatewayState.Unlock()
	})
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	bin := proxyTestBin(t)
	args := proxyArgs(8787)
	oldAllowed := "http://127.0.0.1:18787,http://localhost:18787,https://old.provider.com"

	if err := writeProxySupervisedState(5380, bin, args, nil, "start"); err != nil {
		t.Fatal(err)
	}
	supFile := proxySupervisedFile()
	raw, _ := os.ReadFile(supFile)
	var st proxySupervisedState
	_ = json.Unmarshal(raw, &st)
	st.AllowedBaseURLs = oldAllowed
	b, _ := json.Marshal(st)
	_ = os.WriteFile(supFile, b, 0o600)

	if err := util.SaveBYOKRoutes([]util.BYOKRoute{
		{ID: "opencode:supervised-test", Token: "tok", Protocol: "openai-chat", Upstream: "https://supervised.provider.com/v1"},
	}); err != nil {
		t.Fatal(err)
	}

	live := true
	killed, spawned, wrote := false, false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case os.Getpid(), 5380:
			return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
		case 5381:
			return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 5380 {
			killed = true
			live = false
			return nil
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		spawned = true
		cmd.Process = &os.Process{Pid: 5381}
		return nil
	}
	proxyWrite = func(path string, record proxyOwnership) error {
		wrote = true
		return nil
	}

	if err := StartProxy(); err != nil {
		t.Fatalf("StartProxy with updated allowlist on supervised daemon failed: %v", err)
	}
	if !killed {
		t.Fatalf("expected old supervised daemon to be stopped on allowlist update")
	}
	if !spawned {
		t.Fatalf("expected new daemon to be spawned with updated allowlist")
	}
	if !wrote {
		t.Fatalf("expected new ownership record to be written with updated allowlist")
	}
}

func TestProxyArgsPinDefaultCloudCodeTarget(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL")

	args := proxyArgs(8787)
	if !proxyArgsContains(args, "--cloudcode-api-url") || !proxyArgsContains(args, defaultCloudCodeTargetURL) {
		t.Fatalf("default proxy args do not pin the Cloud Code upstream: %v", args)
	}
	if err := persistProxyRuntime(8787); err != nil {
		t.Fatal(err)
	}
	if st, ok := util.ReadProxyRuntime(); !ok || st.CloudCodeURL != "" {
		t.Fatalf("default Cloud Code target must not be persisted: %+v (ok=%v)", st, ok)
	}

	t.Setenv("TOKLESS_HEADROOM_CLOUDCODE_URL", "https://custom.cloudcode")
	args = proxyArgs(8787)
	if !proxyArgsContains(args, "https://custom.cloudcode") || proxyArgsContains(args, defaultCloudCodeTargetURL) {
		t.Fatalf("explicit Cloud Code target ignored: %v", args)
	}

	t.Setenv("CLOUDCODE_TARGET_API_URL", "https://native.cloudcode")
	args = proxyArgs(8787)
	if !proxyArgsContains(args, "https://custom.cloudcode") || proxyArgsContains(args, "https://native.cloudcode") {
		t.Fatalf("tokless Cloud Code target must beat the headroom-native env: %v", args)
	}

	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL")
	args = proxyArgs(8787)
	if !proxyArgsContains(args, "https://native.cloudcode") {
		t.Fatalf("headroom-native Cloud Code env was not honored: %v", args)
	}
}

func TestProxyArgsUsePersistedCloudCodeTarget(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL")
	if err := util.SaveHeadroomProxyRuntime(util.ProxyRuntime{
		Port:         8787,
		AnthropicURL: "https://stored.anthropic",
		OpenAIURL:    "https://stored.openai",
		CloudCodeURL: "https://stored.cloudcode",
	}); err != nil {
		t.Fatal(err)
	}
	args := proxyArgsFromRuntime(8787)
	if !proxyArgsContains(args, "https://stored.cloudcode") || proxyArgsContains(args, defaultCloudCodeTargetURL) {
		t.Fatalf("persisted Cloud Code target ignored: %v", args)
	}
}

func TestStartProxyRestartsDaemonMissingCloudCodeDefault(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL")
	pidFile, _ := proxyFiles()
	want := proxyArgs(8787)
	if len(want) < 2 || want[len(want)-2] != "--cloudcode-api-url" || want[len(want)-1] != defaultCloudCodeTargetURL {
		t.Fatalf("proxy args do not end with the Cloud Code default: %v", want)
	}
	legacy := want[:len(want)-2]
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 5385, Executable: bin, Args: legacy, Start: "start"}); err != nil {
		t.Fatal(err)
	}
	live := true
	killed, spawned := false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case 5385:
			return processIdentityInfo{Executable: bin, Args: legacy, Start: "start"}, nil
		case 5386:
			return processIdentityInfo{Executable: bin, Args: want, Start: "start"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 5385 {
			killed = true
			live = false
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		spawned = true
		cmd.Process = &os.Process{Pid: 5386}
		return nil
	}
	proxyWrite = func(string, proxyOwnership) error { return nil }
	if err := StartProxy(); err != nil {
		t.Fatalf("StartProxy with a pre-default daemon failed: %v", err)
	}
	if !killed || !spawned {
		t.Fatalf("pre-default daemon was not replaced: killed=%v spawned=%v", killed, spawned)
	}
}

func TestStartProxyRestartsSupervisedDaemonMissingCloudCodeDefault(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL")
	want := proxyArgs(8787)
	legacy := want[:len(want)-2]
	if err := writeProxySupervisedState(5382, bin, legacy, nil, "start"); err != nil {
		t.Fatal(err)
	}
	live := true
	killed, spawned := false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case 5382:
			return processIdentityInfo{Executable: bin, Args: legacy, Start: "start"}, nil
		case 5383:
			return processIdentityInfo{Executable: bin, Args: want, Start: "start"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 5382 {
			killed = true
			live = false
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		spawned = true
		cmd.Process = &os.Process{Pid: 5383}
		return nil
	}
	proxyWrite = func(string, proxyOwnership) error { return nil }
	if err := StartProxy(); err != nil {
		t.Fatalf("StartProxy with a pre-default supervised proxy failed: %v", err)
	}
	if !killed || !spawned {
		t.Fatalf("pre-default supervised proxy was not replaced: killed=%v spawned=%v", killed, spawned)
	}
}

func TestProxyArgsExplicitEmptyMatchesSupervisedRuntime(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	unsetEnvForTest(t, "CLOUDCODE_TARGET_API_URL")
	t.Setenv("TOKLESS_HEADROOM_CLOUDCODE_URL", "")
	spawn := proxyArgs(8787)
	if err := persistProxyRuntime(8787); err != nil {
		t.Fatal(err)
	}
	interactive := proxyArgsFromRuntime(8787)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL") // systemd UnsetEnvironment / launchd / schtasks
	supervised := proxyArgsFromRuntime(8787)
	if !equalStrings(spawn, supervised) || !equalStrings(interactive, supervised) {
		t.Fatalf("explicit-empty Cloud Code diverges:\nspawn=%v\ninteractive=%v\nsupervised=%v", spawn, interactive, supervised)
	}
}

func TestProxyArgsNativeEnvMatchesSupervisedRuntime(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL")
	t.Setenv("CLOUDCODE_TARGET_API_URL", "https://corp.cloudcode")
	spawn := proxyArgs(8787)
	if !proxyArgsContains(spawn, "https://corp.cloudcode") {
		t.Fatalf("headroom-native Cloud Code env was not honored: %v", spawn)
	}
	if err := persistProxyRuntime(8787); err != nil {
		t.Fatal(err)
	}
	interactive := proxyArgsFromRuntime(8787)
	unsetEnvForTest(t, "CLOUDCODE_TARGET_API_URL")
	supervised := proxyArgsFromRuntime(8787)
	if !equalStrings(interactive, supervised) {
		t.Fatalf("native-env Cloud Code diverges:\nspawn=%v\ninteractive=%v\nsupervised=%v", spawn, interactive, supervised)
	}
	if !proxyArgsContains(supervised, "https://corp.cloudcode") {
		t.Fatalf("persisted native Cloud Code target missing from supervised args: %v", supervised)
	}
}

func TestStartProxyRestartsLegacyDaemonWithNativeTarget(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL")
	t.Setenv("CLOUDCODE_TARGET_API_URL", "https://corp.cloudcode")
	pidFile, _ := proxyFiles()
	want := proxyArgs(8787)
	legacy := withoutCloudCodeFlag(want)
	if !proxyArgsContains(want, "https://corp.cloudcode") || proxyArgsContains(legacy, "--cloudcode-api-url") {
		t.Fatalf("test setup argv = %v / %v", want, legacy)
	}
	if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 7001, Executable: bin, Args: legacy, Start: "s"}); err != nil {
		t.Fatal(err)
	}
	live := true
	killed, spawned := false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch pid {
		case 7001:
			return processIdentityInfo{Executable: bin, Args: legacy, Start: "s"}, nil
		case 7002:
			return processIdentityInfo{Executable: bin, Args: want, Start: "s"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 7001 {
			killed, live = true, false
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		spawned, live = true, true
		cmd.Process = &os.Process{Pid: 7002}
		return nil
	}
	proxyWrite = func(string, proxyOwnership) error { return nil }
	if err := StartProxy(); err != nil {
		t.Fatalf("legacy daemon with native env after upgrade: %v", err)
	}
	if !killed || !spawned {
		t.Fatalf("legacy daemon with native target was not replaced: killed=%v spawned=%v", killed, spawned)
	}
}

func TestStartProxyAdoptsLegacyOrphan(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL")
	want := proxyArgs(8787)
	legacy := withoutCloudCodeFlag(want)
	proxyLiveZProbe = func(time.Duration) bool { return true }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 7101, true }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		if pid == 7101 {
			return processIdentityInfo{Executable: bin, Args: legacy, Start: "s"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyProcessEnv = func(int) map[string]string {
		return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": headroomAllowedBaseURLs()}
	}
	proxyWrite = func(string, proxyOwnership) error { return nil }
	if err := StartProxy(); err != nil {
		t.Fatalf("legacy orphan no longer adoptable: %v", err)
	}
}

func TestStartProxyAdoptsThenRestartsLegacyOrphan(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL")
	want := proxyArgs(8787)
	legacy := withoutCloudCodeFlag(want)
	live, killed, spawned := true, false, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 7101, live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch {
		case pid == 7101 && !killed:
			return processIdentityInfo{Executable: bin, Args: legacy, Start: "s"}, nil
		case pid == 7102:
			return processIdentityInfo{Executable: bin, Args: want, Start: "s"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyProcessEnv = func(int) map[string]string {
		return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": headroomAllowedBaseURLs()}
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 7101 {
			killed, live = true, false
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		spawned, live = true, true
		if !equalStrings(cmd.Args[len(cmd.Args)-len(want):], want) {
			t.Fatalf("respawn args = %v", cmd.Args)
		}
		cmd.Process = &os.Process{Pid: 7102}
		return nil
	}
	if err := StartProxy(); err != nil {
		t.Fatal(err)
	}
	if !killed || !spawned {
		t.Fatalf("legacy orphan kept reduced model list: killed=%v spawned=%v", killed, spawned)
	}
}

func TestStartProxyAdoptRestartKeepsRuntime(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	unsetEnvForTest(t, "TOKLESS_HEADROOM_CLOUDCODE_URL", "CLOUDCODE_TARGET_API_URL", "TOKLESS_HEADROOM_ANTHROPIC_URL", "TOKLESS_HEADROOM_OPENAI_URL", "TOKLESS_HEADROOM_GEMINI_URL", "TOKLESS_PROXY_PROVIDER")
	if err := util.SaveHeadroomProxyRuntime(util.ProxyRuntime{Port: 8787, AnthropicURL: "https://a.corp.test", OpenAIURL: "https://o.corp.test", Provider: "p1"}); err != nil {
		t.Fatal(err)
	}
	want := proxyArgs(8787)
	legacy := withoutCloudCodeFlag(want)
	live, killed := true, false
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyServingPIDProbe = func(time.Duration) (int, bool) { return 7101, live }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		switch {
		case pid == 7101 && !killed:
			return processIdentityInfo{Executable: bin, Args: legacy, Start: "s"}, nil
		case pid == 7102:
			return processIdentityInfo{Executable: bin, Args: want, Start: "s"}, nil
		}
		return processIdentityInfo{}, errors.New("unexpected pid")
	}
	proxyProcessEnv = func(int) map[string]string {
		return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": headroomAllowedBaseURLs()}
	}
	proxyKill = func(p *os.Process) error {
		if p.Pid == 7101 {
			killed, live = true, false
		}
		return nil
	}
	proxyGone = func(*os.Process) bool { return true }
	proxySpawn = func(cmd *exec.Cmd) error {
		live = true
		cmd.Process = &os.Process{Pid: 7102}
		return nil
	}
	if err := StartProxy(); err != nil {
		t.Fatal(err)
	}
	st, ok := util.ReadProxyRuntime()
	if !ok || st.AnthropicURL != "https://a.corp.test" || st.OpenAIURL != "https://o.corp.test" || st.Provider != "p1" {
		t.Fatalf("runtime after adopt-restart = %+v (spawned %v)", st, want)
	}
	if !proxyArgsMatchRecorded(8787) {
		t.Fatalf("next StartProxy would refuse: recorded argv no longer matches runtime argv %v", proxyArgsFromRuntime(8787))
	}
}

func unsetEnvForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		old, had := os.LookupEnv(key)
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, old)
				return
			}
			_ = os.Unsetenv(key)
		})
		_ = os.Unsetenv(key)
	}
}

func TestHeadroomMallocEnvForDarwin(t *testing.T) {
	unsetEnvForTest(t, "MallocAggressiveMadvise", "MallocLargeCache", "HEADROOM_MALLOC_TUNING")
	got := headroomMallocEnvFor("darwin")
	want := map[string]string{"MallocAggressiveMadvise": "1", "MallocLargeCache": "0"}
	for _, entry := range got {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("entry %q has no separator", entry)
		}
		if want[key] != value {
			t.Fatalf("entry %q = %q, want %q", key, value, want[key])
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing entries: %#v", want)
	}
	if off := headroomMallocEnvFor("linux"); len(off) != 0 {
		t.Fatalf("headroomMallocEnvFor(linux) = %#v, want empty", off)
	}
	if runtime.GOOS != "darwin" {
		if got := headroomDarwinMallocEnv(); len(got) != 0 {
			t.Fatalf("headroomDarwinMallocEnv() = %#v, want empty off darwin", got)
		}
	}
}

func TestHeadroomMallocEnvForDarwinRespectsOptOut(t *testing.T) {
	unsetEnvForTest(t, "MallocAggressiveMadvise", "MallocLargeCache", "HEADROOM_MALLOC_TUNING")
	for _, value := range []string{"0", "false", "no", "off", "", " 1"} {
		t.Setenv("HEADROOM_MALLOC_TUNING", value)
		if got := headroomMallocEnvFor("darwin"); len(got) != 0 {
			t.Fatalf("headroomMallocEnvFor(darwin) = %#v, want empty for opt-out %q", got, value)
		}
	}
	for _, value := range []string{"1", "true", "yes", "on", "TRUE"} {
		t.Setenv("HEADROOM_MALLOC_TUNING", value)
		if got := headroomMallocEnvFor("darwin"); len(got) != 2 {
			t.Fatalf("headroomMallocEnvFor(darwin) = %#v, want 2 entries for opt-in %q", got, value)
		}
	}
}

func TestHeadroomMallocEnvForDarwinKeepsOperatorValues(t *testing.T) {
	unsetEnvForTest(t, "MallocAggressiveMadvise", "MallocLargeCache", "HEADROOM_MALLOC_TUNING")
	t.Setenv("MallocLargeCache", "1")
	got := headroomMallocEnvFor("darwin")
	found := false
	for _, entry := range got {
		if entry == "MallocLargeCache=0" {
			t.Fatalf("headroomMallocEnvFor(darwin) = %#v, want operator MallocLargeCache kept", got)
		}
		if entry == "MallocAggressiveMadvise=1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("headroomMallocEnvFor(darwin) = %#v, want MallocAggressiveMadvise injected", got)
	}
}

func envHasEntry(env []string, want string) bool {
	for _, entry := range env {
		if entry == want {
			return true
		}
	}
	return false
}

// envHasPathValue compares an env block key case-insensitively, as Windows spells it "Path".
func envHasPathValue(env []string, want string) bool {
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(key, "PATH") && value == want {
			return true
		}
	}
	return false
}

func TestHeadroomChildEnvForDarwinAddsMallocTuning(t *testing.T) {
	unsetEnvForTest(t, "MallocAggressiveMadvise", "MallocLargeCache", "HEADROOM_MALLOC_TUNING")
	env := headroomChildEnvFor("darwin")
	if !envHasEntry(env, "MallocAggressiveMadvise=1") {
		t.Fatalf("headroomChildEnvFor(darwin) = %#v, want MallocAggressiveMadvise=1", env)
	}
	if !envHasEntry(env, "MallocLargeCache=0") {
		t.Fatalf("headroomChildEnvFor(darwin) = %#v, want MallocLargeCache=0", env)
	}
	if !envHasPathValue(env, os.Getenv("PATH")) {
		t.Fatalf("headroomChildEnvFor(darwin) = %#v, want the inherited environment preserved", env)
	}
	off := headroomChildEnvFor("linux")
	if envHasEntry(off, "MallocAggressiveMadvise=1") || envHasEntry(off, "MallocLargeCache=0") {
		t.Fatalf("headroomChildEnvFor(linux) = %#v, want no malloc tuning", off)
	}
}

func TestRollbackProxyWithIdentityToleratesExecShapeChange(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	oldIdentity, oldKill, oldWait := proxyIdentity, proxyKill, proxyWait
	t.Cleanup(func() { proxyIdentity, proxyKill, proxyWait = oldIdentity, oldKill, oldWait })
	killed := false
	proxyKill = func(proc *os.Process) error { killed = true; return nil }
	proxyWait = func(proc *os.Process) error { return nil }
	proc := &os.Process{Pid: 4242}
	pidFile := filepath.Join(t.TempDir(), "proxy.pid")
	expected := processIdentityInfo{
		Executable: "/opt/headroom/bin/headroom",
		Args:       []string{"proxy", "--port", "8787"},
		Start:      "Mon Jan  1 00:00:00 2026",
	}
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{
			Executable: "/opt/headroom/bin/python3",
			Args:       []string{"-m", "headroom.cli", "proxy", "--port", "8787"},
			Start:      expected.Start,
		}, nil
	}
	rollbackProxyWithIdentity(proc, pidFile, &expected, errors.New("boom"))
	if !killed {
		t.Fatal("rollback did not kill the child after the exec shape change")
	}
	killed = false
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: expected.Executable, Args: expected.Args, Start: "Tue Jan  2 00:00:00 2026"}, nil
	}
	rollbackProxyWithIdentity(proc, pidFile, &expected, errors.New("boom"))
	if killed {
		t.Fatal("rollback killed a process with a different start fingerprint")
	}
}

func TestRecordedProxyAllowedBaseURLs(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	if got := recordedProxyAllowedBaseURLs(1); got != "" {
		t.Fatalf("recordedProxyAllowedBaseURLs() = %q, want empty without a record", got)
	}
	pidFile, _ := proxyFiles()
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := proxyWrite(pidFile, proxyOwnership{
		PID:             1,
		Executable:      "/opt/headroom/bin/headroom",
		Args:            []string{"proxy"},
		Start:           "Mon Jan  1 00:00:00 2026",
		AllowedBaseURLs: "http://127.0.0.1:18787",
	}); err != nil {
		t.Fatal(err)
	}
	if got := recordedProxyAllowedBaseURLs(1); got != "http://127.0.0.1:18787" {
		t.Fatalf("recordedProxyAllowedBaseURLs() = %q, want the recorded allowlist", got)
	}
	if got := recordedProxyAllowedBaseURLs(2); got != "" {
		t.Fatalf("recordedProxyAllowedBaseURLs() = %q, want empty for a foreign pid", got)
	}
}

func TestMatchesRecordShapeAcceptsReexecRecord(t *testing.T) {
	dir := t.TempDir()
	launcher := filepath.Join(dir, "bin", "headroom")
	interpreter := filepath.Join(dir, "tools", "headroom-ai", "bin", "python3")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(interpreter), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(interpreter, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcher, []byte("#!"+interpreter+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := proxyOwnership{
		PID:        42,
		Executable: launcher,
		Args:       []string{"proxy", "--port", "8787"},
		Start:      "Mon Jan  1 00:00:00 2026",
	}
	live := processIdentityInfo{
		Executable: interpreter,
		Args:       []string{"-m", "headroom.cli", "proxy", "--port", "8787"},
		Start:      record.Start,
	}
	if live.matchesRecord(record) {
		t.Fatal("re-exec identity matched the strict record")
	}
	if !live.matchesRecordShape(record) {
		t.Fatal("re-exec identity did not match the console-script record shape")
	}
	other := live
	other.Start = "Tue Jan  2 00:00:00 2026"
	if other.matchesRecordShape(record) {
		t.Fatal("re-exec identity with a different start fingerprint matched")
	}
}

func TestAdoptCompatibleProxyRecordsObservedAllowlist(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldServing, oldIdentity, oldEnv := proxyServingPIDProbe, proxyIdentity, proxyProcessEnv
	t.Cleanup(func() {
		proxyServingPIDProbe, proxyIdentity, proxyProcessEnv = oldServing, oldIdentity, oldEnv
	})
	proxyServingPIDProbe = func(timeout time.Duration) (int, bool) { return 4242, true }
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{
			Executable: bin,
			Args:       proxyArgs(ProxyPort()),
			Start:      "Mon Jan  1 00:00:00 2026",
		}, nil
	}
	allowed := headroomAllowedBaseURLs()
	if runtime.GOOS == "linux" {
		proxyProcessEnv = func(pid int) map[string]string {
			return map[string]string{"HEADROOM_ALLOWED_BASE_URLS": allowed}
		}
	}
	if !adoptCompatibleProxy(ProxyPort()) {
		t.Fatal("adoptCompatibleProxy() = false, want true")
	}
	pidFile, _ := proxyFiles()
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		t.Fatal("ownership record missing after adoption")
	}
	var record proxyOwnership
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		t.Fatal(err)
	}
	want := allowed
	if runtime.GOOS != "linux" {
		want = ""
	}
	if record.AllowedBaseURLs != want {
		t.Fatalf("record.AllowedBaseURLs = %q, want %q", record.AllowedBaseURLs, want)
	}
}

func TestStopHeadroomDaemonRefusesUnownedLiveProxy(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	oldProbe := proxyLiveZProbe
	t.Cleanup(func() { proxyLiveZProbe = oldProbe })
	proxyLiveZProbe = func(timeout time.Duration) bool { return true }
	if err := stopHeadroomDaemon(); err == nil {
		t.Fatal("stopHeadroomDaemon() = nil, want an error while an unowned proxy is live")
	}
	proxyLiveZProbe = func(timeout time.Duration) bool { return false }
	if err := stopHeadroomDaemon(); err != nil {
		t.Fatalf("stopHeadroomDaemon() = %v, want nil when no proxy is live", err)
	}
}

func TestStopHeadroomDaemonRefusesStaleRecordWithLiveListener(t *testing.T) {
	isolateProxyOps(t)
	util.SetHomeOverride(t.TempDir())
	pidFile, _ := proxyFiles()
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := proxyWrite(pidFile, proxyOwnership{
		PID:        987654,
		Executable: "/opt/headroom/bin/headroom",
		Args:       []string{"proxy"},
		Start:      "Mon Jan  1 00:00:00 2026",
	}); err != nil {
		t.Fatal(err)
	}
	oldIdentity, oldGone, oldProbe := proxyIdentity, proxyGone, proxyLiveZProbe
	t.Cleanup(func() { proxyIdentity, proxyGone, proxyLiveZProbe = oldIdentity, oldGone, oldProbe })
	proxyIdentity = func(pid int) (processIdentityInfo, error) {
		return processIdentityInfo{}, errors.New("no such process")
	}
	proxyGone = func(*os.Process) bool { return true }
	proxyLiveZProbe = func(time.Duration) bool { return true }
	if err := stopHeadroomDaemon(); err == nil {
		t.Fatal("stopHeadroomDaemon() = nil, want an error while an unowned listener is live")
	}
	if _, err := os.Stat(pidFile); err != nil {
		t.Fatalf("ownership record removed while a listener is live: %v", err)
	}
}

func TestProxyHealthy(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	pidFile, _ := proxyFiles()
	args := proxyArgsFromRuntime(proxyPortFromRuntime())
	write := func(allowed string) {
		t.Helper()
		if err := writeProxyOwnership(pidFile, proxyOwnership{PID: 42, Executable: bin, Args: args, Start: "s1", AllowedBaseURLs: allowed}); err != nil {
			t.Fatal(err)
		}
	}
	live := true
	proxyLiveZProbe = func(time.Duration) bool { return live }
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: args, Start: "s1"}, nil
	}

	write(headroomAllowedBaseURLs())
	if !proxyHealthy(false) {
		t.Fatal("owned daemon with matching allowlist must be healthy")
	}
	if proxyHealthy(true) {
		t.Fatal("daemon without supervised record must not count as supervised")
	}
	if err := writeProxySupervisedState(42, bin, args, nil, "s1"); err != nil {
		t.Fatal(err)
	}
	if !proxyHealthy(true) {
		t.Fatal("supervised child must be healthy")
	}
	write("http://stale.example")
	if proxyHealthy(false) {
		t.Fatal("allowlist mismatch must not be healthy")
	}
	write(headroomAllowedBaseURLs())
	live = false
	if proxyHealthy(false) {
		t.Fatal("dead proxy must not be healthy")
	}
}
