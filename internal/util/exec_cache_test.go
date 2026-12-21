package util

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFakeVersionBin(t *testing.T, dir, name, version string) string {
	t.Helper()
	var p string
	if runtime.GOOS == "windows" {
		p = filepath.Join(dir, name+".bat")
		if err := os.WriteFile(p, []byte("@echo off\r\necho "+name+" "+version+"\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		p = filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho "+name+" "+version+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func resetExecCaches(t *testing.T) {
	t.Helper()
	binaryHealthMu.Lock()
	binaryHealthMem = map[string]binaryHealthEntry{}
	binaryHealthMu.Unlock()
	whichMu.Lock()
	whichCache = map[string]string{}
	whichMu.Unlock()
	t.Cleanup(func() {
		binaryHealthMu.Lock()
		binaryHealthMem = map[string]binaryHealthEntry{}
		binaryHealthMu.Unlock()
		whichMu.Lock()
		whichCache = map[string]string{}
		whichMu.Unlock()
	})
}

// Second probe of an unchanged binary must come from cache: break the
// binary content without changing size+mtime is impossible, so instead
// poison the cache entry and confirm it is honoured, then touch mtime
// and confirm re-probe.
func TestBinaryHealthyCacheHonouredAndInvalidated(t *testing.T) {
	resetExecCaches(t)
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("TOKLESS_TEST", "")
	dir := t.TempDir()
	fake := writeFakeVersionBin(t, dir, "rtk", "1.2.3")
	if !BinaryHealthy(fake) {
		t.Fatal("healthy fake reported unhealthy")
	}
	// Poison mem+disk: cached false must be returned without spawning.
	info, err := os.Stat(fake)
	if err != nil {
		t.Fatal(err)
	}
	entry := binaryHealthEntry{Size: info.Size(), Mod: info.ModTime().UnixNano(), OK: false, Ts: time.Now().UnixMilli()}
	binaryHealthMu.Lock()
	binaryHealthMem[fake] = entry
	binaryHealthMu.Unlock()
	if BinaryHealthy(fake) {
		t.Fatal("cached entry not honoured")
	}
	// Mtime change invalidates: re-probe finds healthy again.
	later := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(fake, later, later); err != nil {
		t.Fatal(err)
	}
	if !BinaryHealthy(fake) {
		t.Fatal("mtime change did not invalidate cache")
	}
	// Disk cache persists for a fresh process (mem cleared).
	binaryHealthMu.Lock()
	binaryHealthMem = map[string]binaryHealthEntry{}
	binaryHealthMu.Unlock()
	disk := loadBinaryHealthDisk()
	if disk == nil || !disk[fake].OK {
		t.Fatalf("disk cache missing healthy entry: %v", disk)
	}
	if !BinaryHealthy(fake) {
		t.Fatal("disk-cached healthy not honoured")
	}
}

func TestWhichCacheInvalidatesOnPathChange(t *testing.T) {
	resetExecCaches(t)
	dir := t.TempDir()
	fake := writeFakeVersionBin(t, dir, "tokless-which-probe", "1.0.0")
	name := "tokless-which-probe"
	t.Setenv("PATH", dir)
	if got := Which(name); !strings.EqualFold(got, fake) {
		t.Fatalf("Which = %q, want %q", got, fake)
	}
	t.Setenv("PATH", t.TempDir())
	if got := Which(name); got != "" {
		t.Fatalf("Which after PATH change = %q, want empty", got)
	}
}

// A probe killed by its timeout must not be cached: the same binary is
// healthy under a looser bound, and a cached false would poison both
// the tight ResolveRtkBin probe and BinaryHealthy for the whole TTL.
func TestBinaryHealthyTimeoutNotCached(t *testing.T) {
	resetExecCaches(t)
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("TOKLESS_TEST", "")
	dir := t.TempDir()
	var fake string
	if runtime.GOOS == "windows" {
		fake = filepath.Join(dir, "slowrtk.bat")
		if err := os.WriteFile(fake, []byte("@echo off\r\nping -n 2 127.0.0.1 >nul\r\necho rtk 1.0.0\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		fake = filepath.Join(dir, "slowrtk")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\nsleep 1\necho rtk 1.0.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if binaryHealthyWithin(fake, 100*time.Millisecond) {
		t.Fatal("timed-out probe reported healthy")
	}
	binaryHealthMu.Lock()
	_, cached := binaryHealthMem[fake]
	binaryHealthMu.Unlock()
	if cached {
		t.Fatal("timed-out probe was cached in memory")
	}
	if disk := loadBinaryHealthDisk(); disk != nil {
		if _, ok := disk[fake]; ok {
			t.Fatal("timed-out probe was cached on disk")
		}
	}
	if !binaryHealthyWithin(fake, 10*time.Second) {
		t.Fatal("slow-but-healthy binary reported unhealthy under looser bound")
	}
}

// Which cache key must include IsWin and PATHEXT: both select the
// PATHEXT filtering, so a result cached under one mode/snapshot must
// never be served under another.
func TestWhichCacheKeyIncludesIsWinAndPathExt(t *testing.T) {
	resetExecCaches(t)
	origIsWin := IsWin
	t.Cleanup(func() { IsWin = origIsWin })
	dir := t.TempDir()
	exe := filepath.Join(dir, "tokless-which-win.exe")
	if err := os.WriteFile(exe, []byte("dummy"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("PATHEXT", ".EXE")
	IsWin = false
	if got := Which("tokless-which-win"); got != "" {
		t.Fatalf("unix-mode Which = %q, want empty (no bare binary)", got)
	}
	IsWin = true
	if got := Which("tokless-which-win"); !strings.EqualFold(got, exe) {
		t.Fatalf("windows-mode Which = %q, want %q (stale unix cache?)", got, exe)
	}
	// PATHEXT filtering: .PS1 is not spawnable, so it must not match,
	// and changing PATHEXT must miss the cache.
	ps1 := filepath.Join(dir, "tokless-which-ps1.ps1")
	if err := os.WriteFile(ps1, []byte("dummy"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATHEXT", ".PS1;.EXE")
	if got := Which("tokless-which-ps1"); got != "" {
		t.Fatalf("Which matched non-executable PATHEXT entry: %q", got)
	}
	cmd := filepath.Join(dir, "tokless-which-ps1.cmd")
	if err := os.WriteFile(cmd, []byte("dummy"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATHEXT", ".CMD")
	if got := Which("tokless-which-ps1"); !strings.EqualFold(got, cmd) {
		t.Fatalf("Which after PATHEXT change = %q, want %q", got, cmd)
	}
}

func BenchmarkBinaryHealthyCached(b *testing.B) {
	dir := b.TempDir()
	SetHomeOverride(b.TempDir())
	defer SetHomeOverride("")
	b.Setenv("TOKLESS_TEST", "")
	// Reuse test helper shape without *testing.T.
	var fake string
	if runtime.GOOS == "windows" {
		fake = filepath.Join(dir, "rtk.bat")
		_ = os.WriteFile(fake, []byte("@echo off\r\necho rtk 1.2.3\r\n"), 0o644)
	} else {
		fake = filepath.Join(dir, "rtk")
		_ = os.WriteFile(fake, []byte("#!/bin/sh\necho rtk 1.2.3\n"), 0o755)
	}
	if !BinaryHealthy(fake) {
		b.Fatal("fake unhealthy")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !BinaryHealthy(fake) {
			b.Fatal("cached unhealthy")
		}
	}
}

func BenchmarkWhichCached(b *testing.B) {
	dir := b.TempDir()
	if runtime.GOOS == "windows" {
		_ = os.WriteFile(filepath.Join(dir, "probe.bat"), []byte("@echo off\r\n"), 0o644)
	} else {
		_ = os.WriteFile(filepath.Join(dir, "probe"), []byte("#!/bin/sh\n"), 0o755)
	}
	b.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if Which("probe") == "" {
		b.Fatal("probe not found")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Which("probe")
	}
}
