package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// Plain and ### notes after a section written by an older release survive the
// regeneration that an update performs.
func TestTailNotesAfterReleasedOlderSectionSurvive(t *testing.T) {
	owners := []string{"caveman", "codegraph", "projectmem"}
	texts := util.ManagedSectionTexts("projectmem")
	if len(texts) < 2 {
		t.Fatal("no released older projectmem text")
	}
	for _, older := range texts[1:] {
		setupHome(t)
		path := filepath.Join(util.Home(), ".codex", "AGENTS.md")
		_ = util.EnsureDir(filepath.Dir(path))
		old := strings.Replace(util.ToklessAgentBody(owners), texts[0], older, 1)
		if old == util.ToklessAgentBody(owners) {
			t.Fatal("older projectmem text not substituted")
		}
		_ = util.WriteFile(path, old+"\n\nplain reminder\n\n### My Notes\nkeep\n")

		writeOwnerAtPath(path, "codegraph")
		body, _ := os.ReadFile(path)
		s := string(body)
		if !strings.Contains(s, "plain reminder") || !strings.Contains(s, "### My Notes\nkeep") {
			t.Fatalf("notes after older section lost:\n%s", s)
		}
		if !strings.Contains(s, util.ToklessAgentBody(owners)) || strings.Count(s, util.SectionsByOwner["projectmem"]) != 1 {
			t.Fatalf("older section not replaced exactly once:\n%s", s)
		}
	}
}
