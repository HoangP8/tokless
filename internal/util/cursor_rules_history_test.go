package util

import (
	"os"
	"path/filepath"
	"testing"
)

func staleCursorRule(t *testing.T, spec CursorProjectRuleSpec) string {
	t.Helper()
	contents := CursorProjectRuleContents(spec)
	if len(contents) < 2 {
		t.Skipf("no historical rendering for %s", spec.Owner)
	}
	return contents[len(contents)-1]
}

func codegraphRuleSpec(t *testing.T) CursorProjectRuleSpec {
	t.Helper()
	for _, spec := range CursorProjectRuleSpecs() {
		if spec.Owner == "codegraph" {
			return spec
		}
	}
	t.Fatal("codegraph spec missing")
	return CursorProjectRuleSpec{}
}

// A rule file rendered by an older release must be updated to the current
// rendering on install, not skipped forever because the file exists.
func TestInstallCursorProjectRulesUpdatesStaleRendering(t *testing.T) {
	spec := codegraphRuleSpec(t)
	stale := staleCursorRule(t, spec)
	workspace := t.TempDir()
	rulesDir := filepath.Join(workspace, ".cursor", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rulesDir, spec.Filename)
	if err := os.WriteFile(path, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := InstallCursorProjectRules(workspace, false, nil); err != nil || !ok {
		t.Fatalf("install: ok=%v err=%v", ok, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != CursorProjectRuleContent(spec) {
		t.Fatalf("stale rule not updated:\n%s", got)
	}
}

// A stale rendering must also be removed when its owner is deselected, and a
// same-named file with unknown content must be left alone in both directions.
func TestInstallCursorProjectRulesRemovesStaleRenderingOnDeselect(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Cleanup(func() { SetHomeOverride("") })
	if err := SaveSelection("selected", []string{"principles"}); err != nil {
		t.Fatal(err)
	}
	spec := codegraphRuleSpec(t)
	stale := staleCursorRule(t, spec)
	workspace := t.TempDir()
	rulesDir := filepath.Join(workspace, ".cursor", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stalePath := filepath.Join(rulesDir, spec.Filename)
	if err := os.WriteFile(stalePath, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(rulesDir, "context-tools.mdc")
	if err := os.WriteFile(foreignPath, []byte("user authored"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := InstallCursorProjectRules(workspace, false, nil); err != nil || !ok {
		t.Fatalf("install: ok=%v err=%v", ok, err)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatal("stale deselected rule should be removed")
	}
	if got, err := os.ReadFile(foreignPath); err != nil || string(got) != "user authored" {
		t.Fatalf("foreign rule changed: %q, %v", got, err)
	}
}
