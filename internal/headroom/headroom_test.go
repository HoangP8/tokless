package headroom

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestHeadroomInstallArgsAndNativeRisk(t *testing.T) {
	const spec = "headroom-ai[proxy]>=0.34.0"
	if got, want := headroomPythonInstallArgs("3.13"), []string{"python", "install", "3.13"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Python install args = %v, want %v", got, want)
	}
	if got, want := headroomInstallArgs(false, "3.13"), []string{"tool", "install", "--python", "3.13", spec}; !reflect.DeepEqual(got, want) {
		t.Fatalf("install args = %v, want %v", got, want)
	}
	if got, want := headroomInstallArgs(true, "3.13"), []string{"tool", "install", "--upgrade", "--python", "3.13", spec}; !reflect.DeepEqual(got, want) {
		t.Fatalf("upgrade args = %v, want %v", got, want)
	}
	if got, want := headroomInstallArgs(true, "3.13", "--no-build"), []string{"tool", "install", "--upgrade", "--no-build", "--python", "3.13", spec}; !reflect.DeepEqual(got, want) {
		t.Fatalf("no-build upgrade args = %v want %v", got, want)
	}
	if !headroomNativeBuildRiskFor("windows", "amd64") || !headroomNativeBuildRiskFor("darwin", "amd64") || headroomNativeBuildRiskFor("darwin", "arm64") || headroomNativeBuildRiskFor("linux", "amd64") {
		t.Fatal("native build risk classification is incorrect")
	}
}

func TestHeadroomUVBootstrapCmdAllOS(t *testing.T) {
	cmd, args, err := headroomUVBootstrapCmd(true, false, false)
	if err != nil || cmd != "powershell" {
		t.Fatalf("windows = %q %v err=%v", cmd, args, err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "install.ps1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("windows args missing %q: %v", want, args)
		}
	}
	// UV_INSTALL_DIR comes from process env, not the PS one-liner.
	if strings.Contains(joined, "TOKLESS_HEADROOM_UV") || strings.Contains(joined, "$env:UV_INSTALL_DIR") {
		t.Fatalf("windows must not re-set UV_INSTALL_DIR in script: %v", args)
	}

	cmd, args, err = headroomUVBootstrapCmd(false, true, true)
	if err != nil || cmd != "sh" || !strings.Contains(strings.Join(args, " "), "curl -LsSf") {
		t.Fatalf("unix curl preferred = %q %v err=%v", cmd, args, err)
	}
	cmd, args, err = headroomUVBootstrapCmd(false, false, true)
	if err != nil || cmd != "sh" || !strings.Contains(strings.Join(args, " "), "wget -qO-") {
		t.Fatalf("unix wget fallback = %q %v err=%v", cmd, args, err)
	}
	if _, _, err := headroomUVBootstrapCmd(false, false, false); err == nil || !strings.Contains(err.Error(), "curl or wget") {
		t.Fatalf("unix neither = %v", err)
	}
}

func TestHeadroomUVBootstrapEnvPinsInstallDir(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := util.HeadroomPathsResolved()
	env := util.HeadroomUVBootstrapEnv()
	wantInstall := "UV_INSTALL_DIR=" + filepath.Dir(p.UV)
	wantNoPath := "UV_NO_MODIFY_PATH=1"
	var gotInstall, gotNoPath bool
	for _, e := range env {
		if e == wantInstall {
			gotInstall = true
		}
		if e == wantNoPath {
			gotNoPath = true
		}
	}
	if !gotInstall || !gotNoPath {
		t.Fatalf("bootstrap env = %v want %q and %q", env, wantInstall, wantNoPath)
	}
}

