// Package testhome keeps test packages out of the developer's real home.
package testhome

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

const realHomeEnv = "TOKLESS_TEST_REAL_HOME"

// RealHome returns the developer's home, for tests that look up installed tools.
func RealHome() string {
	if h := os.Getenv(realHomeEnv); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// Run runs m with HOME set to a temporary dir. Windows does not resolve home from HOME.
func Run(m *testing.M) int {
	const active = "TOKLESS_TEST_HOME"
	// A test binary started by a test keeps the home its parent chose.
	if runtime.GOOS == "windows" || os.Getenv(active) != "" {
		return m.Run()
	}
	_ = os.Setenv(active, "1")
	_ = os.Setenv(realHomeEnv, os.Getenv("HOME"))
	// Tests that build Go binaries keep using the real caches.
	names := []string{"GOPATH", "GOMODCACHE", "GOCACHE"}
	if out, err := exec.Command("go", append([]string{"env"}, names...)...).Output(); err == nil {
		for i, v := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			_ = os.Setenv(names[i], v)
		}
	}
	dir, err := os.MkdirTemp("", "tokless-testhome-")
	if err == nil {
		err = os.Setenv("HOME", dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhome:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	return m.Run()
}
