//go:build !windows

package tools

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/core"
)

func writeCodegraphIndexScript(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo 1.2.3; exit 0; fi\n" +
		"echo \"$*\" >> \"$CODEGRAPH_LOG\"\n" + body + "\n"
	bin := filepath.Join(dir, "codegraph")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEGRAPH_LOG", log)
	t.Setenv("TOKLESS_TEST", "")
	return dir, log
}

func TestRunCodegraphIndexInitializesBeforeReturn(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "[ \"$1\" = init ] || exit 1\nmkdir -p .codegraph\ntouch .codegraph/codegraph.db")
	project := t.TempDir()

	ok, err := RunCodegraphIndex(project, core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if !codegraphLogHas(t, log, "init") || !dirExists(filepath.Join(project, ".codegraph")) {
		t.Fatalf("init did not complete before return: %q", readCodegraphLog(t, log))
	}
}

func TestRunCodegraphIndexIgnoresHostileCodegraphDir(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "[ \"$1\" = init ] || exit 1\n[ -z \"$CODEGRAPH_DIR\" ] || exit 2\nmkdir -p .codegraph\ntouch .codegraph/codegraph.db")
	t.Setenv("CODEGRAPH_DIR", ".custom-codegraph")
	project := t.TempDir()
	ok, err := RunCodegraphIndex(project, core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if !dirExists(filepath.Join(project, ".codegraph")) || dirExists(filepath.Join(project, ".custom-codegraph")) {
		t.Fatalf("wrong index directory: log=%q", readCodegraphLog(t, log))
	}
}

func TestRunCodegraphIndexSkipsHealthyIndex(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then echo '{\"initialized\":true,\"reindexRecommended\":false,\"index\":{\"state\":\"complete\",\"pendingRefs\":0}}'; exit 0; fi\nexit 1")
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".codegraph", "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	ok, err := RunCodegraphIndex(project, core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "status --json\n" {
		t.Fatalf("calls = %q, want health probe only", got)
	}
}

func TestRunCodegraphIndexRebuildsUnhealthyIndex(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then exit 1; fi\n[ \"$1\" = index ] || exit 1")
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".codegraph", "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	ok, err := RunCodegraphIndex(project, core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "status --json\nindex --quiet\n" {
		t.Fatalf("calls = %q, want health probe and rebuild", got)
	}
}

func TestRunCodegraphIndexRebuildsRecommendedIndex(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then echo '{\"initialized\":true,\"index\":{\"state\":\"complete\",\"pendingRefs\":0,\"reindexRecommended\":true}}'; exit 0; fi\n[ \"$1\" = index ] || exit 1")
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".codegraph", "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	ok, err := RunCodegraphIndex(project, core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "status --json\nindex --quiet\n" {
		t.Fatalf("calls = %q, want health probe and rebuild", got)
	}
}

func TestRunCodegraphIndexInitializesDatabaseWithoutSchema(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then echo '{\"initialized\":false}'; exit 0; fi\n[ \"$1\" = init ] || exit 1")
	project := t.TempDir()
	dir := filepath.Join(project, ".codegraph")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if ok, err := RunCodegraphIndex(project, core.RunOpts{}); err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "status --json\ninit\n" {
		t.Fatalf("calls = %q, want status then init", got)
	}
}

func TestUnhealthyCompleteIndexBacksOffAfterFailedRebuild(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then echo '{\"initialized\":true,\"index\":{\"state\":\"complete\",\"pendingRefs\":3}}'; exit 0; fi\nexit 1")
	project := t.TempDir()
	dir := filepath.Join(project, ".codegraph")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	for call := 1; call <= 2; call++ {
		if ok, err := RunCodegraphIndex(project, core.RunOpts{}); ok || err == nil {
			t.Fatalf("call %d: ok=%v err=%v", call, ok, err)
		}
	}
	if got := readCodegraphLog(t, log); got != "status --json\nindex --quiet\nstatus --json\nstatus --json\n" {
		t.Fatalf("calls = %q, want one rebuild attempt", got)
	}
}

func TestRunCodegraphIndexUsesPlainInit(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "[ \"$1\" = init ] && [ \"$2\" = '' ] || exit 1\nmkdir -p .codegraph\ntouch .codegraph/codegraph.db")

	ok, err := RunCodegraphIndex(t.TempDir(), core.RunOpts{})
	if err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "init\n" {
		t.Fatalf("calls = %q, want plain init", got)
	}
}

