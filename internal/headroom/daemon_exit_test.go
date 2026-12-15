package headroom

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func TestStartGrokOAuthProxyChildExitFailsFast(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	t.Setenv("TOKLESS_GROK_PROXY_PORT", "")
	args := grokProxyArgs(util.GrokOAuthProxyPort())
	logLine := "Error: No such option '--anthropic-api-url'."
	grokProxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 4270}
		_, _ = cmd.Stdout.Write([]byte("Usage: headroom proxy [OPTIONS]\n" + logLine + "\n"))
		return nil
	}
	identityCalls := 0
	proxyIdentity = func(int) (processIdentityInfo, error) {
		identityCalls++
		return processIdentityInfo{Executable: bin, Args: append([]string(nil), args...), Start: "start"}, nil
	}
	childExitCalls := 0
	proxyChildExited = func(*os.Process) (bool, string) {
		childExitCalls++
		return true, "exit status 2"
	}
	killed, waited := false, false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	proxyWait = func(*os.Process) error { waited = true; return nil }
	start := time.Unix(100, 0)
	now := start
	sleeps := 0
	proxyNow = func() time.Time { return now }
	proxySleep = func(d time.Duration) {
		sleeps++
		now = now.Add(d)
	}

	err := StartGrokOAuthProxy()
	if err == nil {
		t.Fatal("StartGrokOAuthProxy unexpectedly succeeded")
	}
	for _, want := range []string{"grok proxy exited during startup", "exit status 2", logLine} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("StartGrokOAuthProxy error = %v, want %q", err, want)
		}
	}
	if killed || waited {
		t.Fatalf("early exit must not kill or wait: killed=%v waited=%v", killed, waited)
	}
	if childExitCalls != 1 || sleeps != 0 || !now.Equal(start) {
		t.Fatalf("early exit polled: calls=%d sleeps=%d elapsed=%s", childExitCalls, sleeps, now.Sub(start))
	}
	if identityCalls != 1 {
		t.Fatalf("proxyIdentity calls = %d, want 1 (startup verification only)", identityCalls)
	}
	pidFile, _ := grokProxyFiles()
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("ownership record remains after grok child exited during startup")
	}
}

func TestStartCopilotProxyChildExitFailsFast(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	t.Setenv("TOKLESS_COPILOT_PROXY_PORT", "")
	args := copilotProxyArgs()
	logLine := "Error: No such option '--anthropic-api-url'."
	copilotProxyLiveProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 4271}
		_, _ = cmd.Stdout.Write([]byte("Usage: headroom wrap vscode [OPTIONS]\n" + logLine + "\n"))
		return nil
	}
	identityCalls := 0
	proxyIdentity = func(int) (processIdentityInfo, error) {
		identityCalls++
		return processIdentityInfo{Executable: bin, Args: append([]string(nil), args...), Start: "start"}, nil
	}
	childExitCalls := 0
	proxyChildExited = func(*os.Process) (bool, string) {
		childExitCalls++
		return true, "exit status 2"
	}
	killed, waited := false, false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	proxyWait = func(*os.Process) error { waited = true; return nil }
	start := time.Unix(100, 0)
	now := start
	sleeps := 0
	proxyNow = func() time.Time { return now }
	proxySleep = func(d time.Duration) {
		sleeps++
		now = now.Add(d)
	}

	err := StartCopilotProxy()
	if err == nil {
		t.Fatal("StartCopilotProxy unexpectedly succeeded")
	}
	for _, want := range []string{"copilot proxy exited during startup", "exit status 2", logLine} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("StartCopilotProxy error = %v, want %q", err, want)
		}
	}
	if killed || waited {
		t.Fatalf("early exit must not kill or wait: killed=%v waited=%v", killed, waited)
	}
	if childExitCalls != 1 || sleeps != 0 || !now.Equal(start) {
		t.Fatalf("early exit polled: calls=%d sleeps=%d elapsed=%s", childExitCalls, sleeps, now.Sub(start))
	}
	if identityCalls != 1 {
		t.Fatalf("proxyIdentity calls = %d, want 1 (startup verification only)", identityCalls)
	}
	pidFile, _ := copilotProxyFiles()
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("ownership record remains after copilot child exited during startup")
	}
}

type daemonExitCase struct {
	name  string
	start func() error
	files func() (string, string)
}

