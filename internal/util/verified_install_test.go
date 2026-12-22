package util

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallReleaseBinaryKeepsOldBinaryOnFailure(t *testing.T) {
	if IsWin {
		t.Skip("uses a shell script as the binary")
	}
	const asset = "rtk.tar.gz"
	oldDownload, oldSums := downloadFile, fetchChecksums
	t.Cleanup(func() { downloadFile, fetchChecksums = oldDownload, oldSums })

	for _, tc := range []struct {
		name, body, sums string
		ok               bool
	}{
		{"verified", "#!/bin/sh\necho rtk 2.0\n", "", true},
		{"wrong checksum", "#!/bin/sh\necho rtk 2.0\n", "00  " + asset, false},
		{"unlisted asset", "#!/bin/sh\necho rtk 2.0\n", "00  other.tar.gz", false},
		{"broken binary", "#!/bin/sh\nexit 1\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := writeTarGz(t, []struct {
				name, body, link string
				typ              byte
				mode             int64
			}{{"rtk", tc.body, "", tar.TypeReg, 0o755}})
			raw, err := os.ReadFile(archive)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(raw)
			sums := tc.sums
			if sums == "" {
				sums = hex.EncodeToString(sum[:]) + "  " + asset
			}
			downloadFile = func(string) (string, error) { return archive, nil }
			fetchChecksums = func(string) (string, error) { return sums, nil }

			dir := t.TempDir()
			dest := filepath.Join(dir, "rtk")
			if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			err = InstallReleaseBinary("", asset, dest)
			want := "old"
			if tc.ok {
				want = tc.body
			}
			got, _ := os.ReadFile(dest)
			if (err == nil) != tc.ok || string(got) != want {
				t.Fatalf("err = %v, binary = %q, want %q", err, got, want)
			}
			if left, _ := os.ReadDir(dir); len(left) != 1 {
				t.Fatalf("leftovers: %v", left)
			}
		})
	}
}

func TestSwapIntoPlaceMovesBusyDestAside(t *testing.T) {
	dir := t.TempDir()
	stage, dest := filepath.Join(dir, "new"), filepath.Join(dir, "bin")
	for path, body := range map[string]string{stage: "new", dest: "old"} {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := renameFn
	t.Cleanup(func() { renameFn = old })
	renameFn = func(from, to string) error {
		if from == stage && Exists(dest) {
			return errors.New("in use")
		}
		return old(from, to)
	}
	if err := swapIntoPlace(stage, dest); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "new" || Exists(dest+".old") {
		t.Fatalf("dest = %q, old left = %v", got, Exists(dest+".old"))
	}
}