func TestRunCodegraphIndexInitializesEmptyIndexDir(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "[ \"$1\" = init ] || exit 1\ntouch .codegraph/codegraph.db")
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := RunCodegraphIndex(project, core.RunOpts{}); err != nil || !ok {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "init\n" {
		t.Fatalf("calls = %q, want init only", got)
	}
}

func TestHasCodegraphIndexIgnoresOverride(t *testing.T) {
	project := t.TempDir()
	indexDir := filepath.Join(project, ".custom-codegraph")
	if err := os.Mkdir(indexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(indexDir, "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEGRAPH_DIR", ".custom-codegraph")
	if HasCodegraphIndex(project) {
		t.Fatal("CODEGRAPH_DIR index detected")
	}
	if err := os.Mkdir(filepath.Join(project, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".codegraph", "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasCodegraphIndex(project) {
		t.Fatal("default index not detected")
	}
}

func TestHasCodegraphIndexIgnoresInvalidOverride(t *testing.T) {
	project := t.TempDir()
	indexDir := filepath.Join(project, ".codegraph")
	if err := os.Mkdir(indexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(indexDir, "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{".", "..", ".codegraph..old", "nested/index", `nested\index`, "/absolute"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("CODEGRAPH_DIR", value)
			if !HasCodegraphIndex(project) {
				t.Fatalf("invalid CODEGRAPH_DIR %q did not fall back", value)
			}
		})
	}
}

func TestRunCodegraphIndexReturnsFailure(t *testing.T) {
	_, _ = writeCodegraphIndexScript(t, "echo failure >&2\nexit 1")

	ok, err := RunCodegraphIndex(t.TempDir(), core.RunOpts{})
	if ok || err == nil || !strings.Contains(err.Error(), "init failed") || !strings.Contains(err.Error(), "failure") {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v", ok, err)
	}
}

func readCodegraphLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func codegraphLogHas(t *testing.T, path, want string) bool {
	t.Helper()
	return strings.Contains(readCodegraphLog(t, path), want+"\n")
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func shortCodegraphWait(t *testing.T) {
	old := codegraphIndexTimeout
	codegraphIndexTimeout = 200 * time.Millisecond
	t.Cleanup(func() { codegraphIndexTimeout = old })
}

func TestRunCodegraphIndexLeavesSlowBuildRunning(t *testing.T) {
	shortCodegraphWait(t)
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then [ -f .codegraph/done ] || exit 1; echo '{\"initialized\":true,\"index\":{\"state\":\"complete\"}}'; exit 0; fi\n"+
		"[ \"$CODEGRAPH_PPID_POLL_MS\" = 0 ] || exit 1\nsleep 1; : > .codegraph/codegraph.db; : > .codegraph/done")
	project := t.TempDir()

	for call := 1; call <= 2; call++ {
		if ok, err := RunCodegraphIndex(project, core.RunOpts{}); ok || !errors.Is(err, errCodegraphBuilding) {
			t.Fatalf("call %d: ok=%v err=%v, want still building", call, ok, err)
		}
	}
	for end := time.Now().Add(20 * time.Second); codegraphBuildRunning(project) && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	if ok, err := RunCodegraphIndex(project, core.RunOpts{}); err != nil || !ok {
		t.Fatalf("after the build: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "init\nstatus --json\n" {
		t.Fatalf("calls = %q, want one build", got)
	}
}

func TestRunCodegraphIndexDoesNotRepeatFailedBuild(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "exit 1")
	project := t.TempDir()

	for call := 1; call <= 3; call++ {
		if ok, err := RunCodegraphIndex(project, core.RunOpts{}); ok || err == nil {
			t.Fatalf("call %d: ok=%v err=%v", call, ok, err)
		}
	}
	if got := readCodegraphLog(t, log); got != "init\n" {
		t.Fatalf("calls = %q, want one attempt", got)
	}
}

func TestManualIndexRetriesAfterFailedBuild(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "exit 1")
	project := t.TempDir()

	_, _ = RunCodegraphIndex(project, core.RunOpts{})
	_, _ = codegraphIndexProject(project, core.RunOpts{})
	if got := readCodegraphLog(t, log); got != "init\ninit\n" {
		t.Fatalf("calls = %q, want a second init", got)
	}
}

