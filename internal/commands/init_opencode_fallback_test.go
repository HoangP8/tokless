package commands_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/commands"
	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

func TestInitAgentFallbackGeneric(t *testing.T) {
	// Register agents and tools
	agents.Register()
	tools.Register()
	
	// Set up test environment
	home := t.TempDir()
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	chdirTemp(t)

	// Install only opencode2, not opencode v1
	seedAgentInstalled(t, "opencode2")

	// Run init with opencode requested - should fallback to opencode2
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"opencode"}, // Requesting opencode but only opencode2 is installed
		Tools:  []string{"principles"}, // Specify a tool to wire
	})

	// Should succeed (0) since fallback should work
	if code != 0 {
		t.Fatalf("RunInit with opencode fallback returned %d, want 0", code)
	}

	// Verify that opencode2 instructions were wired (indicating fallback worked)
	opencode2InstrPath := util.OpenCodePathsV2().Instructions
	if _, err := os.Stat(opencode2InstrPath); os.IsNotExist(err) {
		t.Errorf("Expected opencode2 instructions to be created at %s, but it doesn't exist", opencode2InstrPath)
	}
}

func TestInitAgentFallbackDualInstallPrefersPrimary(t *testing.T) {
	// Register agents and tools
	agents.Register()
	tools.Register()
	
	// Set up test environment
	home := t.TempDir()
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	chdirTemp(t)

	// Install both opencode v1 and opencode2
	seedAgentInstalled(t, "opencode")
	seedAgentInstalled(t, "opencode2")

	// Run init with opencode requested - should use opencode v1 (no fallback needed)
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"opencode"}, // Requesting opencode when both are available
		Tools:  []string{"principles"}, // Specify a tool to wire
	})

	// Should succeed
	if code != 0 {
		t.Fatalf("RunInit returned %d, want 0", code)
	}

	// Verify that opencode v1 instructions were wired (not opencode2)
	opencodeInstrPath := util.OpenCodePathsResolved().Instructions
	if _, err := os.Stat(opencodeInstrPath); os.IsNotExist(err) {
		t.Errorf("Expected opencode instructions to be created at %s, but it doesn't exist", opencodeInstrPath)
	}
}

func TestInitAgentFallbackDeduplication(t *testing.T) {
	// Register agents and tools
	agents.Register()
	tools.Register()
	
	// Set up test environment
	home := t.TempDir()
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	chdirTemp(t)

	// Install only opencode2 (no v1)
	seedAgentInstalled(t, "opencode2")

	// Run init with both opencode and opencode2 requested - should deduplicate
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"opencode", "opencode2"}, // Both requested but only opencode2 available
		Tools:  []string{"principles"}, // Specify a tool to wire
	})

	// Should succeed (tests deduplication logic)
	if code != 0 {
		t.Fatalf("RunInit with deduplication returned %d, want 0", code)
	}

	// Verify that opencode2 instructions were wired (deduplication works)
	opencode2InstrPath := util.OpenCodePathsV2().Instructions
	if _, err := os.Stat(opencode2InstrPath); os.IsNotExist(err) {
		t.Errorf("Expected opencode2 instructions to be created at %s, but it doesn't exist", opencode2InstrPath)
	}
}

func TestInitAgentFallbackReverseOrderDeduplication(t *testing.T) {
	// Register agents and tools
	agents.Register()
	tools.Register()
	
	// Set up test environment
	home := t.TempDir()
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	chdirTemp(t)

	// Install only opencode2 (no v1)
	seedAgentInstalled(t, "opencode2")

	// Run init with reverse order - should still deduplicate correctly
	code := commands.RunInit(commands.InitOptions{
		Agents: []string{"opencode2", "opencode"}, // Reverse order but only opencode2 available
		Tools:  []string{"principles"}, // Specify a tool to wire
	})

	// Should succeed (tests reverse-order deduplication logic)
	if code != 0 {
		t.Fatalf("RunInit with reverse-order deduplication returned %d, want 0", code)
	}
}