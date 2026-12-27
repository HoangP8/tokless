package tools

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/util"
)

// How long a marker counts. A build that left the index unusable is not repeated
// sooner, and a reused PID cannot pass for a running build for longer.
const codegraphRetryAfter = time.Hour

var errCodegraphBuilding = errors.New("codegraph is still building the index in the background")

func codegraphBuildMarker(dir string) string {
	return filepath.Join(dir, ".codegraph", "tokless-build.pid")
}

func codegraphBuildRunning(dir string) bool {
	marker := codegraphBuildMarker(dir)
	info, err := os.Stat(marker)
	if err != nil || time.Since(info.ModTime()) > codegraphRetryAfter {
		return false
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return err == nil && pid > 0 && agents.ProcessAlive(pid)
}

// codegraphBuild starts one build and waits up to codegraphIndexTimeout for it. A
// slower build keeps running: killing it loses its work and the next hook call starts
// over. Each hook call is a new process, so the marker file is what stops a second build.
func codegraphBuild(dir, what string, args ...string) (bool, error) {
	marker := codegraphBuildMarker(dir)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		return false, err
	}
	if info, err := os.Stat(marker); err == nil {
		if time.Since(info.ModTime()) < codegraphRetryAfter {
			return false, fmt.Errorf("codegraph index is not ready and a build started less than an hour ago (marker %s)", marker)
		}
		_ = util.RemoveLockFile(marker)
	}
	claim, err := util.CreateLockFile(marker)
	if os.IsExist(err) {
		return false, errCodegraphBuilding
	}
	if err != nil {
		return false, err
	}
	defer claim.Close()
	logPath := filepath.Join(filepath.Dir(marker), "tokless-build.log")
	log, err := os.Create(logPath)
	if err != nil {
		return false, err
	}
	defer log.Close()

	command, commandArgs, _ := resolveCodegraphCommand(args...)
	cmd := exec.Command(command, commandArgs...)
	cmd.Dir = dir
	// CodeGraph aborts a build when its parent exits unless that watch is off.
	cmd.Env = append(os.Environ(), "CODEGRAPH_DIR=", "CODEGRAPH_PPID_POLL_MS=0")
	// A file, not a pipe: nothing waits on this process's output after the hook exits.
	cmd.Stderr = log
	util.HideWindow(cmd)
	// Its own process group, so the build outlives the hook that started it.
	util.PrepareCommandForTreeKill(cmd)
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("codegraph %s failed: %w", what, err)
	}
	_, _ = claim.WriteString(strconv.Itoa(cmd.Process.Pid))

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			stderr, _ := os.ReadFile(logPath)
			return false, fmt.Errorf("codegraph %s failed%s", what, codegraphFailure(string(stderr)))
		}
		return true, nil
	case <-time.After(codegraphIndexTimeout):
		return false, errCodegraphBuilding
	}
}
