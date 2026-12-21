package util

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBYOKRegistryRoundTripAndValidation(t *testing.T) {
	orig := homeOverride
	homeOverride = t.TempDir()
	defer func() { homeOverride = orig }()

	if ValidBYOKID("") || ValidBYOKID("a/b") || ValidBYOKID("a b") || !ValidBYOKID("agent:prov-1.x_y") {
		t.Fatal("ValidBYOKID charset wrong")
	}
	if ValidBYOKToken("") || ValidBYOKToken("a.b") || ValidBYOKToken("a/b") || !ValidBYOKToken("aB0-_") {
		t.Fatal("ValidBYOKToken charset wrong")
	}
	if _, err := NewBYOKRoute("bad id", "openai-chat", "https://api.example.com"); err == nil {
		t.Fatal("invalid id accepted")
	}
	if _, err := NewBYOKRoute("ok", "bogus", "https://api.example.com"); err == nil {
		t.Fatal("invalid protocol accepted")
	}
	r1, prev, err := UpsertBYOKRoute("agent:prov", "openai-chat", "https://api.example.com/")
	if err != nil || prev.ID != "" || r1.Token == "" || !ValidBYOKToken(r1.Token) {
		t.Fatalf("upsert new: %+v prev=%+v err=%v", r1, prev, err)
	}
	r2, prev, err := UpsertBYOKRoute("agent:prov", "openai-responses", "https://api2.example.com")
	if err != nil || prev.Token != r1.Token || r2.Token != r1.Token || r2.Upstream != "https://api2.example.com" {
		t.Fatalf("upsert existing: %+v prev=%+v err=%v", r2, prev, err)
	}
	got, ok := ReadBYOKRoute("agent:prov")
	if !ok || got.Token != r1.Token {
		t.Fatalf("read back: %+v ok=%v", got, ok)
	}
	if routes := BYOKRoutesFor("agent"); len(routes) != 1 {
		t.Fatalf("BYOKRoutesFor agent = %d", len(routes))
	}
	if routes := BYOKRoutesFor("other"); len(routes) != 0 {
		t.Fatalf("BYOKRoutesFor other = %d", len(routes))
	}
	if info, err := os.Stat(byokRoutesPath()); err == nil && !IsWin && info.Mode().Perm() != 0o600 {
		t.Fatalf("registry mode %o, want 600", info.Mode().Perm())
	}
	dup := []BYOKRoute{r1, r1}
	if err := SaveBYOKRoutes(dup); err == nil {
		t.Fatal("duplicate route IDs accepted")
	}
	bad := r1
	bad.Token = "has.dot"
	if err := SaveBYOKRoutes([]BYOKRoute{bad}); err == nil {
		t.Fatal("invalid token accepted")
	}
	if err := DeleteBYOKRoute("agent:prov"); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadBYOKRoute("agent:prov"); ok {
		t.Fatal("route survived delete")
	}
	if err := DeleteBYOKRoute("agent:prov"); err != nil {
		t.Fatalf("delete missing route: %v", err)
	}
}

func TestBYOKParseMalformedRegistry(t *testing.T) {
	if _, err := ParseBYOKRoutes("{not json"); err == nil {
		t.Fatal("malformed registry parsed")
	}
	routes, err := ParseBYOKRoutes(`{"routes":[]}`)
	if err != nil || len(routes) != 0 {
		t.Fatalf("empty registry: %v %v", routes, err)
	}
}

func writeTarGz(t *testing.T, entries []struct {
	name, body, link string
	typ              byte
	mode             int64
}) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body))}
		if e.typ == tar.TypeDir {
			hdr.Size = 0
		}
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
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractTarGzTraversalAndSymlinkGuards(t *testing.T) {
	dest := t.TempDir()
	archive := writeTarGz(t, []struct {
		name, body, link string
		typ              byte
		mode             int64
	}{
		{"ok.txt", "hello", "", tar.TypeReg, 0o644},
		{"../escape.txt", "evil", "", tar.TypeReg, 0o644},
		{"sub/../../escape2.txt", "evil", "", tar.TypeReg, 0o644},
		{"/abs.txt", "evil", "", tar.TypeReg, 0o644},
		{"link-in", "", "ok.txt", tar.TypeSymlink, 0o777},
		{"suid", "x", "", tar.TypeReg, 0o7777},
	})
	if err := ExtractTarGzFlat(archive, dest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "ok.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("ok.txt: %q %v", b, err)
	}
	for _, p := range []string{
		filepath.Join(filepath.Dir(dest), "escape.txt"),
		filepath.Join(dest, "escape2.txt"),
		filepath.Join(dest, "abs.txt"),
		filepath.Join(dest, "link-out"),
	} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("escape entry materialised: %s", p)
		}
	}
	if target, err := os.Readlink(filepath.Join(dest, "link-in")); err != nil || target != "ok.txt" {
		t.Fatalf("internal symlink: %q %v", target, err)
	}
	if info, err := os.Stat(filepath.Join(dest, "suid")); err == nil && !IsWin && info.Mode()&os.ModeSetuid != 0 {
		t.Fatal("setuid bit preserved from tarball")
	}
	// An escaping symlink is no longer skipped silently: extraction
	// fails hard and the link is never materialised (tar link-target
	// hardening; see tar_extract_test.go).
	linkDest := t.TempDir()
	linkArchive := writeTarGz(t, []struct {
		name, body, link string
		typ              byte
		mode             int64
	}{
		{"link-out", "", "../../outside", tar.TypeSymlink, 0o777},
	})
	if err := ExtractTarGzFlat(linkArchive, linkDest); err == nil {
		t.Fatal("escaping symlink: expected extraction error, got nil")
	}
	if _, err := os.Lstat(filepath.Join(linkDest, "link-out")); !os.IsNotExist(err) {
		t.Fatal("escaping symlink materialised")
	}
	if !strings.Contains(filepath.Join(dest, "ok.txt"), dest) {
		t.Fatal("sanity")
	}
}

func TestExtractTarGzStripRoot(t *testing.T) {
	dest := t.TempDir()
	archive := writeTarGz(t, []struct {
		name, body, link string
		typ              byte
		mode             int64
	}{
		{"node-v1/bin/node", "bin", "", tar.TypeReg, 0o755},
		{"toplevel.txt", "skip", "", tar.TypeReg, 0o644},
	})
	if err := extractTarGzStripRoot(archive, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "bin", "node")); err != nil {
		t.Fatalf("stripped node missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "toplevel.txt")); !os.IsNotExist(err) {
		t.Fatal("root-level file should be skipped when stripping")
	}
}
