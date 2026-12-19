package commands

import (
	"bytes"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

// A server ignoring stdin EOF must be force-killed after the grace period,
// not hang session teardown forever.
func TestWaitExitGraceKillsHungServer(t *testing.T) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "ping -n 30 127.0.0.1 >nul")
	} else {
		cmd = exec.Command("sh", "-c", "sleep 30")
	}
	util.PrepareCommandForTreeKill(cmd)
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	prev := mcpShutdownGrace
	mcpShutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { mcpShutdownGrace = prev })
	start := time.Now()
	_ = waitExitGrace(cmd)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("shutdown took %v; grace kill did not bound it", elapsed)
	}
}

// The unbounded proxy path (no tool policy) must apply the same
// grace-then-kill when the client input reaches EOF and the server
// ignores it.
func TestUnboundedMcpProxyKillsHungServerAfterEOF(t *testing.T) {
	prev := mcpShutdownGrace
	mcpShutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { mcpShutdownGrace = prev })
	path, argv := "sh", []string{"sh", "-c", "sleep 30"}
	if runtime.GOOS == "windows" {
		path, argv = "cmd", []string{"cmd", "/c", "ping -n 30 127.0.0.1 >nul"}
	}
	var output bytes.Buffer
	start := time.Now()
	_ = runMcpProxyIO("", path, argv, nil, strings.NewReader(""), &output, io.Discard, "")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("unbounded shutdown took %v; grace kill did not bound it", elapsed)
	}
}

// The bounded proxy (tool allowlist) must apply the same grace-then-kill:
// a server ignoring stdin EOF keeps stdout open, so its stdout scan never ends.
func TestBoundedMcpProxyKillsHungServerAfterEOF(t *testing.T) {
	prev := mcpShutdownGrace
	mcpShutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { mcpShutdownGrace = prev })
	path, argv := "sh", []string{"sh", "-c", "sleep 30"}
	if runtime.GOOS == "windows" {
		path, argv = "cmd", []string{"cmd", "/c", "ping -n 30 127.0.0.1 >nul"}
	}
	var output bytes.Buffer
	start := time.Now()
	_ = runMcpProxyIO("", path, argv, nil, strings.NewReader(""), &output, io.Discard, "context-mode")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("bounded shutdown took %v; grace kill did not bound it", elapsed)
	}
}

// A descendant that leaves the process group keeps stdout open past the kill;
// the bounded proxy must still end the scan instead of waiting for it.
func TestBoundedMcpProxyEscapedDescendantNoHang(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	prev := mcpShutdownGrace
	mcpShutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { mcpShutdownGrace = prev })
	var output bytes.Buffer
	start := time.Now()
	_ = runMcpProxyIO("", "sh", []string{"sh", "-c", "setsid sleep 10 & sleep 30"}, nil, strings.NewReader(""), &output, io.Discard, "context-mode")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("bounded shutdown took %v with a descendant holding stdout", elapsed)
	}
}

// A descendant that leaves the process group keeps the pipes open past the
// tree kill; the unbounded proxy must still finish teardown instead of
// waiting for it in Wait.
func TestUnboundedMcpProxyEscapedDescendantNoHang(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	prev := mcpShutdownGrace
	mcpShutdownGrace = 200 * time.Millisecond
	t.Cleanup(func() { mcpShutdownGrace = prev })
	var output bytes.Buffer
	start := time.Now()
	_ = runMcpProxyIO("", "sh", []string{"sh", "-c", "setsid sleep 10 & sleep 30"}, nil, strings.NewReader(""), &output, io.Discard, "")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("unbounded shutdown took %v with a descendant holding the pipes", elapsed)
	}
}

// slowWriter delays every Write, modelling an MCP client that stalls
// reading while the server exits with output still in the pipe.
type slowWriter struct {
	delay time.Duration
	n     atomic.Int64
}

func (w *slowWriter) Write(p []byte) (int, error) {
	time.Sleep(w.delay)
	w.n.Add(int64(len(p)))
	return len(p), nil
}

// The unbounded path must not Wait before the stdout copy completes:
// Wait closes the pipe after observing exit, silently truncating output
// still draining to a slow consumer (exit code stayed 0).
func TestUnboundedMcpProxySlowConsumerNoTruncation(t *testing.T) {
	// Input EOF is immediate, so the shutdown grace would otherwise
	// include payload startup (PowerShell on Windows) plus the slow
	// drain and expire before the copy completes. This test proves
	// no truncation while draining; the grace bound itself is
	// covered by the hung-server tests above.
	prev := mcpShutdownGrace
	mcpShutdownGrace = 30 * time.Second
	t.Cleanup(func() { mcpShutdownGrace = prev })
	const total = 2_000_000
	path, argv := "sh", []string{"sh", "-c", "head -c 2000000 /dev/zero"}
	if runtime.GOOS == "windows" {
		path, argv = "powershell", []string{"powershell", "-NoProfile", "-Command", "[Console]::Out.Write('x' * 2000000)"}
	}
	// 20ms per 32KiB copy chunk drains in ~1.3s: past the old 1s
	// WaitDelay that truncated.
	output := &slowWriter{delay: 20 * time.Millisecond}
	code := runMcpProxyIO("", path, argv, nil, strings.NewReader(""), output, io.Discard, "")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := output.n.Load(); got != total {
		t.Fatalf("slow consumer received %d bytes, want %d (truncated)", got, total)
	}
}
