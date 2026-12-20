package util

import (
	"strings"
	"testing"
)

// Editing agent_instructions.md must add a snapshot of the new text to
// instructions_history/, so files written by this release stay recognized.
func TestCurrentInstructionsAreSnapshotted(t *testing.T) {
	entries, err := instructionsHistory.ReadDir("instructions_history")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, _ := instructionsHistory.ReadFile("instructions_history/" + e.Name())
		if strings.ReplaceAll(string(raw), "\r\n", "\n") == normalizedAgentInstructions() {
			return
		}
	}
	t.Fatal("agent_instructions.md changed: copy it to instructions_history/<next-version>.md")
}
