package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeProjectPath(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, ".claude", "settings.local.json")
	if got, ok := SafeProjectPath(root, filepath.Join(".claude", "settings.local.json")); !ok || got != want {
		t.Fatalf("SafeProjectPath = %q, %v; want %q, true", got, ok, want)
	}
	for _, rel := range []string{"", ".", "..", "../outside", "/abs", string(filepath.Separator) + "rooted"} {
		if _, ok := SafeProjectPath(root, rel); ok {
			t.Fatalf("SafeProjectPath accepted %q", rel)
		}
	}

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err == nil {
		if _, ok := SafeProjectPath(root, filepath.Join("linked", "file")); ok {
			t.Fatal("SafeProjectPath followed a symlinked parent")
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "target"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(root, "leaf")); err == nil {
		if _, ok := SafeProjectPath(root, "leaf"); ok {
			t.Fatal("SafeProjectPath followed a symlinked leaf")
		}
	}
}
