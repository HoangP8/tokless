package util

import (
	"archive/tar"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractTarGzNeverWritesThroughSymlinks(t *testing.T) {
	type entry = struct {
		name, body, link string
		typ              byte
		mode             int64
	}
	link := func(name, to string) entry { return entry{name, "", to, tar.TypeSymlink, 0o777} }
	file := func(name string) entry { return entry{name, "new", "", tar.TypeReg, 0o644} }

	base := t.TempDir()
	victim := filepath.Join(base, "victim")
	for name, entries := range map[string][]entry{
		"absolute":         {link("x", base), file("x/victim")},
		"relative":         {link("x", ".."), file("x/victim")},
		"chained":          {link("d/x", ".."), link("y", "d/x/../victim"), file("y")},
		"through own link": {link("d/x", ".."), link("d/x/z", "../victim"), file("z")},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(victim, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			_ = extractTarGz(writeTarGz(t, entries), filepath.Join(base, "dest-"+name), false)
			if got, _ := os.ReadFile(victim); string(got) != "old" {
				t.Fatalf("file outside dest overwritten: %q", got)
			}
		})
	}
}
