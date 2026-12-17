package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestHasOwnerRequiresManagedContent(t *testing.T) {
	if hasOwnerInRaw("## Style\n\nmy own style notes\n", "caveman") {
		t.Fatal("user ## Style section reported as caveman owner")
	}
	if hasOwnerInRaw(util.SectionsByOwner["caveman"]+"\n\ngutted\n", "caveman") {
		t.Fatal("heading-only caveman block reported healthy")
	}
	body := util.ToklessAgentBody([]string{"caveman"})
	if !hasOwnerInRaw(body, "caveman") {
		t.Fatal("exact managed body not recognised")
	}
	if !hasOwnerInRaw(body+"\n## My Notes\n\nkeep\n", "caveman") {
		t.Fatal("managed body with user tail not recognised")
	}
	legacy := strings.Replace(util.ManagedSectionText("caveman"),
		util.SectionsByOwner["caveman"], "## Style", 1)
	if !hasOwnerInRaw(legacy+"\n", "caveman") {
		t.Fatal("exact legacy section not recognised")
	}
}

func TestPiRtkExtensionValidRequiresExactContent(t *testing.T) {
	// Hermetic on a clean machine (no tokless installed): sandboxed home
	// (TOKLESS_TEST=1 via setupHome), empty PATH, and a pinned persisted
	// executable, so ToklessPersistedAbs never depends on the host install.
	setupHome(t)
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	util.PinToklessPersisted(filepath.Join(dir, "tokless"))
	t.Cleanup(func() { util.PinToklessPersisted("") })
	ext := filepath.Join(dir, "extensions", "rtk.ts")
	if err := os.MkdirAll(filepath.Dir(ext), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ext, []byte("// foreign rtk extension\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if piRtkExtensionValid() {
		t.Fatal("foreign rtk.ts reported valid")
	}
	if !writePiRtkExtension(ext) || !piRtkExtensionValid() {
		t.Fatal("written extension not valid")
	}
	// Exact content includes the executable path: an extension written by
	// a previous install location (stale path) does not verify.
	stale := fmt.Sprintf(piRtkExtension, strconv.Quote(filepath.Join(dir, "old", "tokless")))
	if err := os.WriteFile(ext, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	if piRtkExtensionValid() {
		t.Fatal("stale-path rtk.ts reported valid")
	}
}

func TestPiCodegraphExtensionRequiresExactContent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	p := piCodegraphIndexPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("// foreign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if piCodegraphIndexExtensionPresent() {
		t.Fatal("foreign codegraph-index.ts reported present")
	}
	writePiCodegraphIndexExtension()
	if !piCodegraphIndexExtensionPresent() {
		t.Fatal("written codegraph-index.ts not recognised")
	}
}

func TestCodegraphVerifyExtrasRequiresOwnerBlock(t *testing.T) {
	setupHome(t)
	if codegraphVerifyExtras("claude") {
		t.Fatal("claude extras healthy without owner block")
	}
	if !WriteOwner("claude", "codegraph") && !HasOwner("claude", "codegraph") {
		t.Fatal("write owner failed")
	}
	if !codegraphVerifyExtras("claude") {
		t.Fatal("claude extras unhealthy with owner block")
	}
	if !codegraphVerifyExtras("cmd") {
		t.Fatal("cmd has no instruction path; extras should not require owner")
	}
}
