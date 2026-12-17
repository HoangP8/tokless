package commands

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidReleaseTag(t *testing.T) {
	for _, ok := range []string{"1.0.21", "0.1.0", "2.0.0-beta.1", "1.0.0+build"} {
		if !validReleaseTag(ok) {
			t.Fatalf("want valid: %q", ok)
		}
	}
	for _, bad := range []string{"", "../evil", "v1.0.0", "1.0.0/x", "1.0.0?x=1", "-1.0", "a.b.c"} {
		if validReleaseTag(bad) {
			t.Fatalf("want invalid: %q", bad)
		}
	}
}

// Download temp is O_EXCL random (os.CreateTemp in selfUpdateDirect):
// a pre-planted symlink at the old predictable path is never followed.
func TestDownloadFileRefusesExistingPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	target := filepath.Join(dir, "victim")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "tokless.download")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	tmp, err := os.CreateTemp(dir, "tokless.download-*")
	if err != nil {
		t.Fatal(err)
	}
	if tmp.Name() == link {
		t.Fatal("download temp reused predictable symlink path")
	}
	if err := downloadToFile(context.Background(), srv.URL, tmp); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(target)
	if string(b) != "original" {
		t.Fatalf("victim overwritten: %q", b)
	}
}

// Oversize downloads fail with a size error, not a silent truncation
// that later reads as a checksum mismatch.
func TestDownloadFileRejectsOversize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	prev := maxDownloadSize
	maxDownloadSize = 4
	t.Cleanup(func() { maxDownloadSize = prev })
	tmp, err := os.CreateTemp(t.TempDir(), "tokless.download-*")
	if err != nil {
		t.Fatal(err)
	}
	err = downloadToFile(context.Background(), srv.URL, tmp)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversize download err = %v, want size limit error", err)
	}
}

func TestSelfUpdateDirectRejectsBadTag(t *testing.T) {
	err := selfUpdateDirect(context.Background(), "../evil")
	if err == nil || !strings.Contains(err.Error(), "invalid release tag") {
		t.Fatalf("selfUpdateDirect err = %v, want invalid release tag", err)
	}
}
