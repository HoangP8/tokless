package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// Every wired instruction agent needs verify+unwire, else update resync
// orphans blocks that disable can never remove.
func TestInstructionToolsHaveVerifyAndUnwireForEveryWire(t *testing.T) {
	for _, tool := range []*core.ToolManifest{caveman, ponytail} {
		for agent := range tool.WireFor {
			if _, ok := tool.VerifyFor[agent]; !ok {
				t.Errorf("%s wire %s has no verify", tool.ID, agent)
			}
			if _, ok := tool.UnwireFor[agent]; !ok {
				t.Errorf("%s wire %s has no unwire", tool.ID, agent)
			}
		}
	}
}

// Kilo unwire restores the user's foreign rtk.ts displaced at wire time.
func TestKiloRtkUnwireRestoresForeignBackup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KILO_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugin")
	if err := os.MkdirAll(plugins, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(plugins, "rtk.ts")
	if err := os.WriteFile(path, []byte("// "+kiloRtkMarker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".foreign-backup", []byte("// user plugin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := kiloRtkUnwire(core.RunOpts{}); !ok || err != nil {
		t.Fatalf("unwire = %v, %v", ok, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "user plugin") {
		t.Fatalf("foreign rtk.ts not restored: %q %v", raw, err)
	}
}

// Verify must be pure: it must not rewrite antigravity settings.
func TestCodegraphVerifyExtrasDoesNotMutate(t *testing.T) {
	home := t.TempDir()
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	settings := filepath.Join(home, ".gemini", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"tokless index --auto antigravity-ide"}]}]}}`
	if err := os.WriteFile(settings, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = codegraphVerifyExtras("antigravity")
	raw, err := os.ReadFile(settings)
	if err != nil || string(raw) != body {
		t.Fatalf("verify mutated settings: %q %v", raw, err)
	}
}
