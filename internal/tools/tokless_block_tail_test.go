package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestTailNotesSurviveWireAndUnwire(t *testing.T) {
	setupHome(t)
	path := filepath.Join(util.Home(), ".codex", "AGENTS.md")
	_ = util.EnsureDir(filepath.Dir(path))

	writeOwnerAtPath(path, "caveman")
	raw, _ := os.ReadFile(path)
	_ = util.WriteFile(path, string(raw)+"\n## My Notes\nkeep this forever\n")

	// Wire another owner: notes after the managed block must survive.
	writeOwnerAtPath(path, "ponytail")
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "## My Notes\nkeep this forever") {
		t.Fatalf("tail notes lost on wire:\n%s", after)
	}

	// Unwire everything: file must remain with the notes, not be deleted.
	removeOwnerAtPath(path, "ponytail")
	removeOwnerAtPath(path, "caveman")
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("file deleted despite user tail: %v", err)
	}
	if !strings.Contains(string(after), "## My Notes\nkeep this forever") {
		t.Fatalf("tail notes lost on unwire:\n%s", after)
	}
	if strings.Contains(string(after), util.SectionsByOwner["caveman"]) {
		t.Fatalf("caveman section remains:\n%s", after)
	}
}

func TestPlainTailTextSurvivesWire(t *testing.T) {
	setupHome(t)
	path := filepath.Join(util.Home(), ".codex", "AGENTS.md")
	_ = util.EnsureDir(filepath.Dir(path))

	writeOwnerAtPath(path, "caveman")
	raw, _ := os.ReadFile(path)
	_ = util.WriteFile(path, string(raw)+"\nplain user reminder\n")

	writeOwnerAtPath(path, "ponytail")
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "plain user reminder") {
		t.Fatalf("plain tail text lost:\n%s", after)
	}
}

func TestUserStyleSectionSurvives(t *testing.T) {
	setupHome(t)
	path := filepath.Join(util.Home(), ".codex", "AGENTS.md")
	_ = util.EnsureDir(filepath.Dir(path))
	_ = util.WriteFile(path, "# User notes\n\n## Style\nmy own style rules\n\n## Process Noise\nmy own section\n")

	writeOwnerAtPath(path, "context-mode")
	after, _ := os.ReadFile(path)
	body := string(after)
	if !strings.Contains(body, "## Style\nmy own style rules") {
		t.Fatalf("user ## Style section claimed/deleted:\n%s", body)
	}
	if !strings.Contains(body, "## Process Noise\nmy own section") {
		t.Fatalf("user ## Process Noise section deleted:\n%s", body)
	}
	if hasOwnerAtPath(path, "caveman") {
		t.Fatalf("user ## Style counted as caveman owner:\n%s", body)
	}
}

func TestExactLegacySectionStillClaimed(t *testing.T) {
	setupHome(t)
	path := filepath.Join(util.Home(), ".codex", "AGENTS.md")
	_ = util.EnsureDir(filepath.Dir(path))
	legacy := strings.Replace(util.ManagedSectionText("caveman"), util.SectionsByOwner["caveman"], "## Style", 1)
	_ = util.WriteFile(path, legacy+"\n\n## My Notes\nkeep\n")

	writeOwnerAtPath(path, "ponytail")
	after, _ := os.ReadFile(path)
	body := string(after)
	if strings.Contains(body, "\n## Style\n") {
		t.Fatalf("exact legacy section not migrated:\n%s", body)
	}
	if !strings.Contains(body, util.SectionsByOwner["caveman"]) || !strings.Contains(body, "## My Notes\nkeep") {
		t.Fatalf("migration lost content:\n%s", body)
	}
}

func TestCRLFPreserved(t *testing.T) {
	setupHome(t)
	path := filepath.Join(util.Home(), ".codex", "AGENTS.md")
	_ = util.EnsureDir(filepath.Dir(path))

	writeOwnerAtPath(path, "caveman")
	raw, _ := os.ReadFile(path)
	crlf := strings.ReplaceAll(string(raw), "\n", "\r\n") + "\r\n## My Notes\r\nkeep\r\n"
	_ = util.WriteFile(path, crlf)

	writeOwnerAtPath(path, "ponytail")
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "\r\n") || strings.Contains(strings.ReplaceAll(string(after), "\r\n", ""), "\n") {
		t.Fatalf("CRLF not preserved:\n%q", after)
	}
	if !strings.Contains(string(after), "## My Notes\r\nkeep") {
		t.Fatalf("CRLF tail lost:\n%q", after)
	}
}
