package util

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// sleepingRtk writes a fake rtk whose --version hangs for about 5s.
func sleepingRtk(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		fake := filepath.Join(dir, "rtk.bat")
		if err := os.WriteFile(fake, []byte("@echo off\r\nping -n 6 127.0.0.1 >nul || exit /b 1\r\necho rtk 1.0.0\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return fake
	}
	fake := filepath.Join(dir, "rtk")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep 5 && echo rtk 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return fake
}

// A hung --version probe must not hang the caller.
func TestBinaryHealthyTimesOut(t *testing.T) {
	fake := sleepingRtk(t)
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

// ResolveRtkBin runs on every shell command, so its probe uses the tight bound.
func TestResolveRtkBinProbeTimesOut(t *testing.T) {
	fake := sleepingRtk(t)
	t.Setenv("PATH", filepath.Dir(fake)+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldHome := homeOverride
	homeOverride = t.TempDir()
	t.Cleanup(func() { homeOverride = oldHome })
	t.Setenv("LOCALAPPDATA", t.TempDir())
	prev := rtkProbeTimeout
	rtkProbeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { rtkProbeTimeout = prev })
	start := time.Now()
	ResolveRtkBin()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("ResolveRtkBin took %v; probe timeout did not bound it", elapsed)
	}
}

// The rewrite hook skips the probe: a hung PATH rtk comes back at once and the
// rewrite call's own timeout bounds it. ResolveRtkBin still keeps it for installers.
func TestResolveRtkBinFastSkipsProbe(t *testing.T) {
	fake := sleepingRtk(t)
	t.Setenv("PATH", filepath.Dir(fake)+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldHome := homeOverride
	homeOverride = t.TempDir()
	t.Cleanup(func() { homeOverride = oldHome })
	t.Setenv("LOCALAPPDATA", t.TempDir())
	prev := rtkProbeTimeout
	rtkProbeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { rtkProbeTimeout = prev })
	if got := ResolveRtkBinFast(); !sameFile(got, fake) {
		t.Fatalf("ResolveRtkBinFast = %q, want unprobed PATH rtk %q", got, fake)
	}
	if ResolveRtkBin() == "" {
		t.Fatal("ResolveRtkBin dropped a slow rtk; installers would treat it as missing")
	}
}

// healthyRtkIn writes a fake rtk into dir whose --version answers at once.
func healthyRtkIn(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		fake := filepath.Join(dir, "rtk.bat")
		if err := os.WriteFile(fake, []byte("@echo off\r\necho rtk 1.0.0\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return fake
	}
	fake := filepath.Join(dir, "rtk")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho rtk 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return fake
}

// With no rtk on PATH, the rewrite hook still finds the install-dir rtk.
func TestResolveRtkBinFastFallsBackToInstallDir(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	oldHome := homeOverride
	homeOverride = t.TempDir()
	t.Cleanup(func() { homeOverride = oldHome })
	t.Setenv("LOCALAPPDATA", t.TempDir())
	want := healthyRtkIn(t, RtkInstallDirs()[0])
	if got := ResolveRtkBinFast(); !sameFile(got, want) {
		t.Fatalf("ResolveRtkBinFast = %q, want install-dir rtk %q", got, want)
	}
}
