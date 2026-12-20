package headroom

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func grokProxyFiles() (pidFile, logFile string) {
	root := util.HeadroomPathsResolved().Root
	return filepath.Join(root, "grok-proxy.pid"), filepath.Join(root, "grok-proxy.log")
}

func grokProxyArgs(port int) []string {
	return []string{
		"proxy",
		"--port", strconv.Itoa(port),
		"--no-cache",
		"--protect-tool-results", "Bash",
		"--anthropic-api-url", "https://api.anthropic.com",
		"--openai-api-url", "https://cli-chat-proxy.grok.com",
	}
}

func grokProxyLiveZ(timeout time.Duration) bool {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/livez", util.GrokOAuthProxyPort()))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var live struct {
		Service string `json:"service"`
	}
	return json.NewDecoder(resp.Body).Decode(&live) == nil && live.Service == "headroom-proxy"
}

var grokProxyLiveZProbe = grokProxyLiveZ

func GrokOAuthProxyRunning() bool { return grokProxyLiveZProbe(proxyProbeTimeout) }

func GrokOAuthProxyOwned() bool { return GrokOAuthProxyRunning() && grokOwnershipValid() }

func grokOwnershipValid() bool {
	pidFile, _ := grokProxyFiles()
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		return false
	}
	var record proxyOwnership
	if err := json.Unmarshal([]byte(raw), &record); err != nil || record.PID <= 0 || record.Executable == "" || len(record.Args) == 0 || record.Start == "" {
		return false
	}
	identity, err := proxyIdentity(record.PID)
	return err == nil && identity.matchesRecordShape(record)
}

func grokRollback(proc *os.Process, pidFile string, cause error) error {
	return grokRollbackWithIdentity(proc, pidFile, nil, cause)
}

func grokRollbackWithIdentity(proc *os.Process, pidFile string, expected *processIdentityInfo, cause error) error {
	recordRaw, recordExists := util.ReadFileSafe(pidFile)
	if expected != nil && expected.Executable != "" {
		current, err := proxyIdentity(proc.Pid)
		if err != nil || current.Start != expected.Start {
			return cause
		}
	}
	if err := proxyKill(proc); err != nil {
		return fmt.Errorf("%w; grok rollback kill for pid %d: %v", cause, proc.Pid, err)
	}
	if err := proxyWait(proc); err != nil && !errors.Is(err, os.ErrProcessDone) {
		util.L.Sub("grok rollback wait: " + err.Error())
	}
	deadline := proxyNow().Add(proxyStopTimeout)
	for proxyNow().Before(deadline) {
		if proxyGone(proc) && !grokProxyLiveZProbe(proxyProbeTimeout) {
			if recordExists {
				current, ok := util.ReadFileSafe(pidFile)
				if !ok || current != recordRaw {
					return fmt.Errorf("%w; grok proxy ownership record changed during rollback — refusing to remove replacement record", cause)
				}
				if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
					return fmt.Errorf("%w; grok rollback record removal: %v", cause, err)
				}
			}
			return cause
		}
		proxySleep(proxyPollInterval)
	}
	return fmt.Errorf("%w; grok rollback did not stop pid %d", cause, proc.Pid)
}

func StartGrokOAuthProxy() error {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return fmt.Errorf("grok proxy start: %w", err)
	}
	defer release()
	if GrokOAuthProxyRunning() {
		if !grokOwnershipValid() {
			return fmt.Errorf("port %d held by an unverified process — refusing to attach grok proxy", util.GrokOAuthProxyPort())
		}
		return nil
	}
	bin := ResolveHeadroomBin()
	if bin == "" {
		return fmt.Errorf("headroom binary not found — install headroom first")
	}
	port := util.GrokOAuthProxyPort()
	args := grokProxyArgs(port)
	pidFile, logFile := grokProxyFiles()
	if err := util.EnsureDir(filepath.Dir(logFile)); err != nil {
		return err
	}
	log, err := openDaemonLog(logFile)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(bin, args...)
	util.HideWindow(cmd) // daemon, output to log file
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Env = proxyDaemonEnv() // strip target-URL overrides like the main proxy
	if err := proxySpawn(cmd); err != nil {
		return fmt.Errorf("grok proxy failed to start: %w", err)
	}
	identity, err := verifyIdentityWithRetry(cmd.Process.Pid, bin, args)
	if err != nil {
		if identity.Executable == "" {
			cause := fmt.Errorf("grok proxy startup identity unavailable; refusing to signal pid %d: %w", cmd.Process.Pid, err)
			if line := lastLogLine(logFile); line != "" {
				cause = fmt.Errorf("%w: %s", cause, line)
			}
			return cleanupUnverifiedChild(cmd.Process, cause)
		}
		return fmt.Errorf("grok proxy startup identity unavailable; refusing to signal pid %d: %w", cmd.Process.Pid, err)
	}
	if err := proxyWrite(pidFile, proxyOwnership{PID: cmd.Process.Pid, Executable: identity.Executable, Args: identity.Args, Start: identity.Start}); err != nil {
		return grokRollbackWithIdentity(cmd.Process, pidFile, &identity, fmt.Errorf("grok proxy ownership record: %w", err))
	}
	pidRaw, pidExists := util.ReadFileSafe(pidFile)
	deadline := proxyNow().Add(headroomProxyReadyTimeout)
	for proxyNow().Before(deadline) {
		if err := startupExitError(cmd.Process, "grok proxy", pidFile, pidRaw, pidExists, logFile); err != nil {
			return err
		}
		current, identityErr := proxyIdentity(cmd.Process.Pid)
		if identityErr != nil || current.Start != identity.Start || !current.matches(bin, args) {
			// The child may have exited after the check above; report that instead.
			if err := startupExitError(cmd.Process, "grok proxy", pidFile, pidRaw, pidExists, logFile); err != nil {
				return err
			}
			return grokRollbackWithIdentity(cmd.Process, pidFile, &identity, fmt.Errorf("grok proxy identity changed during startup"))
		}
		if grokProxyLiveZProbe(proxyProbeTimeout) {
			return nil
		}
		proxySleep(proxyPollInterval)
	}
	return grokRollbackWithIdentity(cmd.Process, pidFile, &identity, fmt.Errorf("grok proxy did not become ready within %s — see %s", headroomProxyReadyTimeout, logFile))
}

