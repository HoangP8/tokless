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
		if err := os.WriteFile(fake, []byte("@echo off\r\nping -n 6 127.0.0.1 >nul\r\necho rtk 1.0.0\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return fake
	}
	fake := filepath.Join(dir, "rtk")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep 5\necho rtk 1.0.0\n"), 0o755); err != nil {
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

// The rewrite hook fails open after one probe; installers still get a slow rtk.
func TestResolveRtkBinFastFailsOpenOnHang(t *testing.T) {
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
	if got := ResolveRtkBinFast(); got != "" {
		t.Fatalf("hung rtk resolved to %q, want \"\"", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("ResolveRtkBinFast took %v; probe timeout did not bound it", elapsed)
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

// A hung PATH rtk fails over to a healthy install-dir rtk, not to the hung one.
func TestResolveRtkBinFastPrefersHealthyInstallDir(t *testing.T) {
	hung := sleepingRtk(t)
	t.Setenv("PATH", filepath.Dir(hung)+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldHome := homeOverride
	homeOverride = t.TempDir()
	t.Cleanup(func() { homeOverride = oldHome })
	t.Setenv("LOCALAPPDATA", t.TempDir())
	prev := rtkProbeTimeout
	rtkProbeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { rtkProbeTimeout = prev })
	want := healthyRtkIn(t, RtkInstallDirs()[0])
	if got := ResolveRtkBinFast(); !sameFile(got, want) {
		t.Fatalf("ResolveRtkBinFast = %q, want install-dir rtk %q", got, want)
	}
}

// A PATH symlink to the hung install-dir rtk is the same file: fail open.
func TestResolveRtkBinFastSymlinkToHungRtk(t *testing.T) {
	hung := sleepingRtk(t)
	oldHome := homeOverride
	homeOverride = t.TempDir()
	t.Cleanup(func() { homeOverride = oldHome })
	t.Setenv("LOCALAPPDATA", t.TempDir())
	prev := rtkProbeTimeout
	rtkProbeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { rtkProbeTimeout = prev })
	installDir := RtkInstallDirs()[0]
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(installDir, filepath.Base(hung))
	if err := os.Rename(hung, target); err != nil {
		t.Fatal(err)
	}
	pathDir := t.TempDir()
	if err := os.Symlink(target, filepath.Join(pathDir, filepath.Base(target))); err != nil {
		t.Skip("symlinks unsupported: ", err)
	}
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := ResolveRtkBinFast(); got != "" {
		t.Fatalf("symlink to hung rtk resolved to %q, want \"\"", got)
	}
}