func TestManualIndexWaitsForSlowBuild(t *testing.T) {
	shortCodegraphWait(t)
	_, log := writeCodegraphIndexScript(t, "[ \"$1\" = init ] || exit 1\nmkdir -p .codegraph\nsleep 0.6\ntouch .codegraph/codegraph.db")
	project := t.TempDir()

	if ok, err := codegraphIndexProject(project, core.RunOpts{}); err != nil || !ok {
		t.Fatalf("manual index: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "init\n" {
		t.Fatalf("calls = %q, want one init", got)
	}
	for _, name := range []string{"tokless-build.pid", "tokless-build.log"} {
		if _, err := os.Stat(filepath.Join(project, ".codegraph", name)); !os.IsNotExist(err) {
			t.Fatalf("%s left behind: %v", name, err)
		}
	}
}

func TestManualIndexWaitsForBackgroundBuild(t *testing.T) {
	shortCodegraphWait(t)
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then [ -f .codegraph/done ] || exit 1; echo '{\"initialized\":true,\"index\":{\"state\":\"complete\"}}'; exit 0; fi\n"+
		"[ \"$CODEGRAPH_PPID_POLL_MS\" = 0 ] || exit 1\nsleep 0.6; : > .codegraph/codegraph.db; : > .codegraph/done")
	project := t.TempDir()

	if ok, err := RunCodegraphIndex(project, core.RunOpts{}); ok || !errors.Is(err, errCodegraphBuilding) {
		t.Fatalf("background build: ok=%v err=%v, want still building", ok, err)
	}
	if ok, err := codegraphIndexProject(project, core.RunOpts{}); err != nil || !ok {
		t.Fatalf("manual index: ok=%v err=%v", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "init\nstatus --json\n" {
		t.Fatalf("calls = %q, want one build", got)
	}
}

func TestRunCodegraphIndexSeesIndexWithCodegraphDirSet(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then echo '{\"initialized\":true,\"index\":{\"state\":\"complete\"}}'; exit 0; fi\n"+
		"[ \"$1\" = init ] || exit 1\nmkdir -p .codegraph\ntouch .codegraph/codegraph.db")
	t.Setenv("CODEGRAPH_DIR", ".custom-codegraph")
	project := t.TempDir()

	for call := 1; call <= 2; call++ {
		if ok, err := RunCodegraphIndex(project, core.RunOpts{}); err != nil || !ok {
			t.Fatalf("call %d: ok=%v err=%v", call, ok, err)
		}
	}
	if got := readCodegraphLog(t, log); got != "init\nstatus --json\n" {
		t.Fatalf("calls = %q, want init then health probe", got)
	}
}

func TestCodegraphBuildRunningUsesActivity(t *testing.T) {
	project := t.TempDir()
	dir := filepath.Join(project, ".codegraph")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "tokless-build.pid")
	if err := os.WriteFile(marker, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	if codegraphBuildRunning(project) {
		t.Fatal("crashed build treated as running")
	}
	if err := os.WriteFile(filepath.Join(dir, "codegraph.db-wal"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !codegraphBuildRunning(project) {
		t.Fatal("active build treated as stale")
	}
}

func TestOldFailedBuildBacksOffFromActivity(t *testing.T) {
	_, log := writeCodegraphIndexScript(t, "exit 1")
	project := t.TempDir()
	dir := filepath.Join(project, ".codegraph")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "tokless-build.pid")
	if err := os.WriteFile(marker, []byte("999999999"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "codegraph.db-wal"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := RunCodegraphIndex(project, core.RunOpts{}); ok || !errors.Is(err, errCodegraphBackoff) {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v, want backoff", ok, err)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("build ran during backoff: %v", err)
	}
}

func TestSlowStatusDoesNotRebuild(t *testing.T) {
	old := codegraphStatusTimeout
	codegraphStatusTimeout = 100 * time.Millisecond
	t.Cleanup(func() { codegraphStatusTimeout = old })
	_, log := writeCodegraphIndexScript(t, "if [ \"$1\" = status ]; then sleep 1; echo '{\"initialized\":true,\"index\":{\"state\":\"complete\"}}'; exit 0; fi\nexit 1")
	project := t.TempDir()
	dir := filepath.Join(project, ".codegraph")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "codegraph.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := RunCodegraphIndex(project, core.RunOpts{}); ok || !errors.Is(err, errCodegraphStatusPending) {
		t.Fatalf("RunCodegraphIndex: ok=%v err=%v, want pending", ok, err)
	}
	if got := readCodegraphLog(t, log); got != "status --json\n" {
		t.Fatalf("calls = %q, want only status", got)
	}
}

func TestWSLIndexDir(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("WSL is linux only")
	}
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	if got := codegraphIndexDir("/mnt/c/tokless-missing-project"); got != ".codegraph-wsl" {
		t.Fatalf("WSL index dir = %q", got)
	}
}
