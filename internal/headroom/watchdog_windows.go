//go:build windows

package headroom

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func proxyStopRequestFile() string {
	return filepath.Join(util.HeadroomPathsResolved().Root, "proxy.stop.request")
}

func requestProxyStop() error {
	if err := util.EnsureDir(util.HeadroomPathsResolved().Root); err != nil {
		return err
	}
	return util.WriteFileAtomic(proxyStopRequestFile(), "", 0o600)
}
func clearProxyStopRequest() error {
	err := os.Remove(proxyStopRequestFile())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func proxyStopRequested() (bool, error) {
	_, err := os.Stat(proxyStopRequestFile())
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func stopProxySupervisorForPatch() error {
	if !ProxyAutostartConfigured() {
		return nil
	}
	running, err := scheduledTaskRunning()
	if err != nil {
		return err
	}
	if err := requestProxyStop(); err != nil {
		return err
	}
	return endRunningProxyAutostartTask(running)
}

func stopByokGatewaySupervisor() error { return nil }

func RunProxyWatchdog() error {
	if !util.ProxyRoutingEnabled() {
		return nil
	}
	bin := ResolveHeadroomBin()
	if bin == "" {
		return fmt.Errorf("headroom binary not found")
	}
	requested, err := proxyStopRequested()
	if err != nil {
		return err
	}
	if requested {
		return nil
	}
	shortRuns := 0
	for {
		started := time.Now()
		ran, err := runHeadroomSupervised(bin, proxyArgsFromRuntime(proxyPortFromRuntime()))
		requested, statErr := proxyStopRequested()
		if statErr != nil {
			return statErr
		}
		if requested {
			return nil
		}
		if !ran && err == nil {
			// A live owned proxy is already serving; keep supervising
			// without counting this as a crash or a clean exit.
			time.Sleep(5 * time.Second)
			continue
		}
		var delay time.Duration
		var giveUp bool
		shortRuns, delay, giveUp = watchdogNextDelay(shortRuns, time.Since(started))
		if giveUp {
			if err != nil {
				return fmt.Errorf("headroom watchdog failed after %d attempts: %w", shortRuns, err)
			}
			return fmt.Errorf("headroom watchdog: proxy exited cleanly %d times in a row without staying up", shortRuns)
		}
		time.Sleep(delay)
	}
}

// runHeadroomSupervised reports whether it actually ran the proxy
// child (false when a live owned proxy already serves or stop was
// requested before spawn).
func runHeadroomSupervised(bin string, args []string) (bool, error) {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return false, err
	}
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	requested, err := proxyStopRequested()
	if err != nil {
		return false, err
	}
	if requested {
		release()
		released = true
		return false, nil
	}
	if proxyOwnedProcessLive() && (proxyArgsMatchRecorded(proxyPortFromRuntime()) || proxySupervisedArgsMatch(proxyPortFromRuntime())) {
		release()
		released = true
		return false, nil
	}
	applyCloudCodePatch() // autostart launches never pass through StartProxy
	cmd := exec.Command(bin, args...)
	util.HideWindow(cmd) // autostart watchdog daemon
	cmd.Env = proxyDaemonEnv()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return true, err
	}
	if cmd.Process == nil {
		return true, fmt.Errorf("headroom proxy started without a process")
	}
	identity, err := verifyIdentityWithRetry(cmd.Process.Pid, bin, args)
	if err != nil {
		if identity.Executable != "" {
			return false, err
		}
		return true, errors.Join(err, cleanupSupervisedProcess(cmd.Process, ""))
	}
	pidFile, _ := proxyFiles()
	if err := proxyWrite(pidFile, proxyOwnership{PID: cmd.Process.Pid, Executable: identity.Executable, Args: identity.Args, Start: identity.Start, AllowedBaseURLs: headroomAllowedBaseURLs()}); err != nil {
		return true, errors.Join(err, cleanupSupervisedProcess(cmd.Process, ""))
	}
	if err := writeProxySupervisedState(cmd.Process.Pid, bin, args, nil, identity.Start); err != nil {
		return true, errors.Join(err, cleanupSupervisedProcess(cmd.Process, pidFile))
	}
	requested, err = proxyStopRequested()
	if err != nil {
		return true, errors.Join(err, cleanupSupervisedProcess(cmd.Process, pidFile))
	}
	if requested {
		return true, cleanupSupervisedProcess(cmd.Process, pidFile)
	}
	pidRaw, pidExists := util.ReadFileSafe(pidFile)
	supervisedPath := proxySupervisedFile()
	supervisedRaw, supervisedExists := util.ReadFileSafe(supervisedPath)
	release()
	released = true
	err = cmd.Wait()
	cleanupErr := cleanupSupervisedProcessAfterWait(pidFile, pidRaw, pidExists, supervisedRaw, supervisedExists)
	return true, errors.Join(err, cleanupErr)
}

func cleanupSupervisedProcess(proc *os.Process, pidFile string) error {
	var errs []error
	if proc != nil {
		killErr := proc.Kill()
		if killErr != nil {
			errs = append(errs, killErr)
		}
		if _, waitErr := proc.Wait(); waitErr != nil {
			errs = append(errs, waitErr)
		}
	}
	if pidFile != "" {
		if err := removeSupervisedRecords(pidFile); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func cleanupSupervisedProcessAfterWait(pidFile, pidRaw string, pidExists bool, supervisedRaw string, supervisedExists bool) error {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return err
	}
	defer release()
	if !proxyFileMatches(pidFile, pidRaw, pidExists) || !proxyFileMatches(proxySupervisedFile(), supervisedRaw, supervisedExists) {
		return fmt.Errorf("supervised proxy record changed during watchdog cleanup — refusing to remove replacement record")
	}
	return removeSupervisedRecords(pidFile)
}

func removeSupervisedRecords(pidFile string) error {
	_, pidExists := util.ReadFileSafe(pidFile)
	supervisedPath := proxySupervisedFile()
	_, supervisedExists := util.ReadFileSafe(supervisedPath)
	var errs []error
	if pidExists {
		if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	if supervisedExists {
		if err := os.Remove(supervisedPath); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
