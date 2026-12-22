package util

import (
	"os"
	"path/filepath"
	"testing"
)

// An npm prefix probe failure must not be memoized for the process
// lifetime: the next call retries and can succeed.
func TestNpmPrefixFailureIsNotMemoized(t *testing.T) {
	npmPrefixMu.Lock()
	savedCached, savedSet := npmPrefixCached, npmPrefixSet
	npmPrefixCached, npmPrefixSet = "", false
	npmPrefixMu.Unlock()
	t.Cleanup(func() {
		npmPrefixMu.Lock()
		npmPrefixCached, npmPrefixSet = savedCached, savedSet
		npmPrefixMu.Unlock()
	})
	orig := runNpmConfig
	t.Cleanup(func() { runNpmConfig = orig })
	calls := 0
	runNpmConfig = func(args []string) ExecResult {
		calls++
		if calls == 1 {
			return ExecResult{Code: 1}
		}
		return ExecResult{Code: 0, Stdout: "/fake/prefix\n"}
	}
	if got := npmPrefix(); got != "" {
		t.Fatalf("first probe = %q, want failure empty", got)
	}
	if got := npmPrefix(); got != "/fake/prefix" {
		t.Fatalf("retry after failure = %q, want /fake/prefix (failure was memoized)", got)
	}
	if got := npmPrefix(); got != "/fake/prefix" || calls != 2 {
		t.Fatalf("success must be memoized: got %q after %d probes, want cached with 2 probes", got, calls)
	}
}

// A context-mode registry error must not be memoized either: a later
// call retries the fetch.
func TestContextModeLatestFailureIsNotMemoized(t *testing.T) {
	t.Setenv("TOKLESS_TEST", "")
	ctxLatest.Lock()
	sDone, sVer, sMin, sErr := ctxLatest.done, ctxLatest.ver, ctxLatest.minNode, ctxLatest.err
	ctxLatest.done, ctxLatest.ver, ctxLatest.minNode, ctxLatest.err = false, "", "", nil
	ctxLatest.Unlock()
	t.Cleanup(func() {
		ctxLatest.Lock()
		ctxLatest.done, ctxLatest.ver, ctxLatest.minNode, ctxLatest.err = sDone, sVer, sMin, sErr
		ctxLatest.Unlock()
	})
	orig := npmViewFieldsFn
	t.Cleanup(func() { npmViewFieldsFn = orig })
	calls := 0
	npmViewFieldsFn = func(spec string, fields ...string) map[string]string {
		calls++
		if calls == 1 {
			// Uncappable 3.x with no resolvable 2.x line: hard error,
			// produced without any network fallback.
			return map[string]string{"version": "3.0.0"}
		}
		if spec == "context-mode@latest" {
			return map[string]string{"version": "1.0.170", "engines.node": ">=18"}
		}
		return nil
	}
	if _, _, err := ContextModeLatest(); err == nil {
		t.Fatal("first fetch should fail")
	}
	v, _, err := ContextModeLatest()
	if err != nil || v != "1.0.170" {
		t.Fatalf("retry after failure = (%q, %v), want 1.0.170 (error was memoized)", v, err)
	}
}

// Version-manager candidate dirs must be ordered by semantic version,
// newest first - not lexicographically, where v9 beats v22.
func TestVersionDirsDescSemverOrder(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("HOME", home)
	nvm := filepath.Join(home, ".nvm", "versions", "node")
	for _, v := range []string{"v9.11.2", "v22.5.0", "v20.0.0"} {
		if err := os.MkdirAll(filepath.Join(nvm, v, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dirs := nodeBinCandidates()
	if len(dirs) == 0 || dirs[0] != filepath.Join(nvm, "v22.5.0", "bin") {
		t.Fatalf("first node candidate = %v, want v22.5.0 first", dirs)
	}
	if dirs[1] != filepath.Join(nvm, "v20.0.0", "bin") || dirs[2] != filepath.Join(nvm, "v9.11.2", "bin") {
		t.Fatalf("node candidate order = %v, want semver descending", dirs[:3])
	}
}
