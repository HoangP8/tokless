package util

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCappedBufferTruncatesAndDrains(t *testing.T) {
	var b CappedBuffer
	chunk := []byte(strings.Repeat("x", 1<<20))
	for i := 0; i < 15; i++ { // 15 MiB total, cap is 10 MiB
		n, err := b.Write(chunk)
		if err != nil || n != len(chunk) {
			t.Fatalf("write %d: n=%d err=%v, want full consume", i, n, err)
		}
	}
	got := b.String()
	if !strings.HasSuffix(got, "[tokless: output truncated at 10 MiB]") {
		t.Fatal("missing truncation marker")
	}
	if len(got) > maxCaptureBytes+64 {
		t.Fatalf("captured %d bytes, cap %d", len(got), maxCaptureBytes)
	}
}

func TestCappedBufferUnderCapUnchanged(t *testing.T) {
	var b CappedBuffer
	if _, err := b.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != "hello\n" {
		t.Fatalf("got %q", got)
	}
}

// TestCappedCombinedOutputRealChild re-runs this test binary as a child that
// writes past the cap to both streams, then exits 0 or 3 as TOKLESS_CAP_CHILD says.
func TestCappedCombinedOutputRealChild(t *testing.T) {
	if mode := os.Getenv("TOKLESS_CAP_CHILD"); mode != "" {
		chunk := strings.Repeat("x", 1<<20)
		for i := 0; i < 12; i++ { // 12 MiB per stream, cap is 10 MiB
			os.Stdout.WriteString(chunk)
			os.Stderr.WriteString(chunk)
		}
		if mode == "fail" {
			os.Exit(3)
		}
		os.Exit(0)
	}
	run := func(mode string) ([]byte, error) {
		c := exec.Command(os.Args[0], "-test.run=^TestCappedCombinedOutputRealChild$")
		c.Env = append(os.Environ(), "TOKLESS_CAP_CHILD="+mode)
		return CappedCombinedOutput(c)
	}
	const marker = "\n[tokless: output truncated at 10 MiB]"
	out, err := run("ok")
	if s := string(out); err != nil || !strings.HasSuffix(s, marker) || len(s)-len(marker) != maxCaptureBytes {
		t.Fatalf("ok: err=%v len=%d, want exit 0, %d capped bytes, marker", err, len(s), maxCaptureBytes)
	}
	_, err = run("fail")
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("fail: err=%v, want *exec.ExitError with code 3", err)
	}
}
