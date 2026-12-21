package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func rtkTestArchive(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "rtk", Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRtkInstallPrebuilt_VerifiedHappyPathAndMismatchRefusal(t *testing.T) {
	if util.IsWin {
		t.Skip("tar.gz asset path is the non-Windows rtk asset")
	}
	asset := "rtk-x86_64-unknown-linux-musl.tar.gz"
	archive := rtkTestArchive(t, "#!/bin/sh\necho v1.0\n")
	sum := sha256.Sum256(archive)
	goodSums := hex.EncodeToString(sum[:]) + "  " + asset + "\n"

	home := t.TempDir()
	t.Setenv("HOME", home)
	dest := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	oldBase := rtkReleaseBase
	t.Cleanup(func() { rtkReleaseBase = oldBase })

	serve := func(sums string) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("/"+asset, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive) })
		mux.HandleFunc("/checksums.txt", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return srv
	}

	// Mismatch first, with an existing binary in place: it must survive.
	if err := os.WriteFile(filepath.Join(dest, "rtk"), []byte("old-rtk"), 0o755); err != nil {
		t.Fatal(err)
	}
	rtkReleaseBase = serve(hex.EncodeToString(sha256.New().Sum(nil))+"00  "+asset+"\n").URL + "/"
	if rtkInstallPrebuilt(asset, core.RunOpts{}) {
		t.Fatal("checksum mismatch must refuse the rtk install")
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "rtk")); string(b) != "old-rtk" {
		t.Fatalf("existing rtk modified on mismatch: %q", b)
	}

	// Happy path with the correct published sum.
	rtkReleaseBase = serve(goodSums).URL + "/"
	if !rtkInstallPrebuilt(asset, core.RunOpts{}) {
		t.Fatal("verified rtk install should succeed")
	}
	b, err := os.ReadFile(filepath.Join(dest, "rtk"))
	if err != nil || !bytes.Contains(b, []byte("v1.0")) {
		t.Fatalf("installed rtk = %q, %v", b, err)
	}
}
