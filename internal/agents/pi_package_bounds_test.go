package agents

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

func TestPiInstallSourceBoundedByPackageTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake pi is a shell script")
	}
	setTestHome(t)
	t.Setenv("TOKLESS_TEST", "")
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if util.Which("pi") == "" {
		t.Fatal("fake pi not on PATH")
	}
	prev := piPackageTimeout
	piPackageTimeout = 200 * time.Millisecond
	t.Cleanup(func() { piPackageTimeout = prev })

	start := time.Now()
	if PiInstallSource("npm:slowpkg") {
		t.Fatal("install of a hung pi must fail")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("pi install not bounded: took %v", elapsed)
	}
}

func TestPiRunTimeoutKillsHungProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake pi is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	prev := piPackageTimeout
	piPackageTimeout = 200 * time.Millisecond
	t.Cleanup(func() { piPackageTimeout = prev })

	start := time.Now()
	r := piRun("install", "npm:slowpkg")
	if r.Code == 0 {
		t.Fatal("hung pi reported success")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("pi run not bounded: took %v", elapsed)
	}
}
