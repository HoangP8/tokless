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

func TestStartProxyChildExitFailsFast(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	args := proxyArgs(8787)
	logLine := "Error: No such option '--anthropic-api-url'."
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 5260}
		_, _ = cmd.Stdout.Write([]byte("Usage: headroom proxy [OPTIONS]\n" + logLine + "\n"))
		return nil
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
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
	proxySleep = func(time.Duration) {
		sleeps++
		now = now.Add(headroomProxyReadyTimeout)
	}

	err := StartProxy()
	if err == nil {
		t.Fatal("StartProxy unexpectedly succeeded")
	}
	for _, want := range []string{"exited during startup", "exit status 2", logLine} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("StartProxy error = %v, want %q", err, want)
		}
	}
	if killed || waited {
		t.Fatalf("early exit must not kill or wait: killed=%v waited=%v", killed, waited)
	}
	if childExitCalls != 1 || sleeps != 0 || !now.Equal(start) {
		t.Fatalf("early exit polled: calls=%d sleeps=%d elapsed=%s", childExitCalls, sleeps, now.Sub(start))
	}
	pidFile, _ := proxyFiles()
	if _, ok := util.ReadFileSafe(pidFile); ok {
		t.Fatal("ownership record remains after child exited during startup")
	}
}

func TestStartProxyChildExitKeepsForeignPidFile(t *testing.T) {
	requireProcessIdentity(t)
	isolateProxyOps(t)
	bin := proxyTestBin(t)
	args := proxyArgs(8787)
	pidFile, _ := proxyFiles()
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 5261}
		return nil
	}
	proxyIdentity = func(int) (processIdentityInfo, error) {
		return processIdentityInfo{Executable: bin, Args: args, Start: "start"}, nil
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

	if err := StartProxy(); err == nil || !strings.Contains(err.Error(), "exited during startup") {
		t.Fatalf("StartProxy error = %v", err)
	}
	if killed || waited {
		t.Fatalf("early exit must not kill or wait: killed=%v waited=%v", killed, waited)
	}
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok || raw != "foreign" {
		t.Fatalf("foreign ownership record = %q (exists=%v), want unchanged", raw, ok)
	}
}

func TestStartProxyIdentityFailureIncludesChildLog(t *testing.T) {
	isolateProxyOps(t)
	proxyTestBin(t)
	logLine := "Error: No such option '--anthropic-api-url'."
	proxyLiveZProbe = func(time.Duration) bool { return false }
	proxySpawn = func(cmd *exec.Cmd) error {
		cmd.Process = &os.Process{Pid: 5262}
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

	err := StartProxy()
	if err == nil || !strings.Contains(err.Error(), logLine) {
		t.Fatalf("StartProxy error = %v, want child log line %q", err, logLine)
	}
}
