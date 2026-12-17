// Package testhome keeps test packages out of the developer's real home.
package testhome

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// Run runs m with the user's home dirs set to a temporary dir: HOME, plus
// USERPROFILE, LOCALAPPDATA and APPDATA on Windows.
func Run(m *testing.M) int {
	const active = "TOKLESS_TEST_HOME"
	// A test binary started by a test keeps the home its parent chose.
	if os.Getenv(active) != "" {
		return m.Run()
	}
	_ = os.Setenv(active, "1")
	home, _ := os.UserHomeDir()
	_ = os.Setenv(realHomeEnv, home)
	// Tests that build Go binaries keep using the real caches.
	names := []string{"GOPATH", "GOMODCACHE", "GOCACHE"}
	if out, err := exec.Command("go", append([]string{"env"}, names...)...).Output(); err == nil {
		for i, v := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			_ = os.Setenv(names[i], strings.TrimSpace(v))
		}
	}
	dir, err := os.MkdirTemp("", "tokless-testhome-")
	if err == nil {
		err = os.Setenv("HOME", dir)
	}
	if err == nil && runtime.GOOS == "windows" {
		for name, sub := range map[string]string{
			"USERPROFILE":  "",
			"LOCALAPPDATA": filepath.Join("AppData", "Local"),
			"APPDATA":      filepath.Join("AppData", "Roaming"),
		} {
			p := filepath.Join(dir, sub)
			if err = os.MkdirAll(p, 0o755); err == nil {
				err = os.Setenv(name, p)
			}
			if err != nil {
				break
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhome:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	return m.Run()
}