// ClearStaleGrokProxyRecord removes an orphaned ownership record only when the
// recorded process is gone and no healthy listener remains.
func ClearStaleGrokProxyRecord() error {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return fmt.Errorf("grok proxy stale cleanup: %w", err)
	}
	defer release()
	pidFile, _ := grokProxyFiles()
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		return nil
	}
	var record proxyOwnership
	if err := json.Unmarshal([]byte(raw), &record); err != nil || record.PID <= 0 || record.Executable == "" || len(record.Args) == 0 || record.Start == "" {
		return fmt.Errorf("invalid grok proxy ownership record %s — refusing to clear", pidFile)
	}
	if _, identityErr := proxyIdentity(record.PID); identityErr == nil {
		return fmt.Errorf("grok proxy pid %d is still identifiable — refusing to clear ownership record", record.PID)
	}
	if !proxyGone(&os.Process{Pid: record.PID}) {
		return fmt.Errorf("grok proxy pid %d is still alive — refusing to clear ownership record", record.PID)
	}
	if grokProxyLiveZProbe(proxyProbeTimeout) {
		return fmt.Errorf("grok proxy pid %d is gone but a healthy listener remains — refusing to clear ownership record", record.PID)
	}
	current, currentOK := util.ReadFileSafe(pidFile)
	if !currentOK || current != raw {
		return fmt.Errorf("grok proxy ownership record changed during stale cleanup — refusing to remove replacement record")
	}
	if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale grok proxy ownership record %s: %w", pidFile, err)
	}
	return nil
}

func StopGrokOAuthProxy() error {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return fmt.Errorf("grok proxy stop: %w", err)
	}
	defer release()
	pidFile, _ := grokProxyFiles()
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		if GrokOAuthProxyRunning() {
			return fmt.Errorf("Grok OAuth proxy listener is running without tokless ownership — refusing to stop")
		}
		return nil
	}
	var record proxyOwnership
	if err := json.Unmarshal([]byte(raw), &record); err != nil || record.PID <= 0 || record.Executable == "" || len(record.Args) == 0 || record.Start == "" {
		return fmt.Errorf("invalid grok proxy ownership record %s — refusing to stop", pidFile)
	}
	identity, err := proxyIdentity(record.PID)
	if err != nil {
		if proxyGone(&os.Process{Pid: record.PID}) {
			if grokProxyLiveZProbe(proxyProbeTimeout) {
				return fmt.Errorf("grok proxy pid %d is gone but a healthy listener remains — refusing to remove ownership record", record.PID)
			}
			current, currentOK := util.ReadFileSafe(pidFile)
			if !currentOK || current != raw {
				return fmt.Errorf("grok proxy ownership record changed during stale cleanup — refusing to remove replacement record")
			}
			return os.Remove(pidFile)
		}
		return fmt.Errorf("grok proxy pid %d identity could not be verified — refusing to stop", record.PID)
	}
	if !identity.matchesRecordShape(record) {
		return fmt.Errorf("grok proxy pid %d identity could not be verified — refusing to stop", record.PID)
	}
	proc, err := proxyFindProcess(record.PID)
	if err != nil {
		return fmt.Errorf("failed to find grok proxy pid %d: %w", record.PID, err)
	}
	if err := proxyKill(proc); err != nil {
		return fmt.Errorf("failed to stop grok proxy pid %d: %w", record.PID, err)
	}
	if waitErr := proxyWait(proc); waitErr != nil && !errors.Is(waitErr, os.ErrProcessDone) {
		util.L.Sub("grok proxy wait: " + waitErr.Error())
	}
	deadline := proxyNow().Add(proxyStopTimeout)
	for proxyNow().Before(deadline) {
		if proxyGone(proc) && !grokProxyLiveZProbe(proxyProbeTimeout) {
			current, currentOK := util.ReadFileSafe(pidFile)
			if !currentOK || current != raw {
				return fmt.Errorf("grok proxy ownership record changed during stop — refusing to remove replacement record")
			}
			return os.Remove(pidFile)
		}
		proxySleep(proxyPollInterval)
	}
	return fmt.Errorf("grok proxy did not stop (pid %d)", record.PID)
}
