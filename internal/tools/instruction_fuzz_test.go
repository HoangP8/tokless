package tools

import (
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// FuzzInstructionBlock: writing an owner into an arbitrary instruction file
// must preserve a user sentinel placed before the managed content, be
// idempotent, and removing the owner must still preserve the sentinel.
func FuzzInstructionBlock(f *testing.F) {
	seeds := []string{
		"",
		"# My Notes\nhello\n",
		"## Style\nmy own style section\n",
		"## Process Noise\nlegacy text\n\n## Other\nkeep\n",
		"<!-- caveman-begin -->\nold\n<!-- caveman-end -->\n",
		"<!-- tokless:owners=caveman -->\n",
		"## Response Style (caveman)\nold body\n\n## Mine\nkeep\n",
		"text\r\nmore\r\n",
		"## Caveman\n",
		"no trailing newline",
		"<!-- CODEGRAPH_START -->\nx\n<!-- CODEGRAPH_END -->\n",
		strings.Repeat("## Heading\nbody\n", 20),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Setenv("TOKLESS_TEST", "1")
	ConfigureInstructionConflicts(true)
	// In-memory writes: atomic file IO + fsync would cap fuzzing at a
	// few execs/sec and adds no parser coverage.
	var written string
	util.SetWriteFileOverride(func(_, content string) error {
		written = content
		return nil
	})
	f.Cleanup(func() { util.SetWriteFileOverride(nil) })
	f.Fuzz(func(t *testing.T, in string) {
		if len(in) > 1<<12 {
			t.Skip()
		}
		// Pure parser surface: must not panic and stripLegacy must converge.
		head, blocks, tail := fileParts(in)
		_ = joinFile(head, joinManagedBlocks(blocks), tail)
		once := stripLegacy(in)
		if twice := stripLegacy(once); twice != once {
			t.Fatalf("stripLegacy not idempotent\nin: %q\nonce: %q\ntwice: %q", in, once, twice)
		}

		const sentinel = "USER-SENTINEL-7f3a"
		path := "/fuzz/AGENTS.md"
		content := "# Mine\n" + sentinel + "\n\n" + in
		written = content
		writeOwnerInPath(path, content, "caveman")
		after := []byte(written)
		if !strings.Contains(string(after), sentinel) {
			t.Fatalf("sentinel lost on write\nin: %q\nafter: %q", in, after)
		}
		if !hasOwnerInRaw(string(after), "caveman") {
			t.Fatalf("owner not present after write\nin: %q\nafter: %q", in, after)
		}
		// Second write: idempotent, byte-identical.
		writeOwnerInPath(path, string(after), "caveman")
		after2 := []byte(written)
		if string(after2) != string(after) {
			t.Fatalf("writeOwner not idempotent\nin: %q\nafter: %q\nafter2: %q", in, after, after2)
		}
		// Remove: sentinel survives, owner gone.
		if err := removeOwnerInPath(path, string(after2), "caveman"); err != nil {
			t.Fatalf("removeOwner error: %v\nin: %q", err, in)
		}
		final := []byte(written)
		if !strings.Contains(string(final), sentinel) {
			t.Fatalf("sentinel lost on remove\nin: %q\nfinal: %q", in, final)
		}
		if hasOwnerInRaw(string(final), "caveman") {
			t.Fatalf("owner still present after remove\nin: %q\nfinal: %q", in, final)
		}
	})
}
