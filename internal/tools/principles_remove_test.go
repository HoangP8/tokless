package tools

import (
	"os"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestRemovePrinciplesAlone(t *testing.T) {
	ours := util.ToklessAgentBody([]string{"principles"}) + "\n"
	withCaveman := util.ToklessAgentBody([]string{"principles", "caveman"}) + "\n"
	for _, tc := range []struct{ name, before, after string }{
		{"only section", ours, ""},
		{"user text before", "# Mine\n\nkeep me\n\n" + ours, "# Mine\n\nkeep me\n"},
		{"user text after", ours + "\n## Mine\n\nkeep me\n", "## Mine\n\nkeep me\n"},
		{"user's own section", "## Principles\n\nBe kind.\n", "## Principles\n\nBe kind.\n"},
		{"edited section", ours + "my extra rule\n", "my extra rule\n"},
		{"another tool needs it", withCaveman, withCaveman},
	} {
		t.Run(tc.name, func(t *testing.T) {
			util.SetHomeOverride(t.TempDir())
			t.Cleanup(func() { util.SetHomeOverride("") })
			path := InstructionPath("claude")
			if err := util.WriteFile(path, tc.before); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := RemoveOwnerSafe("claude", "principles"); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(path)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if string(got) != tc.after {
					t.Fatalf("got %q, want %q", got, tc.after)
				}
			}
		})
	}
}
