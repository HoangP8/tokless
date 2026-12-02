package agents

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func TestOpenCodeAgentManifestHasFallback(t *testing.T) {
	// Register all agents before testing
	Register()
	
	// Test that the opencode agent manifest has the correct FallbackAgentID
	opencode := core.GetAgent("opencode")
	if opencode == nil {
		t.Fatal("opencode agent not found")
	}

	if opencode.FallbackAgentID != "opencode2" {
		t.Errorf("opencode.FallbackAgentID = %q, want %q", opencode.FallbackAgentID, "opencode2")
	}

	// Test that opencode2 does not have a fallback (it's the fallback target)
	opencode2 := core.GetAgent("opencode2")
	if opencode2 == nil {
		t.Fatal("opencode2 agent not found")
	}

	if opencode2.FallbackAgentID != "" {
		t.Errorf("opencode2.FallbackAgentID = %q, want empty string", opencode2.FallbackAgentID)
	}
}

func TestOpenCodeDetectionWithV2Only(t *testing.T) {
	// Register all agents before testing
	Register()
	
	// Save original PATH
	originalPATH := os.Getenv("PATH")
	t.Cleanup(func() { os.Setenv("PATH", originalPATH) })

	// Create a temp directory for our test binaries
	binDir := t.TempDir()

	// Create a mock opencode2 binary that reports version 2.x
	opencode2Bin := filepath.Join(binDir, "opencode2")
	script := "#!/bin/sh\necho opencode 2.0.6\n"
	if util.IsWin {
		opencode2Bin += ".bat"
		script = "@echo off\r\necho opencode 2.0.6\r\n"
	}
	if err := os.WriteFile(opencode2Bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Add our bin directory to PATH
	os.Setenv("PATH", binDir+string(os.PathListSeparator)+originalPATH)

	// Test opencode detection - should not detect as installed since v1 is not available
	opencode := core.GetAgent("opencode")
	if opencode == nil {
		t.Fatal("opencode agent not found")
	}

	detection := opencode.Detect()
	if detection.Installed {
		t.Error("opencode should not be detected as installed when only v2 is available")
	}

	// Test opencode2 detection - should detect as installed
	opencode2 := core.GetAgent("opencode2")
	if opencode2 == nil {
		t.Fatal("opencode2 agent not found")
	}

	detection2 := opencode2.Detect()
	if !detection2.Installed {
		t.Error("opencode2 should be detected as installed")
	}
}

func TestOpenCodeDetectionWithV1Available(t *testing.T) {
	// Register all agents before testing
	Register()
	
	// Save original PATH
	originalPATH := os.Getenv("PATH")
	t.Cleanup(func() { os.Setenv("PATH", originalPATH) })

	// Create a temp directory for our test binaries
	binDir := t.TempDir()

	// Create a mock opencode v1 binary that reports version 1.x
	opencodeBin := filepath.Join(binDir, "opencode")
	script := "#!/bin/sh\necho opencode 1.2.3\n"
	if util.IsWin {
		opencodeBin += ".bat"
		script = "@echo off\r\necho opencode 1.2.3\r\n"
	}
	if err := os.WriteFile(opencodeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Also create opencode2 binary
	opencode2Bin := filepath.Join(binDir, "opencode2")
	script2 := "#!/bin/sh\necho opencode 2.0.6\n"
	if util.IsWin {
		opencode2Bin += ".bat"
		script2 = "@echo off\r\necho opencode 2.0.6\r\n"
	}
	if err := os.WriteFile(opencode2Bin, []byte(script2), 0o755); err != nil {
		t.Fatal(err)
	}

	// Add our bin directory to PATH
	os.Setenv("PATH", binDir+string(os.PathListSeparator)+originalPATH)

	// Test opencode detection - should detect as installed since v1 is available
	opencode := core.GetAgent("opencode")
	if opencode == nil {
		t.Fatal("opencode agent not found")
	}

	detection := opencode.Detect()
	if !detection.Installed {
		t.Error("opencode should be detected as installed when v1 is available")
	}
	if detection.Source != "cli" {
		t.Errorf("opencode detection source = %q, want 'cli'", detection.Source)
	}

	// Test opencode2 detection - should also detect as installed
	opencode2 := core.GetAgent("opencode2")
	if opencode2 == nil {
		t.Fatal("opencode2 agent not found")
	}

	detection2 := opencode2.Detect()
	if !detection2.Installed {
		t.Error("opencode2 should be detected as installed")
	}
}

func TestOpenCodeMajorVersions(t *testing.T) {
	// Test the helper function used in detection
	testCases := []struct {
		version string
		want    int
	}{
		{"1.18.35", 1},
		{"opencode v1.2.3\n", 1},
		{"opencode v2.0.6\n", 2},
		{"opencode 2.0.0-beta.1", 2},
		{"unknown", 0},
		{"", 0},
	}

	for _, tc := range testCases {
		bin := filepath.Join(t.TempDir(), "opencode")
		if util.IsWin {
			bin += ".bat"
		}
		script := "#!/bin/sh\nprintf '%s' '" + tc.version + "'\n"
		if util.IsWin {
			script = "@echo off\r\nprintf '%s' '" + tc.version + "'\r\n"
		}
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := OpenCodeMajorVersion(bin); got != tc.want {
			t.Errorf("OpenCodeMajorVersion(%q) = %d, want %d", tc.version, got, tc.want)
		}
	}
}