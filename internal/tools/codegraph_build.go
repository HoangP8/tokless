package tools

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/util"
)

// Retry window after a failed build; also bounds stale PID reuse.
const codegraphRetryAfter = time.Hour

var (
	errCodegraphBuilding      = errors.New("codegraph is still building the index in the background")
	errCodegraphBackoff       = errors.New("codegraph index build failed recently")
	errCodegraphStatusPending = errors.New("codegraph status check timed out")
)

// CodegraphBuildPending reports whether a build or status check is pending.
func CodegraphBuildPending(err error) bool {
	return errors.Is(err, errCodegraphBuilding) || errors.Is(err, errCodegraphBackoff) || errors.Is(err, errCodegraphStatusPending)
}

// codegraphIndexDir mirrors CodeGraph's index directory with CODEGRAPH_DIR cleared.
func codegraphIndexDir(dir string) string {
	if codegraphWSLWindowsDrive(dir) {
		if info, err := os.Stat(filepath.Join(dir, ".codegraph-wsl")); err == nil && info.IsDir() {
			return ".codegraph-wsl"
		}
		if util.Exists(filepath.Join(dir, ".codegraph", "codegraph.db")) {
			return ".codegraph"
		}
		return ".codegraph-wsl"
	}
	return ".codegraph"
}

func codegraphWSLWindowsDrive(dir string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") == "" && os.Getenv("WSL_INTEROP") == "" {
		raw, err := os.ReadFile("/proc/version")
		if err != nil {
			return false
		}
		version := strings.ToLower(string(raw))
		if !strings.Contains(version, "microsoft") && !strings.Contains(version, "wsl") {
			return false
		}
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	p := strings.ToLower(filepath.ToSlash(filepath.Clean(dir)))
	return len(p) >= 6 && strings.HasPrefix(p, "/mnt/") && p[5] >= 'a' && p[5] <= 'z' && (len(p) == 6 || p[6] == '/')
}

func codegraphIndexExists(dir string) bool {
	return util.Exists(filepath.Join(dir, codegraphIndexDir(dir), "codegraph.db"))
}

func codegraphBuildMarker(dir string) string {
	return filepath.Join(dir, codegraphIndexDir(dir), "tokless-build.pid")
}

func codegraphBuildLog(dir string) string {
	return filepath.Join(dir, codegraphIndexDir(dir), "tokless-build.log")
}

func codegraphBuildPID(dir string) (int, bool) {
	raw, err := util.ReadFileRetry(codegraphBuildMarker(dir))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return pid, err == nil && pid > 0
}

func codegraphProcessAlive(pid int) bool {
	if !agents.ProcessAlive(pid) {
		return false
	}
	if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		s := string(raw)
		if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) && s[i+2] == 'Z' {
			return false
		}
	}
	return true
}

func codegraphBuildAlive(dir string) bool {
	pid, ok := codegraphBuildPID(dir)
	return ok && codegraphProcessAlive(pid)
}

func codegraphBuildActivity(dir string) time.Time {
	indexDir := filepath.Join(dir, codegraphIndexDir(dir))
	latest := time.Time{}
	for _, path := range []string{
		codegraphBuildMarker(dir),
		codegraphBuildLog(dir),
		filepath.Join(indexDir, "codegraph.db"),
		filepath.Join(indexDir, "codegraph.db-wal"),
	} {
		if info, err := os.Stat(path); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

func codegraphBuildRunning(dir string) bool {
	marker := codegraphBuildMarker(dir)
	info, err := os.Stat(marker)
	if err != nil {
		return false
	}
	if !codegraphBuildAlive(dir) {
		raw, _ := util.ReadFileRetry(marker)
		return len(strings.TrimSpace(string(raw))) == 0 && time.Since(info.ModTime()) < 2*time.Second
	}
	return time.Since(codegraphBuildActivity(dir)) <= codegraphRetryAfter
}

func cleanupCodegraphBuild(dir string) {
	_ = util.RemoveLockFile(codegraphBuildMarker(dir))
	_ = os.Remove(codegraphBuildLog(dir))
}

func writeCodegraphBuildPID(f *os.File, pid int) {
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%-10d", pid)), 0)
}

func codegraphBuild(dir, what string, wait bool, args ...string) (bool, error) {
	marker := codegraphBuildMarker(dir)
	if codegraphBuildRunning(dir) {
		return false, errCodegraphBuilding
	}
	if _, err := os.Stat(marker); err == nil {
		if time.Since(codegraphBuildActivity(dir)) < codegraphRetryAfter && !wait {
			return false, errCodegraphBackoff
		}
		_ = util.RemoveLockFile(marker)
	}
	command, commandArgs, ok := resolveCodegraphCommand(args...)
	if !ok {
		return false, fmt.Errorf("codegraph executable not found")
	}
	indexDir := filepath.Dir(marker)
	createdDir := !util.Exists(indexDir)
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		return false, err
	}
	claim, err := util.CreateLockFile(marker)
	if os.IsExist(err) {
		return false, errCodegraphBuilding
	}
	if err != nil {
		return false, err
	}
	writeCodegraphBuildPID(claim, os.Getpid())
	logPath := codegraphBuildLog(dir)
	log, err := os.Create(logPath)
	if err != nil {
		_ = claim.Close()
		_ = util.RemoveLockFile(marker)
		if createdDir {
			_ = os.Remove(indexDir)
		}
		return false, err
	}
	cleanup := func() {
		_ = util.RemoveLockFile(marker)
		_ = os.Remove(logPath)
		if createdDir {
			_ = os.Remove(indexDir)
		}
	}
	cmd := exec.Command(command, commandArgs...)
	cmd.Dir = dir
	env := append(os.Environ(), "CODEGRAPH_DIR=")
	if !wait {
		env = append(env, "CODEGRAPH_PPID_POLL_MS=0")
		util.HideWindow(cmd)
		util.PrepareCommandForTreeKill(cmd)
	}
	cmd.Env = env
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		_ = log.Close()
		_ = claim.Close()
		cleanup()
		return false, fmt.Errorf("codegraph %s failed: %w", what, err)
	}
	_ = log.Close()
	writeCodegraphBuildPID(claim, cmd.Process.Pid)
	_ = claim.Close()

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	if wait {
		waitErr = <-done
	} else {
		select {
		case waitErr = <-done:
		case <-time.After(codegraphIndexTimeout):
			return false, errCodegraphBuilding
		}
	}
	if waitErr != nil {
		now := time.Now()
		_ = os.Chtimes(marker, now, now)
		stderr, _ := os.ReadFile(logPath)
		_ = os.Remove(logPath)
		return false, fmt.Errorf("codegraph %s failed%s", what, codegraphFailure(string(stderr)))
	}
	cleanup()
	return true, nil
}
