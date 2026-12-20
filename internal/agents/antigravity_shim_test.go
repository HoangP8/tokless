package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func seedAntigravityBinary(t *testing.T) string {
	t.Helper()
	var bin string
	if util.IsWin {
		t.Setenv("LOCALAPPDATA", filepath.Join(util.Home(), "AppData", "Local"))
		bin = filepath.Join(os.Getenv("LOCALAPPDATA"), "agy", "bin", "agy.exe")
	} else {
		bin = filepath.Join(util.Home(), ".local", "bin", "agy")
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("\x7fELFfake-agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func antigravityTestSettings(t *testing.T) string {
	t.Helper()
	base := filepath.Join(util.Home(), ".config")
	if util.IsWin {
		appdata := filepath.Join(util.Home(), "AppData", "Roaming")
		t.Setenv("APPDATA", appdata)
		base = appdata
	} else if goosForDetect == "darwin" {
		base = filepath.Join(util.Home(), "Library", "Application Support")
	}
	return filepath.Join(base, "Antigravity IDE", "User", "settings.json")
}

func TestAntigravityShimLifecycle(t *testing.T) {
	setTestHome(t)
	bin := seedAntigravityBinary(t)
	changed, err := installAntigravityShim()
	if err != nil || !changed || !AntigravityShimWired() {
		t.Fatalf("install: changed=%v wired=%v err=%v", changed, AntigravityShimWired(), err)
	}
	if changed, err = installAntigravityShim(); err != nil || changed {
		t.Fatalf("second install: changed=%v err=%v", changed, err)
	}
	if !removeAntigravityShim() {
		t.Fatal("remove failed")
	}
	raw, err := os.ReadFile(bin)
	if err != nil || string(raw) != "\x7fELFfake-agy" {
		t.Fatalf("real binary not restored: %q err=%v", raw, err)
	}
}

func TestAntigravityShimRefusesForeignWrapper(t *testing.T) {
	setTestHome(t)
	foreign := "#!/bin/sh\nexec /vendor/agy \"$@\"\n"
	target := seedAntigravityBinary(t)
	if util.IsWin {
		target = antigravityBinFile()
		foreign = "@echo off\r\ncall \"C:\\vendor\\agy.exe\" %*\r\n"
	}
	if err := os.WriteFile(target, []byte(foreign), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := installAntigravityShim(); err == nil {
		t.Fatal("foreign wrapper accepted")
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != foreign {
		t.Fatal("foreign wrapper changed")
	}
}

func TestAntigravityShimRefusesForeignRealStash(t *testing.T) {
	setTestHome(t)
	seedAntigravityBinary(t)
	if err := os.WriteFile(antigravityRealBinFile(), []byte("foreign-stash"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := installAntigravityShim(); err == nil {
		t.Fatal("foreign real stash accepted")
	}
	real, _ := os.ReadFile(antigravityRealBinFile())
	if string(real) != "foreign-stash" {
		t.Fatal("foreign real stash changed")
	}
}

func TestAntigravityShimAdoptsUpgradedBinary(t *testing.T) {
	setTestHome(t)
	bin := seedAntigravityBinary(t)
	if _, err := installAntigravityShim(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("\x7fELFupgraded-agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := installAntigravityShim(); err != nil {
		t.Fatal(err)
	}
	real, _ := os.ReadFile(antigravityRealBinFile())
	if string(real) != "\x7fELFupgraded-agy" || !AntigravityShimWired() {
		t.Fatalf("upgrade not adopted: %q", real)
	}
}

func TestAntigravityShimRefusesForeignRealOnUpgrade(t *testing.T) {
	setTestHome(t)
	bin := seedAntigravityBinary(t)
	if _, err := installAntigravityShim(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(antigravityRealBinFile(), []byte("foreign-real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("\x7fELFnew-vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := installAntigravityShim(); err == nil {
		t.Fatal("foreign real was replaced")
	}
}

func TestAntigravityShimRoutesPlainCLI(t *testing.T) {
	// Runs the POSIX launcher directly; Windows launcher is a batch shim.
	skipOnWindows(t)
	setTestHome(t)
	bin := seedAntigravityBinary(t)
	if _, err := installAntigravityShim(); err != nil {
		t.Fatal(err)
	}
	ensure := filepath.Join(util.Home(), "ensure-proxy")
	if err := os.WriteFile(ensure, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	real := "#!/bin/sh\nprintf '%s\\n%s\\n%s\\n' \"$GOOGLE_GEMINI_BASE_URL\" \"$CLOUD_CODE_URL\" \"$*\"\n"
	if err := os.WriteFile(antigravityRealBinFile(), []byte(real), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(bin)
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "TOKLESS=") {
			lines[i] = "TOKLESS=" + util.ShQuote(ensure)
		}
	}
	if err := os.WriteFile(bin, []byte(strings.Join(lines, "\n")), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "prompt", "with spaces").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v: %s", err, out)
	}
	want := proxyTestURL + "\n" + proxyTestURL + "\nprompt with spaces\n"
	if string(out) != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestAntigravityShimFailsClosed(t *testing.T) {
	skipOnWindows(t)
	setTestHome(t)
	bin := seedAntigravityBinary(t)
	if _, err := installAntigravityShim(); err != nil {
		t.Fatal(err)
	}
	ensure := filepath.Join(util.Home(), "ensure-proxy")
	if err := os.WriteFile(ensure, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(bin)
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "TOKLESS=") {
			lines[i] = "TOKLESS=" + util.ShQuote(ensure)
		}
	}
	if err := os.WriteFile(bin, []byte(strings.Join(lines, "\n")), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "prompt").CombinedOutput(); err == nil || !strings.Contains(string(out), "Headroom proxy unavailable") {
		t.Fatalf("run must fail closed: err=%v output=%s", err, out)
	}
}

func TestAntigravityIDEProxyLifecycle(t *testing.T) {
	setTestHome(t)
	settings := antigravityTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{\n  \"editor.fontSize\": 14\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := configureAntigravityIDE()
	if err != nil || !changed || !AntigravityIDEProxyWired() {
		t.Fatalf("configure: changed=%v wired=%v err=%v", changed, AntigravityIDEProxyWired(), err)
	}
	if !removeAntigravityIDE() {
		t.Fatal("remove failed")
	}
	raw, _ := os.ReadFile(settings)
	if strings.Contains(string(raw), antigravityIDEEndpointKey) || !strings.Contains(string(raw), "editor.fontSize") {
		t.Fatalf("settings not restored: %s", raw)
	}
}

func TestAntigravityIDEProxyPreservesForeignEndpoint(t *testing.T) {
	setTestHome(t)
	settings := antigravityTestSettings(t)
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := "{\n  \"jetski.cloudCodeUrl\": \"https://user.example\"\n}\n"
	if err := os.WriteFile(settings, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := configureAntigravityIDE(); err == nil || changed {
		t.Fatalf("foreign endpoint accepted: changed=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(settings)
	if string(raw) != foreign {
		t.Fatal("foreign endpoint changed")
	}
}

func TestAntigravityIDESettingsCandidatesAllOS(t *testing.T) {
	setTestHome(t)
	old := goosForDetect
	t.Cleanup(func() { goosForDetect = old })
	for _, goos := range []string{"linux", "darwin", "windows"} {
		goosForDetect = goos
		paths := antigravityIDESettingsCandidates()
		if len(paths) != 2 || filepath.Base(paths[0]) != "settings.json" || !strings.Contains(paths[0], "Antigravity IDE") {
			t.Fatalf("%s candidates = %v", goos, paths)
		}
	}
}

func TestAntigravityWindowsLegacyPercentUpgrades(t *testing.T) {
	setTestHome(t)
	oldWin, oldGOOS := util.IsWin, goosForDetect
	util.IsWin, goosForDetect = true, "windows"
	t.Cleanup(func() { util.IsWin, goosForDetect = oldWin, oldGOOS })
	t.Setenv("LOCALAPPDATA", filepath.Join(util.Home(), "50%off", "AppData", "Local"))
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "agy", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agy.exe"), []byte("MZfake-agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if changed, err := installAntigravityShim(); err != nil || !changed {
		t.Fatalf("install: changed=%v err=%v", changed, err)
	}
	bin := antigravityBinFile()
	raw, _ := util.ReadFileSafe(bin)
	// Legacy launchers wrote the REAL path raw; undo the %% escape for that line.
	legacy := strings.ReplaceAll(raw, util.BatchEscape(antigravityRealBinFile()), antigravityRealBinFile())
	if legacy == raw {
		t.Fatal("REAL path has no % to exercise")
	}
	if err := os.WriteFile(bin, []byte(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if changed, err := installAntigravityShim(); err != nil || !changed {
		t.Fatalf("legacy launcher not upgraded: changed=%v err=%v", changed, err)
	}
	if got, _ := util.ReadFileSafe(bin); got != renderAntigravityShim() {
		t.Fatalf("launcher not rewritten: %s", got)
	}
}

func TestAntigravityWindowsShimLifecycle(t *testing.T) {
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
	changed, err := installAntigravityShim()
	if err != nil || !changed || !AntigravityShimWired() {
		t.Fatalf("install: changed=%v wired=%v err=%v", changed, AntigravityShimWired(), err)
	}
	if !util.Exists(filepath.Join(dir, "agy.cmd")) || !util.Exists(filepath.Join(dir, "agy.real.exe")) || util.Exists(vendor) {
		t.Fatal("Windows launcher files incorrect")
	}
	if !removeAntigravityShim() {
		t.Fatal("remove failed")
	}
	raw, _ := os.ReadFile(vendor)
	if string(raw) != "MZfake-agy" || util.Exists(filepath.Join(dir, "agy.cmd")) {
		t.Fatal("Windows vendor binary not restored")
	}
}

func TestRemoveFileRetryRetriesTransientLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agy.cmd")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := osRemove
	t.Cleanup(func() { osRemove = orig })
	calls := 0
	osRemove = func(target string) error {
		calls++
		if calls < 3 {
			return os.ErrPermission
		}
		return orig(target)
	}
	if err := removeFileRetry(path); err != nil {
		t.Fatalf("removeFileRetry: %v", err)
	}
	if calls != 3 {
		t.Fatalf("remove calls = %d, want 3", calls)
	}
	if util.Exists(path) {
		t.Fatal("file must be gone after the retry succeeded")
	}
}

func TestRemoveFileRetryGivesUpOnPersistentLock(t *testing.T) {
	orig := osRemove
	t.Cleanup(func() { osRemove = orig })
	calls := 0
	osRemove = func(string) error {
		calls++
		return os.ErrPermission
	}
	if err := removeFileRetry(filepath.Join(t.TempDir(), "locked")); err == nil {
		t.Fatal("expected an error when the file stays locked")
	}
	if calls != 6 {
		t.Fatalf("remove calls = %d, want 6", calls)
	}
}
