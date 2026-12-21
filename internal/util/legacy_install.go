package util

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Verified, staged installation helpers for the legacy runtime installers
// (Node on Unix and Windows, MinGit, rtk). These replace the old pattern of
// downloading with no checksum and extracting in place over the live
// directory, where a concurrent exec mid-extract could observe a corrupt,
// half-written tree.
//
// The contract for every helper here:
//   - the archive is verified against upstream-published SHA-256 sums
//     before anything is extracted, and a mismatch or a missing sum fails
//     closed with the existing install untouched;
//   - extraction goes to a staging directory on the same filesystem as the
//     destination;
//   - the staged tree (or single file) is swapped into place with renames,
//     restoring the previous install when the swap itself fails.

// FetchChecksums downloads a small upstream checksum file and returns its
// text. It is the same download-and-read used for Node SHASUMS256.txt.
func FetchChecksums(url string) (string, error) { return fetchNodeShasums(url) }

// VerifyDownload checks file against a "sha256  name" sums listing,
// failing closed when the name is not listed or the digest differs.
func VerifyDownload(file, name, sums string) error { return verifySha256(file, name, sums) }

// DownloadToTempFile downloads url to a temporary file (caller removes it).
func DownloadToTempFile(url string) (string, error) { return downloadToTemp(url) }

// stagingDirFor creates a fresh staging directory beside dest, on the same
// filesystem, so the final swap is a rename rather than a copy.
func stagingDirFor(dest string) (string, error) {
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(parent, ".tokless-stage-*")
}

// swapDirIntoPlace replaces dest with the fully staged directory stage.
// The previous dest, if any, is renamed aside first and restored when the
// staged rename fails; it is removed only after the new tree is in place.
func swapDirIntoPlace(stage, dest string) error {
	old := fmt.Sprintf("%s.old-%d", dest, os.Getpid())
	_ = os.RemoveAll(old)
	hadOld := Exists(dest)
	if hadOld {
		if err := renameFn(dest, old); err != nil {
			return err
		}
	}
	if err := renameFn(stage, dest); err != nil {
		if hadOld {
			_ = renameFn(old, dest)
		}
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

// swapFileIntoPlace replaces the single file destFile with stageFile,
// restoring the previous file when the staged rename fails.
func swapFileIntoPlace(stageFile, destFile string) error {
	backup := fmt.Sprintf("%s.old-%d", destFile, os.Getpid())
	_ = os.Remove(backup)
	hadOld := Exists(destFile)
	if hadOld {
		if err := renameFn(destFile, backup); err != nil {
			return err
		}
	}
	if err := renameFn(stageFile, destFile); err != nil {
		if hadOld {
			_ = renameFn(backup, destFile)
		}
		return err
	}
	_ = os.Remove(backup)
	return nil
}

// moveTreeIntoPlace moves every file from the staged tree into dest with
// per-file swaps, creating directories as needed. It is used for installs
// into a shared directory (for example ~/.local/bin) that cannot be swapped
// wholesale. Extraction has already completed before this runs, so an
// extraction failure never touches dest.
func moveTreeIntoPlace(stage, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	return filepath.Walk(stage, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(stage, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return swapFileIntoPlace(p, target)
	})
}

// InstallVerifiedSingleFile downloads an archive (tar.gz or zip) holding a
// single binary, verifies it against the sums file at sumsURL, extracts it
// to a staging directory inside destDir, and swaps binName into place.
// binName is the file name inside the archive and at the destination.
// Any failure before the swap leaves an existing install untouched.
func InstallVerifiedSingleFile(url, asset, sumsURL, destDir, binName string) error {
	tmp, err := downloadToTemp(url)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	sums, err := FetchChecksums(sumsURL)
	if err != nil {
		return fmt.Errorf("checksum fetch failed: %w", err)
	}
	if err := verifySha256(tmp, asset, sums); err != nil {
		return err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(destDir, ".tokless-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if strings.HasSuffix(asset, ".zip") {
		err = extractZipFlat(tmp, stage)
	} else {
		err = ExtractTarGzFlat(tmp, stage)
	}
	if err != nil {
		return err
	}
	staged := filepath.Join(stage, binName)
	if !Exists(staged) {
		return fmt.Errorf("archive did not contain %s", binName)
	}
	_ = os.Chmod(staged, 0o755)
	return swapFileIntoPlace(staged, filepath.Join(destDir, binName))
}