func TestHeadroomInstallUsesManagedUVState(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("TOKLESS_TEST", "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := util.HeadroomPathsResolved()
	if err := os.MkdirAll(filepath.Dir(p.UV), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.UV, []byte("managed uv"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	var calls [][]string
	runHeadroom = func(command string, args, env []string, ctx context.Context) util.ExecResult {
		calls = append(calls, append([]string{command}, args...))
		if command == util.HeadroomBin() {
			if reflect.DeepEqual(args, []string{"--version"}) {
				return util.ExecResult{}
			}
			return util.ExecResult{Code: 1, Stderr: "unexpected bin args"}
		}
		if command != p.UV {
			return util.ExecResult{Code: 1, Stderr: "unexpected uv"}
		}
		for _, item := range util.HeadroomEnv() {
			if !containsString(env, item) {
				return util.ExecResult{Code: 1, Stderr: "missing managed env"}
			}
		}
		if reflect.DeepEqual(args, headroomInstallArgs(false, "3.13")) || reflect.DeepEqual(args, headroomInstallArgs(true, "3.13")) {
			if err := os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755); err != nil {
				return util.ExecResult{Code: 1, Stderr: err.Error()}
			}
			if err := os.WriteFile(util.HeadroomBin(), []byte("headroom"), 0o755); err != nil {
				return util.ExecResult{Code: 1, Stderr: err.Error()}
			}
		}
		return util.ExecResult{}
	}
	if ok, err := EnsureInstalled(core.RunOpts{}); err != nil || !ok {
		t.Fatalf("install = %v, %v", ok, err)
	}
	if len(calls) != 4 || !reflect.DeepEqual(calls[0], []string{p.UV, "--version"}) || !reflect.DeepEqual(calls[1], append([]string{p.UV}, headroomPythonInstallArgs("3.13")...)) || !reflect.DeepEqual(calls[2], append([]string{p.UV}, headroomInstallArgs(false, "3.13")...)) {
		t.Fatalf("install call = %v", calls)
	}
	if ok, err := EnsureInstalled(core.RunOpts{Upgrade: true}); err != nil || !ok {
		t.Fatalf("upgrade = %v, %v", ok, err)
	}
	if len(calls) != 8 || !reflect.DeepEqual(calls[6], append([]string{p.UV}, headroomInstallArgs(true, "3.13")...)) {
		t.Fatalf("upgrade calls = %v", calls)
	}
}

func TestHeadroomVersionProbeRequiresWorkingBinary(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	runHeadroom = func(string, []string, []string, context.Context) util.ExecResult {
		return util.ExecResult{Code: 127, Stderr: "bad entry point"}
	}
	if err := headroomVersionProbe(); err == nil || !strings.Contains(err.Error(), "executable verification") {
		t.Fatalf("immediate failure = %v", err)
	}
	runHeadroom = func(_ string, _ []string, _ []string, _ context.Context) util.ExecResult {
		return util.ExecResult{}
	}
	if err := headroomVersionProbe(); err != nil {
		t.Fatalf("version probe = %v", err)
	}
}

func TestHeadroomVersionProbeSkipsSpawnWithMetadata(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	}
	dist := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai", "lib", "python3.13", "site-packages", "headroom_ai-0.35.0.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte("Version: 0.35.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	spawns := 0
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	runHeadroom = func(string, []string, []string, context.Context) util.ExecResult {
		spawns++
		return util.ExecResult{Code: 127, Stderr: "must not run"}
	}
	if err := headroomVersionProbe(); err != nil {
		t.Fatalf("metadata fast path = %v", err)
	}
	if spawns != 0 {
		t.Fatalf("spawns = %d, want 0", spawns)
	}
}

func TestHeadroomFailedUpgradeKeepsManagedExecutable(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("TOKLESS_TEST", "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := util.HeadroomPathsResolved()
	if err := os.MkdirAll(filepath.Dir(p.UV), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.UV, []byte("managed uv"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(util.HeadroomBin(), []byte("working"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	upgradeCalled, noBuildCalled := false, false
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if reflect.DeepEqual(args, []string{"--version"}) {
			return util.ExecResult{}
		}
		if len(args) >= 2 && args[0] == "python" && args[1] == "install" {
			return util.ExecResult{}
		}
		// No 3.12 fallback: switching Python makes uv recreate the working env.
		if reflect.DeepEqual(args, headroomInstallArgs(true, "3.13")) {
			upgradeCalled = true
			return util.ExecResult{Code: 1, Stderr: "build failed"}
		}
		if reflect.DeepEqual(args, headroomInstallArgs(true, "3.13", "--no-build")) {
			noBuildCalled = true
			return util.ExecResult{Code: 1, Stderr: "no wheel"}
		}
		t.Fatalf("unexpected Headroom call args: %v", args)
		return util.ExecResult{Code: 1, Stderr: "build failed"}
	}
	if ok, err := EnsureInstalled(core.RunOpts{Upgrade: true}); err == nil || ok || !strings.Contains(err.Error(), "package install failed: build failed") {
		t.Fatalf("failed upgrade = %v, %v", ok, err)
	}
	if !upgradeCalled {
		t.Fatal("upgrade call was not made")
	}
	if !noBuildCalled {
		t.Fatal("prebuilt-wheel retry was not made")
	}
	if got, err := os.ReadFile(util.HeadroomBin()); err != nil || string(got) != "working" {
		t.Fatalf("existing executable changed: %q, %v", got, err)
	}
}

func TestHeadroomFailureIncludesRemediation(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })

	err := headroomFailureFor("package install", util.ExecResult{Code: 1, Stderr: "first detail\nsecond detail"}, true)
	got := err.Error()
	if !strings.Contains(got, "headroom package install failed: first detail") {
		t.Fatalf("failure detail = %q", got)
	}
	if !strings.Contains(got, "Rust/native toolchain may be required on this platform") {
		t.Fatalf("native warning missing: %q", got)
	}
	if !strings.Contains(got, "re-run: tokless update --tools headroom") {
		t.Fatalf("re-run remediation missing: %q", got)
	}
	// A bare uv command installs outside the Tokless-managed dirs (#63).
	if strings.Contains(got, "tool install") {
		t.Fatalf("remediation must not suggest an unmanaged uv install: %q", got)
	}
}

// A dependency without a wheel for the platform fails the default install when
// no Rust toolchain exists; the prebuilt-wheel retry must rescue it (#63).
func TestHeadroomInstallFallsBackToPrebuiltWheels(t *testing.T) {
	for _, upgrade := range []bool{false, true} {
		t.Run(fmt.Sprintf("upgrade=%v", upgrade), func(t *testing.T) {
			home := t.TempDir()
			util.SetHomeOverride(home)
			t.Setenv("TOKLESS_TEST", "")
			t.Cleanup(func() { util.SetHomeOverride("") })
			p := util.HeadroomPathsResolved()
			if err := os.MkdirAll(filepath.Dir(p.UV), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.UV, []byte("managed uv"), 0o755); err != nil {
				t.Fatal(err)
			}
			old := runHeadroom
			t.Cleanup(func() { runHeadroom = old })
			var installs [][]string
			runHeadroom = func(command string, args, env []string, _ context.Context) util.ExecResult {
				if len(args) < 2 || args[0] != "tool" || args[1] != "install" {
					return util.ExecResult{}
				}
				installs = append(installs, args)
				for _, item := range util.HeadroomEnv() {
					if !containsString(env, item) {
						return util.ExecResult{Code: 1, Stderr: "missing managed env"}
					}
				}
				if !containsString(args, "--no-build") {
					return util.ExecResult{Code: 1, Stderr: "failed to build `tokenizers`: cargo not found"}
				}
				if err := os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755); err != nil {
					return util.ExecResult{Code: 1, Stderr: err.Error()}
				}
				if err := os.WriteFile(util.HeadroomBin(), []byte("headroom"), 0o755); err != nil {
					return util.ExecResult{Code: 1, Stderr: err.Error()}
				}
				return util.ExecResult{}
			}
			if ok, err := EnsureInstalled(core.RunOpts{Upgrade: upgrade}); err != nil || !ok {
				t.Fatalf("install = %v, %v", ok, err)
			}
			want := [][]string{headroomInstallArgs(upgrade, "3.13"), headroomInstallArgs(upgrade, "3.13", "--no-build")}
			if !reflect.DeepEqual(installs, want) {
				t.Fatalf("install calls = %v want %v", installs, want)
			}
			if !util.HeadroomInstalled() {
				t.Fatal("managed executable missing after fallback")
			}
		})
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func setupManagedUV(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("TOKLESS_TEST", "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := util.HeadroomPathsResolved()
	if err := os.MkdirAll(filepath.Dir(p.UV), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.UV, []byte("managed uv"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeHeadroomReceipt(t *testing.T, python string) {
	t.Helper()
	dir := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uv-receipt.toml"), []byte("[tool]\npython = \""+python+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// uv prints "Resolved N packages" first; the real failure comes later (#63).
func TestHeadroomFailureReportsRealUVError(t *testing.T) {
	stderr := "Resolved 99 packages in 508ms\n  × Failed to build `cryptography==50.0.2`\n  ╰─▶ cargo not found\n"
	got := headroomFailureFor("package install", util.ExecResult{Code: 1, Stderr: stderr}, false).Error()
	if !strings.Contains(got, "× Failed to build `cryptography==50.0.2`") || strings.Contains(got, "Resolved 99") {
		t.Fatalf("real uv error not surfaced: %q", got)
	}
	got = headroomFailureFor("package install", util.ExecResult{Code: 1, Stderr: "no marker\nsecond"}, false).Error()
	if !strings.Contains(got, "failed: no marker") {
		t.Fatalf("first-line fallback broken: %q", got)
	}
}

// When the default install works, there is no retry (#63).
func TestHeadroomInstallSucceedsWithoutRetry(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Setenv("TOKLESS_TEST", "")
	t.Cleanup(func() { util.SetHomeOverride("") })
	p := util.HeadroomPathsResolved()
	if err := os.MkdirAll(filepath.Dir(p.UV), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.UV, []byte("managed uv"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	installs := 0
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if len(args) >= 2 && args[0] == "tool" && args[1] == "install" {
			installs++
			if containsString(args, "--no-build") {
				t.Fatalf("unexpected --no-build: %v", args)
			}
			_ = os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755)
			_ = os.WriteFile(util.HeadroomBin(), []byte("headroom"), 0o755)
		}
		return util.ExecResult{}
	}
	if ok, err := EnsureInstalled(core.RunOpts{}); err != nil || !ok {
		t.Fatalf("install = %v, %v", ok, err)
	}
	if installs != 1 {
		t.Fatalf("install calls = %d, want 1", installs)
	}
}

func TestHeadroomInstallFallsBackToNextPython(t *testing.T) {
	setupManagedUV(t)
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	var pythonInstalls, toolInstalls [][]string
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if len(args) >= 2 && args[0] == "python" && args[1] == "install" {
			pythonInstalls = append(pythonInstalls, args)
			return util.ExecResult{}
		}
		if len(args) >= 2 && args[0] == "tool" && args[1] == "install" {
			toolInstalls = append(toolInstalls, args)
			if containsString(args, "3.13") {
				return util.ExecResult{Code: 1, Stderr: "no build for 3.13"}
			}
			_ = os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755)
			_ = os.WriteFile(util.HeadroomBin(), []byte("headroom"), 0o755)
		}
		return util.ExecResult{}
	}
	if ok, err := EnsureInstalled(core.RunOpts{}); err != nil || !ok {
		t.Fatalf("install = %v, %v", ok, err)
	}
	if len(pythonInstalls) != 2 || !containsString(pythonInstalls[0], "3.13") || !containsString(pythonInstalls[1], "3.12") {
		t.Fatalf("python installs = %v", pythonInstalls)
	}
	want := [][]string{
		headroomInstallArgs(false, "3.13"),
		headroomInstallArgs(false, "3.13", "--no-build"),
		[]string{"tool", "install", "--python", "3.12", "headroom-ai[proxy]>=0.34.0"},
	}
	if !reflect.DeepEqual(toolInstalls, want) {
		t.Fatalf("tool installs = %v want %v", toolInstalls, want)
	}
}

func TestHeadroomInstallPrefersReceiptPython(t *testing.T) {
	setupManagedUV(t)
	writeHeadroomReceipt(t, "3.12")
	if got, want := headroomPythonCandidates(), []string{"3.12", "3.13"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates = %v want %v", got, want)
	}
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	var firstPython, firstTool []string
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if len(args) >= 2 && args[0] == "python" && args[1] == "install" && firstPython == nil {
			firstPython = args
		}
		if len(args) >= 2 && args[0] == "tool" && args[1] == "install" && firstTool == nil {
			firstTool = args
			_ = os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755)
			_ = os.WriteFile(util.HeadroomBin(), []byte("headroom"), 0o755)
		}
		return util.ExecResult{}
	}
	if ok, err := EnsureInstalled(core.RunOpts{}); err != nil || !ok {
		t.Fatalf("install = %v, %v", ok, err)
	}
	if !reflect.DeepEqual(firstPython, []string{"python", "install", "3.12"}) {
		t.Fatalf("first python install = %v", firstPython)
	}
	if !reflect.DeepEqual(firstTool, headroomInstallArgs(false, "3.12")) {
		t.Fatalf("first tool install = %v", firstTool)
	}
}

func TestHeadroomPythonCandidatesFollowReceiptMinor(t *testing.T) {
	defaults := []string{"3.13", "3.12"}
	for _, tc := range []struct {
		receipt string
		want    []string
	}{
		{"", defaults},
		{"3.13", defaults},
		{"3.12", []string{"3.12", "3.13"}},
		{"3.14", []string{"3.14", "3.13", "3.12"}},
		{"3.", defaults},
		{"3.14.1", defaults},
		{">=3.13", defaults},
		{"/usr/bin/python3", defaults},
	} {
		t.Run("receipt="+tc.receipt, func(t *testing.T) {
			util.SetHomeOverride(t.TempDir())
			t.Cleanup(func() { util.SetHomeOverride("") })
			if tc.receipt != "" {
				writeHeadroomReceipt(t, tc.receipt)
			}
			if got := headroomPythonCandidates(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("candidates = %v want %v", got, tc.want)
			}
		})
	}
}

// A working env on a Python tokless does not pick (3.14 in #77) upgrades in place.
func TestHeadroomUpgradeKeepsWorkingReceiptPython(t *testing.T) {
	setupManagedUV(t)
	writeHeadroomReceipt(t, "3.14")
	env := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai")
	if err := os.MkdirAll(filepath.Join(env, "lib", "python3.14", "site-packages"), 0o755); err != nil {
		t.Fatal(err)
	}
	dist := filepath.Join(util.HeadroomSitePackages(), "headroom_ai-0.46.0.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte("Version: 0.46.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(util.HeadroomBin(), []byte("working"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	var calls [][]string
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if len(args) >= 2 && args[1] == "install" {
			calls = append(calls, args)
		}
		return util.ExecResult{}
	}
	if ok, err := EnsureInstalled(core.RunOpts{Upgrade: true}); err != nil || !ok {
		t.Fatalf("upgrade = %v, %v", ok, err)
	}
	want := [][]string{{"python", "install", "3.14"}, headroomInstallArgs(true, "3.14")}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v want %v", calls, want)
	}
}

func TestHeadroomInstallBelowFloorReinstalls(t *testing.T) {
	setupManagedUV(t)
	if err := os.MkdirAll(filepath.Dir(util.HeadroomBin()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(util.HeadroomBin(), []byte("old headroom"), 0o755); err != nil {
		t.Fatal(err)
	}
	dist := filepath.Join(util.HeadroomPathsResolved().Tools, "headroom-ai", "lib", "python3.13", "site-packages", "headroom_ai-0.5.15.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte("Version: 0.5.15\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	var installs [][]string
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if len(args) >= 2 && args[0] == "tool" && args[1] == "install" {
			installs = append(installs, args)
			if containsString(args, "3.13") {
				return util.ExecResult{Code: 1, Stderr: "no build for 3.13"}
			}
		}
		return util.ExecResult{}
	}
	if ok, err := EnsureInstalled(core.RunOpts{}); err != nil || !ok {
		t.Fatalf("install = %v, %v", ok, err)
	}
	// A below-floor env is broken anyway, so it may move to the next Python.
	want := [][]string{
		{"tool", "install", "--upgrade", "--python", "3.13", "headroom-ai[proxy]>=0.34.0"},
		headroomInstallArgs(true, "3.13", "--no-build"),
		{"tool", "install", "--upgrade", "--python", "3.12", "headroom-ai[proxy]>=0.34.0"},
	}
	if !reflect.DeepEqual(installs, want) {
		t.Fatalf("reinstall args = %v want %v", installs, want)
	}
}

func TestHeadroomInstallAllPythonsFailReportsFirstError(t *testing.T) {
	setupManagedUV(t)
	old := runHeadroom
	t.Cleanup(func() { runHeadroom = old })
	var pythons []string
	runHeadroom = func(_ string, args, _ []string, _ context.Context) util.ExecResult {
		if len(args) >= 2 && args[0] == "python" && args[1] == "install" {
			pythons = append(pythons, args[2])
			return util.ExecResult{}
		}
		if len(args) >= 2 && args[0] == "tool" && args[1] == "install" {
			if containsString(args, "3.13") {
				if containsString(args, "--no-build") {
					return util.ExecResult{Code: 1, Stderr: "retry detail 3.13"}
				}
				return util.ExecResult{Code: 1, Stderr: "first detail"}
			}
			return util.ExecResult{Code: 1, Stderr: "other detail"}
		}
		return util.ExecResult{}
	}
	ok, err := EnsureInstalled(core.RunOpts{})
	if err == nil || ok {
		t.Fatalf("install = %v, %v", ok, err)
	}
	got := err.Error()
	if !strings.Contains(got, "first detail") || !strings.Contains(got, "tried managed Python 3.13, 3.12") {
		t.Fatalf("error = %q", got)
	}
	if strings.Contains(got, "other detail") {
		t.Fatalf("must report first candidate error: %q", got)
	}
	if !reflect.DeepEqual(pythons, []string{"3.13", "3.12"}) {
		t.Fatalf("pythons tried = %v", pythons)
	}
}
