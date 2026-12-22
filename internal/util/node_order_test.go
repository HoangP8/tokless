package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVersionDirsDescSemverOrder(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("HOME", home)
	nvm := filepath.Join(home, ".nvm", "versions", "node")
	for _, v := range []string{"v9.11.2", "v22.5.0", "v20.0.0"} {
		if err := os.MkdirAll(filepath.Join(nvm, v, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dirs := nodeBinCandidates()
	if len(dirs) == 0 || dirs[0] != filepath.Join(nvm, "v22.5.0", "bin") {
		t.Fatalf("first node candidate = %v, want v22.5.0 first", dirs)
	}
	if dirs[1] != filepath.Join(nvm, "v20.0.0", "bin") || dirs[2] != filepath.Join(nvm, "v9.11.2", "bin") {
		t.Fatalf("node candidate order = %v, want semver descending", dirs[:3])
	}
}
