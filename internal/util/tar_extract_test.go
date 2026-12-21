package util

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

type tarEntry struct {
	name     string
	linkname string
	typeflag byte
	body     string
}

func writeTarGzDest(t *testing.T, path string, entries []tarEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		mode := int64(0o644)
		if e.typeflag == tar.TypeSymlink {
			mode = 0o777
		}
		if e.typeflag == tar.TypeDir {
			mode = 0o755
		}
		hdr := &tar.Header{Name: e.name, Mode: mode, Typeflag: e.typeflag, Linkname: e.linkname, Size: int64(len(e.body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.body != "" {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractTarGzAbsoluteSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "a.tar.gz")
	writeTarGzDest(t, archive, []tarEntry{
		{name: "x", linkname: victim, typeflag: tar.TypeSymlink},
		{name: "x/pwned", typeflag: tar.TypeReg, body: "escaped"},
	})
	if err := ExtractTarGzFlat(archive, dest); err == nil {
		t.Fatal("expected error for absolute symlink target, got nil")
	}
	if _, err := os.Stat(filepath.Join(victim, "pwned")); !os.IsNotExist(err) {
		t.Fatalf("write escaped dest: victim/pwned exists (stat err=%v)", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "x")); !os.IsNotExist(err) {
		t.Fatalf("escaping symlink should not be created (lstat err=%v)", err)
	}
}

func TestExtractTarGzRelativeSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	archive := filepath.Join(base, "a.tar.gz")
	writeTarGzDest(t, archive, []tarEntry{
		{name: "y", linkname: "../victim", typeflag: tar.TypeSymlink},
		{name: "y/pwned", typeflag: tar.TypeReg, body: "escaped"},
	})
	if err := ExtractTarGzFlat(archive, dest); err == nil {
		t.Fatal("expected error for ../ symlink target, got nil")
	}
	if _, err := os.Lstat(filepath.Join(dest, "y")); err == nil {
		fi, _ := os.Lstat(filepath.Join(dest, "y"))
		if fi.Mode()&os.ModeSymlink != 0 {
			t.Fatal("escaping symlink was created")
		}
	}
}

func TestExtractTarGzHardlinkEscape(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		linkname string
	}{
		{"absolute", outside},
		{"relative", "../outside.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(base, "dest-"+tc.name)
			archive := filepath.Join(base, "a-"+tc.name+".tar.gz")
			writeTarGzDest(t, archive, []tarEntry{
				{name: "h", linkname: tc.linkname, typeflag: tar.TypeLink},
			})
			if err := ExtractTarGzFlat(archive, dest); err == nil {
				t.Fatal("expected error for escaping hardlink target, got nil")
			}
			if _, err := os.Lstat(filepath.Join(dest, "h")); !os.IsNotExist(err) {
				t.Fatalf("escaping hardlink should not be created (lstat err=%v)", err)
			}
		})
	}
}

func TestExtractTarGzWriteThroughPreexistingSymlink(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	// A symlink already inside dest (not created by this archive) must not
	// turn a later regular-file entry into a write outside dest.
	if err := os.Symlink(victim, filepath.Join(dest, "x")); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "a.tar.gz")
	writeTarGzDest(t, archive, []tarEntry{
		{name: "x/pwned", typeflag: tar.TypeReg, body: "escaped"},
	})
	if err := ExtractTarGzFlat(archive, dest); err == nil {
		t.Fatal("expected error for write through escaping symlink, got nil")
	}
	if _, err := os.Stat(filepath.Join(victim, "pwned")); !os.IsNotExist(err) {
		t.Fatalf("write escaped dest: victim/pwned exists (stat err=%v)", err)
	}
}

func TestExtractTarGzInDestSymlinkOK(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	archive := filepath.Join(base, "a.tar.gz")
	writeTarGzDest(t, archive, []tarEntry{
		{name: "real", typeflag: tar.TypeDir},
		{name: "real/hello.txt", typeflag: tar.TypeReg, body: "hello"},
		{name: "link", linkname: "real/hello.txt", typeflag: tar.TypeSymlink},
		{name: "dirlink", linkname: "real", typeflag: tar.TypeSymlink},
		{name: "dirlink/world.txt", typeflag: tar.TypeReg, body: "world"},
	})
	if err := ExtractTarGzFlat(archive, dest); err != nil {
		t.Fatalf("in-dest symlinks should extract cleanly: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "link"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("through in-dest symlink: got %q err=%v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(dest, "real", "world.txt"))
	if err != nil || string(got) != "world" {
		t.Fatalf("write through in-dest dir symlink: got %q err=%v", got, err)
	}
}

func TestExtractTarGzNormalFilesOK(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	archive := filepath.Join(base, "a.tar.gz")
	writeTarGzDest(t, archive, []tarEntry{
		{name: "root.txt", typeflag: tar.TypeReg, body: "root"},
		{name: "sub", typeflag: tar.TypeDir},
		{name: "sub/nested.txt", typeflag: tar.TypeReg, body: "nested"},
	})
	if err := ExtractTarGzFlat(archive, dest); err != nil {
		t.Fatalf("normal archive should extract cleanly: %v", err)
	}
	for name, want := range map[string]string{"root.txt": "root", "sub/nested.txt": "nested"} {
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Fatalf("%s: got %q err=%v, want %q", name, got, err, want)
		}
	}
}
