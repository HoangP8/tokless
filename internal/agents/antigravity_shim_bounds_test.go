package agents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// The generated launchers must bound __proxy-ensure so a wedged proxy start
// cannot hang every agy launch.
func TestAntigravityShimBoundsProxyEnsure(t *testing.T) {
	setTestHome(t)
	oldWin := util.IsWin
	defer func() { util.IsWin = oldWin }()

	util.IsWin = false
	posix := renderAntigravityShim()
	if !strings.Contains(posix, "timeout 30 \"$TOKLESS\" __proxy-ensure") {
		t.Fatalf("posix shim does not bound __proxy-ensure:\n%s", posix)
	}
	if !strings.Contains(posix, "gtimeout 30") {
		t.Fatalf("posix shim lacks the macOS gtimeout fallback:\n%s", posix)
	}

	util.IsWin = true
	win := renderAntigravityShim()
	if !strings.Contains(win, "WaitForExit(30000)") {
		t.Fatalf("windows shim does not bound __proxy-ensure:\n%s", win)
	}
}

// Windows shim removal restores the real binary before deleting the
// launcher: a failed restore rename leaves a working shim and a retry
// finishes the removal.
func TestAntigravityWindowsShimRemoveRenameFailureRetry(t *testing.T) {
	setTestHome(t)
	oldWin, oldGOOS := util.IsWin, goosForDetect
	util.IsWin, goosForDetect = true, "windows"
	t.Cleanup(func() { util.IsWin, goosForDetect = oldWin, oldGOOS })
	t.Setenv("LOCALAPPDATA", filepath.Join(util.Home(), "AppData", "Local"))
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "agy", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	vendor := filepath.Join(dir, "agy.exe")
	if err := os.WriteFile(vendor, []byte("MZfake-agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := installAntigravityShim(); err != nil {
		t.Fatal(err)
	}
	origRename := removeAntigravityShimRename
	t.Cleanup(func() { removeAntigravityShimRename = origRename })
	calls := 0
	removeAntigravityShimRename = func(oldpath, newpath string) error {
		calls++
		if calls == 1 {
			return errors.New("locked")
		}
		return origRename(oldpath, newpath)
	}
	if removeAntigravityShim() {
		t.Fatal("first remove must fail when the restore rename fails")
	}
	if !util.Exists(filepath.Join(dir, "agy.cmd")) || !util.Exists(filepath.Join(dir, "agy.real.exe")) {
		t.Fatal("failed rename must leave shim and real binary in place")
	}
	if !removeAntigravityShim() {
		t.Fatal("retry after a failed rename must finish removal")
	}
	raw, _ := os.ReadFile(vendor)
	if string(raw) != "MZfake-agy" || util.Exists(filepath.Join(dir, "agy.cmd")) {
		t.Fatal("vendor binary not restored after retry")
	}
}