func daemonExitCases(t *testing.T) []daemonExitCase {
	t.Setenv("TOKLESS_GROK_PROXY_PORT", "")
	t.Setenv("TOKLESS_COPILOT_PROXY_PORT", "")
	return []daemonExitCase{
		{"grok proxy", StartGrokOAuthProxy, grokProxyFiles},
		{"copilot proxy", StartCopilotProxy, copilotProxyFiles},
	}
}

// On macOS and Windows the identity probe is slow, so the child often exits
// between the exit check and the identity check.
func TestStartDaemonChildExitDuringIdentityCheck(t *testing.T) {
	for _, tc := range daemonExitCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			isolateProxyOps(t)
			bin := proxyTestBin(t)
			logLine := "Error: No such option '--anthropic-api-url'."
			grokProxyLiveZProbe = func(time.Duration) bool { return false }
			copilotProxyLiveProbe = func(time.Duration) bool { return false }
			var args []string
			proxySpawn = func(cmd *exec.Cmd) error {
				args = append([]string(nil), cmd.Args[1:]...)
				cmd.Process = &os.Process{Pid: 4273}
				_, _ = cmd.Stdout.Write([]byte(logLine + "\n"))
				return nil
			}
			identityCalls := 0
			proxyIdentity = func(int) (processIdentityInfo, error) {
				identityCalls++
				if identityCalls > 1 {
					return processIdentityInfo{}, errors.New("process gone")
				}
				return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
			}
			exitCalls := 0
			proxyChildExited = func(*os.Process) (bool, string) {
				exitCalls++
				return exitCalls > 1, "exit status 2"
			}
			proxyKill = func(*os.Process) error { return nil }
			proxyWait = func(*os.Process) error { return nil }

			err := tc.start()
			if err == nil || !strings.Contains(err.Error(), tc.name+" exited during startup") || !strings.Contains(err.Error(), logLine) {
				t.Fatalf("error = %v, want exit with log line", err)
			}
			pidFile, _ := tc.files()
			if _, ok := util.ReadFileSafe(pidFile); ok {
				t.Fatal("ownership record remains after child exited during startup")
			}
		})
	}
}

func TestStartDaemonIdentityFailureIncludesChildLog(t *testing.T) {
	for _, tc := range daemonExitCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			isolateProxyOps(t)
			proxyTestBin(t)
			logLine := "Error: No such option '--anthropic-api-url'."
			grokProxyLiveZProbe = func(time.Duration) bool { return false }
			copilotProxyLiveProbe = func(time.Duration) bool { return false }
			proxySpawn = func(cmd *exec.Cmd) error {
				cmd.Process = &os.Process{Pid: 4274}
				_, _ = cmd.Stdout.Write([]byte(logLine + "\n"))
				return nil
			}
			proxyIdentity = func(int) (processIdentityInfo, error) {
				return processIdentityInfo{}, errors.New("identity lookup failed")
			}
			now := time.Unix(100, 0)
			proxyNow = func() time.Time { return now }
			proxySleep = func(time.Duration) { now = now.Add(proxyIdentityTimeout) }
			proxyKill = func(*os.Process) error { return nil }
			proxyWait = func(*os.Process) error { return nil }

			if err := tc.start(); err == nil || !strings.Contains(err.Error(), logLine) {
				t.Fatalf("error = %v, want child log line %q", err, logLine)
			}
		})
	}
}

func TestStartGrokOAuthProxyChildExitKeepsForeignPidFile(t *testing.T) {
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	t.Setenv("TOKLESS_GROK_PROXY_PORT", "")
	args := grokProxyArgs(util.GrokOAuthProxyPort())
	pidFile, _ := grokProxyFiles()
	grokProxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 4272}
		return nil
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: append([]string(nil), args...), Start: "start"}, nil
	}
	proxyChildExited = func(*os.Process) (bool, string) {
		if err := os.WriteFile(pidFile, []byte("foreign"), 0o600); err != nil {
			t.Fatal(err)
		}
		return true, "exit status 2"
	}
	killed, waited := false, false
	proxyKill = func(*os.Process) error { killed = true; return nil }
	proxyWait = func(*os.Process) error { waited = true; return nil }

	if err := StartGrokOAuthProxy(); err == nil || !strings.Contains(err.Error(), "grok proxy exited during startup") {
		t.Fatalf("StartGrokOAuthProxy error = %v", err)
	}
	if killed || waited {
		t.Fatalf("early exit must not kill or wait: killed=%v waited=%v", killed, waited)
	}
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok || raw != "foreign" {
		t.Fatalf("foreign ownership record = %q (exists=%v), want unchanged", raw, ok)
	}
}
