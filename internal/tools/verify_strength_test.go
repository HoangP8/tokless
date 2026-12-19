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

func TestPiRtkWiredTrueRequiresExactContent(t *testing.T) {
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
	if piRtkWired(true) {
		t.Fatal("foreign rtk.ts reported valid")
	}
	if !writePiRtkExtension(ext) || !piRtkWired(true) {
		t.Fatal("written extension not valid")
	}
	// Exact content includes the executable path: an extension written by
	// a previous install location (stale path) does not verify.
	stale := fmt.Sprintf(piRtkExtension, strconv.Quote(filepath.Join(dir, "old", "tokless")))
	if err := os.WriteFile(ext, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	if piRtkWired(true) {
		t.Fatal("stale-path rtk.ts reported valid")
	}
}

func TestPiCodegraphExtensionRequiresExactContent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	util.PinToklessPersisted(filepath.Join(dir, "tokless"))
	t.Cleanup(func() { util.PinToklessPersisted("") })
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
	// omp's extras are the owner block itself: unhealthy without it,
	// healthy once tokless has written it.
	if codegraphVerifyExtras("omp") {
		t.Fatal("omp extras healthy without owner block")
	}
	if !WriteOwner("omp", "codegraph") && !HasOwner("omp", "codegraph") {
		t.Fatal("write owner failed")
	}
	if !codegraphVerifyExtras("omp") {
		t.Fatal("omp extras unhealthy with owner block")
	}
	// Agents with no extras surface beyond the MCP entry (claude, cmd)
	// do not require an owner block: the strict MCP-entry gate in
	// codegraphVerify is their verification, so an MCP-only configure
	// verifies. This mirrors projectmemVerify.
	if !codegraphVerifyExtras("claude") {
		t.Fatal("claude extras should not require owner block")
	}
	if !codegraphVerifyExtras("cmd") {
		t.Fatal("cmd has no instruction path; extras should not require owner")
	}
}

func TestHasOwnerSectionDetectsStaleCanonicalBody(t *testing.T) {
	stale := util.SectionsByOwner["caveman"] + "\nstale\n"
	if hasOwnerInRaw(stale, "caveman") {
		t.Fatal("stale canonical body reported healthy")
	}
	if !hasOwnerSectionInRaw(stale, "caveman") {
		t.Fatal("stale canonical section not detected as present; resync would skip it")
	}
	user := "## Style\n\nmy own style notes\n"
	if hasOwnerInRaw(user, "caveman") || hasOwnerSectionInRaw(user, "caveman") {
		t.Fatal("user generic-heading section reported as caveman")
	}
}

func TestHasOwnerRejectsDuplicateBlock(t *testing.T) {
	block := util.ManagedSectionText("caveman")
	if !hasOwnerInRaw(block+"\n", "caveman") {
		t.Fatal("single caveman block not recognised")
	}
	if hasOwnerInRaw(block+"\n\n"+block+"\n", "caveman") {
		t.Fatal("duplicated caveman block reported healthy")
	}
}

func TestHasOwnerAcceptsReleasedText(t *testing.T) {
	for _, text := range util.ManagedSectionTexts("codegraph") {
		if !hasOwnerInRaw(text+"\n", "codegraph") {
			t.Fatalf("released codegraph text not recognised:\n%s", text)
		}
	}
}

func TestWriteOwnerSecondWriteIsNoop(t *testing.T) {
	setupHome(t)
	path := instructionPath("claude")
	WriteOwner("claude", "caveman")
	WriteOwner("claude", "ponytail")
	before, _ := util.ReadFileSafe(path)
	if WriteOwner("claude", "caveman") || WriteOwner("claude", "ponytail") {
		t.Fatal("second write of a healthy file reported a change")
	}
	util.WriteFile(path, strings.ReplaceAll(before, "\n", "\r\n"))
	if WriteOwner("claude", "caveman") || WriteOwner("claude", "ponytail") {
		t.Fatal("second write of a healthy CRLF file reported a change")
	}
	if after, _ := util.ReadFileSafe(path); after != strings.ReplaceAll(before, "\n", "\r\n") {
		t.Fatal("second write changed a healthy file")
	}
}

func TestHasOwnerToleratesTrailingWhitespace(t *testing.T) {
	drifted := strings.ReplaceAll(util.ManagedSectionText("ponytail"), "\n", "  \n")
	if !hasOwnerInRaw(drifted+"\n", "ponytail") {
		t.Fatal("block with trailing spaces reported tampered")
	}
}

func TestWriteOwnerKeepsUserTailAfterDriftedBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	cur := strings.ReplaceAll(util.ManagedSectionText("ponytail"), "\n", "  \n") + "\n\nkeep this note\n"
	writeOwnerInPath(path, cur, "ponytail")
	got, _ := util.ReadFileSafe(path)
	if n := strings.Count(got, util.SectionsByOwner["ponytail"]); n != 1 {
		t.Fatalf("drifted ponytail block written %d times, want 1", n)
	}
	if !strings.Contains(got, "keep this note") {
		t.Fatal("user text after a whitespace-drifted block was dropped")
	}
}

func TestOwnersFromBlocksSkipsRepeatedOwner(t *testing.T) {
	cavemanText := util.ManagedSectionText("caveman")
	ponytailText := util.ManagedSectionText("ponytail")
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"single", cavemanText + "\n", "caveman"},
		{"duplicated", cavemanText + "\n\n" + cavemanText + "\n", "caveman"},
		{"two owners", cavemanText + "\n\n" + ponytailText + "\n", "caveman,ponytail"},
	} {
		_, blocks, _ := fileParts(stripLegacy(tc.raw))
		if got := strings.Join(ownersFromBlocks(blocks), ","); got != tc.want {
			t.Errorf("%s: owners %q, want %q", tc.name, got, tc.want)
		}
	}
}
