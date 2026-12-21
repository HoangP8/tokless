package util

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makeTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// archiveServer serves /<asset> and /checksums.txt; sumsFor controls the
// published digest (pass a wrong or empty digest to simulate upstream
// mismatch or a missing sum).
func archiveServer(t *testing.T, asset string, archive []byte, sums string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/"+asset, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive) })
	mux.HandleFunc("/checksums.txt", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
	mux.HandleFunc("/SHASUMS256.txt", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestInstallVerifiedSingleFile_HappyPathReplacesExisting(t *testing.T) {
	asset := "rtk-x86_64-unknown-linux-musl.tar.gz"
	archive := makeTarGz(t, map[string]string{"rtk": "#!/bin/sh\necho v2.0\n"})
	srv := archiveServer(t, asset, archive, sha256Hex(archive)+"  "+asset+"\n")
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "rtk"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallVerifiedSingleFile(srv.URL+"/"+asset, asset, srv.URL+"/checksums.txt", dest, "rtk"); err != nil {
		t.Fatalf("install: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "rtk"))
	if err != nil || !bytes.Contains(b, []byte("v2.0")) {
		t.Fatalf("installed binary = %q, %v", b, err)
	}
}

func TestInstallVerifiedSingleFile_ChecksumMismatchLeavesExistingUntouched(t *testing.T) {
	asset := "rtk-x86_64-unknown-linux-musl.tar.gz"
	archive := makeTarGz(t, map[string]string{"rtk": "evil"})
	srv := archiveServer(t, asset, archive, sha256Hex([]byte("other"))+"  "+asset+"\n")
	dest := t.TempDir()
	old := []byte("known-good-rtk")
	if err := os.WriteFile(filepath.Join(dest, "rtk"), old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallVerifiedSingleFile(srv.URL+"/"+asset, asset, srv.URL+"/checksums.txt", dest, "rtk"); err == nil {
		t.Fatal("mismatched checksum must refuse the install")
	}
	b, _ := os.ReadFile(filepath.Join(dest, "rtk"))
	if !bytes.Equal(b, old) {
		t.Fatalf("existing install was modified: %q", b)
	}
}

func TestInstallVerifiedSingleFile_MissingSumLeavesExistingUntouched(t *testing.T) {
	asset := "rtk-x86_64-unknown-linux-musl.tar.gz"
	archive := makeTarGz(t, map[string]string{"rtk": "evil"})
	srv := archiveServer(t, asset, archive, sha256Hex(archive)+"  some-other-asset.tar.gz\n")
	dest := t.TempDir()
	old := []byte("known-good-rtk")
	if err := os.WriteFile(filepath.Join(dest, "rtk"), old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallVerifiedSingleFile(srv.URL+"/"+asset, asset, srv.URL+"/checksums.txt", dest, "rtk"); err == nil {
		t.Fatal("missing sum must refuse the install")
	}
	b, _ := os.ReadFile(filepath.Join(dest, "rtk"))
	if !bytes.Equal(b, old) {
		t.Fatalf("existing install was modified: %q", b)
	}
}

func TestInstallVerifiedSingleFile_ExtractFailureLeavesExistingUntouched(t *testing.T) {
	asset := "rtk-x86_64-unknown-linux-musl.tar.gz"
	archive := []byte("this is not a tar.gz")
	// The checksum matches the corrupt bytes, so verification passes and
	// only extraction can fail; the staged extraction must not touch dest.
	srv := archiveServer(t, asset, archive, sha256Hex(archive)+"  "+asset+"\n")
	dest := t.TempDir()
	old := []byte("known-good-rtk")
	if err := os.WriteFile(filepath.Join(dest, "rtk"), old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallVerifiedSingleFile(srv.URL+"/"+asset, asset, srv.URL+"/checksums.txt", dest, "rtk"); err == nil {
		t.Fatal("corrupt archive must fail")
	}
	b, _ := os.ReadFile(filepath.Join(dest, "rtk"))
	if !bytes.Equal(b, old) {
		t.Fatalf("existing install was modified: %q", b)
	}
}

func TestSwapDirIntoPlace_ReplacesExistingTree(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "node")
	stage := filepath.Join(parent, "stage")
	for dir, body := range map[string]string{dest: "old", stage: "new"} {
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bin", "node"), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := swapDirIntoPlace(stage, dest); err != nil {
		t.Fatalf("swap: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dest, "bin", "node"))
	if string(b) != "new" {
		t.Fatalf("dest after swap = %q, want new", b)
	}
	if Exists(stage) {
		t.Fatal("stage should have been consumed by the swap")
	}
}

func TestSwapDirIntoPlace_FailedSwapRestoresExistingTree(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "node")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "marker"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(parent, "stage-that-does-not-exist")
	if err := swapDirIntoPlace(missing, dest); err == nil {
		t.Fatal("swap from a missing stage must fail")
	}
	b, err := os.ReadFile(filepath.Join(dest, "marker"))
	if err != nil || string(b) != "old" {
		t.Fatalf("existing tree not restored: %q, %v", b, err)
	}
}

func TestSwapDirIntoPlace_FreshInstall(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "git")
	stage := filepath.Join(parent, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "marker"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := swapDirIntoPlace(stage, dest); err != nil {
		t.Fatalf("swap: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dest, "marker"))
	if string(b) != "new" {
		t.Fatalf("dest after swap = %q, want new", b)
	}
}

// A staged Node-style tarball verified against SHASUMS256 text and swapped
// in as a directory: the flow installNodeUnixTarball and
// installNodeWindowsZip now follow.
func TestStagedDirectoryInstall_VerifyExtractSwap(t *testing.T) {
	archive := makeTarGz(t, map[string]string{
		"node-v22.0.0/bin/node": "#!/bin/sh\necho v22.0.0\n",
		"node-v22.0.0/bin/npm":  "#!/bin/sh\necho 10.0.0\n",
	})
	name := "node-v22.0.0-linux-x64.tar.gz"
	parent := t.TempDir()
	archivePath := filepath.Join(parent, name)
	if err := os.WriteFile(archivePath, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(parent, "node")
	if err := os.MkdirAll(filepath.Join(dest, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "bin", "node"), []byte("old-node"), 0o755); err != nil {
		t.Fatal(err)
	}
	sums := sha256Hex(archive) + "  " + name + "\n"
	if err := verifySha256(archivePath, name, sums); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := verifySha256(archivePath, name, sha256Hex([]byte("x"))+"  "+name+"\n"); err == nil {
		t.Fatal("wrong sum must fail verification")
	}
	stage, err := stagingDirFor(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(stage)
	if err := extractTarGzStripRoot(archivePath, stage); err != nil {
		t.Fatalf("extract: %v", err)
	}
	if err := swapDirIntoPlace(stage, dest); err != nil {
		t.Fatalf("swap: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dest, "bin", "node"))
	if !bytes.Contains(b, []byte("v22.0.0")) {
		t.Fatalf("node after swap = %q", b)
	}
}

func TestChecksumFromReleaseBody(t *testing.T) {
	const sum = "5bafb35dfb249b89d726b37824eeb5022379f0e51f5fbf9c29f49bef57e85b42"
	body := "Filename | SHA-256\n--- | ---\nMinGit-2.47.1.2-64-bit.zip | " + sum + "\nMinGit-2.47.1.2-32-bit.zip | adae5363e224be913af65b3b8c454463e220dd12c811bf5f298952ba4106589a\n"
	if got := checksumFromReleaseBody(body, "MinGit-2.47.1.2-64-bit.zip"); got != sum {
		t.Fatalf("checksumFromReleaseBody = %q, want %q", got, sum)
	}
	if got := checksumFromReleaseBody(body, "MinGit-9.9.9-64-bit.zip"); got != "" {
		t.Fatalf("absent asset must yield empty sum, got %q", got)
	}
	if got := checksumFromReleaseBody("", "MinGit-2.47.1.2-64-bit.zip"); got != "" {
		t.Fatalf("empty body must yield empty sum, got %q", got)
	}
}

func TestAssetList_PrefersDigestFallsBackToBody(t *testing.T) {
	var rel ghRelease
	raw := `{"body":"MinGit-2.47.1.2-64-bit.zip | 5bafb35dfb249b89d726b37824eeb5022379f0e51f5fbf9c29f49bef57e85b42","assets":[{"name":"MinGit-2.47.1.2-64-bit.zip","browser_download_url":"u1","digest":""},{"name":"Other.zip","browser_download_url":"u2","digest":"sha256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}]}`
	if err := json.Unmarshal([]byte(raw), &rel); err != nil {
		t.Fatal(err)
	}
	assets := assetList(rel)
	if assets[0].Sum != "5bafb35dfb249b89d726b37824eeb5022379f0e51f5fbf9c29f49bef57e85b42" {
		t.Fatalf("body fallback sum = %q", assets[0].Sum)
	}
	if assets[1].Sum != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("digest sum = %q", assets[1].Sum)
	}
}
