//go:build !windows

package headroom

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestRunHeadroomForegroundExecFailureClearsState(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	oldExec := proxyExec
	t.Cleanup(func() { proxyExec = oldExec })
	proxyExec = func(string, []string, []string) error { return errors.New("exec failed") }

	err := runHeadroomForeground(filepath.Join(t.TempDir(), "headroom"), []string{"proxy", "--port", "8787"})
	if err == nil {
		t.Fatal("runHeadroomForeground unexpectedly succeeded")
	}
	if _, ok := util.ReadFileSafe(proxySupervisedFile()); ok {
		t.Fatal("supervised state survived exec failure")
	}
}

func TestRunHeadroomForegroundRecordsResolvedBinary(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	oldExec := proxyExec
	t.Cleanup(func() { proxyExec = oldExec })
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("headroom"), 0o755); err != nil {
		t.Fatal(err)
	}
	proxyExec = func(gotBin string, gotArgs, _ []string) error {
		if gotBin != bin || !equalStrings(gotArgs, []string{bin, "proxy", "--port", "8787"}) {
			t.Fatalf("exec = %q %v", gotBin, gotArgs)
		}
		return errors.New("stop test exec")
	}
	if err := runHeadroomForeground(bin, []string{"proxy", "--port", "8787"}); err == nil {
		t.Fatal("runHeadroomForeground unexpectedly succeeded")
	}
}

// Autostart launches skip StartProxy, so the exec path must patch headroom itself (#76).
func TestRunHeadroomForegroundPatchesCloudCodeBeforeExec(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	paths := writeAntigravitySandboxFixture(t)
	oldExec := proxyExec
	t.Cleanup(func() { proxyExec = oldExec })
	execed := false
	proxyExec = func(string, []string, []string) error {
		execed = true
		assertNoAntigravitySandboxRoute(t, paths)
		return errors.New("stop test exec")
	}
	if err := runHeadroomForeground(filepath.Join(t.TempDir(), "headroom"), []string{"proxy"}); err == nil {
		t.Fatal("runHeadroomForeground unexpectedly succeeded")
	}
	if !execed {
		t.Fatal("headroom was not launched")
	}
}

func TestRunProxyForegroundPersistsRuntimeBeforeExec(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	t.Setenv("TOKLESS_HEADROOM_PROXY_PORT", "9123")
	t.Setenv("TOKLESS_HEADROOM_ANTHROPIC_URL", "")
	t.Setenv("TOKLESS_HEADROOM_OPENAI_URL", "")
	t.Setenv("TOKLESS_HEADROOM_GEMINI_URL", "")
	t.Setenv("TOKLESS_HEADROOM_CLOUDCODE_URL", "")
	t.Setenv("TOKLESS_PROXY_PROVIDER", "stale-provider")
	t.Setenv("OPENAI_TARGET_API_URL", "https://stale-openai")
	t.Setenv("PATH", "keep-path")
	bin := util.HeadroomBin()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("headroom"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldExec := proxyExec
	t.Cleanup(func() { proxyExec = oldExec })
	proxyExec = func(gotBin string, gotArgs, env []string) error {
		if gotBin != bin || !equalStrings(gotArgs, append([]string{bin}, proxyArgs(9123)...)) {
			t.Fatalf("exec = %q %v", gotBin, gotArgs)
		}
		for _, value := range env {
			if strings.HasPrefix(value, "TOKLESS_PROXY_PROVIDER=") || strings.HasPrefix(value, "OPENAI_TARGET_API_URL=") {
				t.Fatal("stale routing environment leaked into Headroom")
			}
		}
		foundPath := false
		foundTimeout := false
		for _, value := range env {
			if value == "PATH=keep-path" {
				foundPath = true
			}
			if value == "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S="+headroomUpstreamResolveTimeout {
				foundTimeout = true
			}
		}
		if !foundPath {
			t.Fatal("PATH missing from Headroom environment")
		}
		if !foundTimeout {
			t.Fatal("HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S missing from Headroom environment")
		}
		return errors.New("stop test exec")
	}
	if err := RunProxyForeground(); err == nil {
		t.Fatal("RunProxyForeground unexpectedly succeeded")
	}
	st, ok := util.ReadProxyRuntime()
	if ok {
		t.Fatalf("runtime survived exec failure: %+v", st)
	}
}
