package util

import (
	"strings"
	"testing"
)

func TestCappedBufferTruncatesAndDrains(t *testing.T) {
	var b cappedBuffer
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
	var b cappedBuffer
	if _, err := b.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != "hello\n" {
		t.Fatalf("got %q", got)
	}
}
