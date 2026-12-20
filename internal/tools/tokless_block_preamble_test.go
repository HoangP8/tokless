package tools

import (
	"os"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestStripIndexPreambleKeepsUserText(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	path := InstructionPath("claude")
	user := "# Agent Instructions\n\nMy own notes about Response Style.\n"
	if err := util.WriteFile(path, user); err != nil {
		t.Fatal(err)
	}
	if !WriteOwner("claude", "principles") || !WriteOwner("claude", "caveman") {
		t.Fatal("WriteOwner failed")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "My own notes about Response Style.") {
		t.Fatalf("user text lost on write:\n%s", raw)
	}
	if err := RemoveOwnerSafe("claude", "caveman"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveOwnerSafe("claude", "principles"); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != user {
		t.Fatalf("got %q, want %q", raw, user)
	}
}

func TestStripIndexPreambleRemovesExactManagedOverview(t *testing.T) {
	util.SetHomeOverride(t.TempDir())
	t.Cleanup(func() { util.SetHomeOverride("") })
	path := InstructionPath("claude")
	body := util.ToklessAgentBody([]string{"principles", "caveman"}) + "\n"
	if err := util.WriteFile(path, "# Mine\n\nkeep me\n\n"+body); err != nil {
		t.Fatal(err)
	}
	if err := RemoveOwnerSafe("claude", "caveman"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveOwnerSafe("claude", "principles"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), "# Mine\n\nkeep me\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
