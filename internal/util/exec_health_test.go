package util

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// A hung --version probe must not hang the caller: ResolveRtkBin runs in
// the per-shell-command hot path.
func TestBinaryHealthyTimesOut(t *testing.T) {
	dir := t.TempDir()
	var fake string
	if runtime.GOOS == "windows" {
		fake = filepath.Join(dir, "rtk.bat")
		if err := os.WriteFile(fake, []byte("@echo off\r\nping -n 6 127.0.0.1 >nul\r\necho rtk 1.0.0\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		fake = filepath.Join(dir, "rtk")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep 5\necho rtk 1.0.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prev := binaryHealthyTimeout
	binaryHealthyTimeout = 100 * time.Millisecond
	t.Cleanup(func() { binaryHealthyTimeout = prev })
	start := time.Now()
	if BinaryHealthy(fake) {
		t.Fatal("hung binary reported healthy")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("probe took %v; timeout did not bound it", elapsed)
	}
}
