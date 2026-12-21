package util

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DownloadAndExtractTarGz fetches a tar.gz and unpacks it into dest.
// Extraction completes in a staging directory first and files are then
// swapped into place one by one, so a failed or corrupt extraction never
// truncates files already installed in dest. Callers that have upstream
// checksums available must verify the download before calling this (see
// InstallVerifiedSingleFile); this helper itself has no sums to check.
func DownloadAndExtractTarGz(url, dest string) error {
	tmp, err := downloadToTemp(url)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	stage, err := stagingDirFor(dest)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := ExtractTarGzFlat(tmp, stage); err != nil {
		return err
	}
	return moveTreeIntoPlace(stage, dest)
}

// nodeUnixArch maps GOARCH to the nodejs.org arch token ("" = unsupported).
func nodeUnixArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	}
	return ""
}

func nodeUnixDist(goos, arch string) (indexToken, downloadOS string) {
	if goos == "darwin" {
		return "osx-" + arch + "-tar", "darwin"
	}
	return "linux-" + arch, "linux"
}

func nodeUnixArtifact(goos, arch, v string) (indexToken, fileBase, url string) {
	indexToken, dlOS := nodeUnixDist(goos, arch)
	fileBase = "node-" + v + "-" + dlOS + "-" + arch
	url = "https://nodejs.org/dist/" + v + "/" + fileBase + ".tar.gz"
	return indexToken, fileBase, url
}

func nodeUnixInstallDir() string {
	return filepath.Join(Home(), ".local", "share", "tokless", "node")
}

func installNodeUnixTarball() bool {
	arch := nodeUnixArch()
	if arch == "" {
		L.Err("unsupported architecture for Node install: " + runtime.GOARCH)
		return false
	}
	indexToken, _ := nodeUnixDist(runtime.GOOS, arch)
	entries, ok := fetchNodeIndex()
	if !ok {
		L.Err("couldn't fetch the Node.js release index")
		return false
	}
	v, ok := nodeLTSVersion(entries, indexToken)
	if !ok {
		L.Err("no Node LTS tarball for " + indexToken)
		return false
	}
	L.Info("Downloading Node.js " + v + " from nodejs.org…")
	_, fileBase, url := nodeUnixArtifact(runtime.GOOS, arch, v)
	tarPath, err := downloadToTemp(url)
	if err != nil {
		L.Err("Node download failed: " + err.Error())
		return false
	}
	defer os.Remove(tarPath)

	// Verify against the SHASUMS256.txt nodejs.org publishes next to the
	// tarball, exactly like EnsurePortableNode. A mismatch or a missing
	// sum fails closed and leaves any existing install untouched.
	archive := fileBase + ".tar.gz"
	sums, err := nodeShasums("https://nodejs.org/dist/" + v + "/SHASUMS256.txt")
	if err != nil {
		L.Err("Node checksum fetch failed: " + err.Error())
		return false
	}
	if err := verifySha256(tarPath, archive, sums); err != nil {
		L.Err("Node checksum verification failed: " + err.Error())
		return false
	}

	dest := nodeUnixInstallDir()
	stage, err := stagingDirFor(dest)
	if err != nil {
		L.Err("Node staging failed: " + err.Error())
		return false
	}
	defer os.RemoveAll(stage)
	if err := extractTarGzStripRoot(tarPath, stage); err != nil {
		L.Err("Node extract failed: " + err.Error())
		return false
	}
	if err := swapDirIntoPlace(stage, dest); err != nil {
		L.Err("Node install swap failed: " + err.Error())
		return false
	}

	localBin := filepath.Join(Home(), ".local", "bin")
	_ = os.MkdirAll(localBin, 0o755)
	for _, b := range []string{"node", "npm", "npx"} {
		link := filepath.Join(localBin, b)
		_ = os.Remove(link)
		if err := os.Symlink(filepath.Join(dest, "bin", b), link); err != nil {
			L.Err("couldn't link " + b + " into " + localBin + ": " + err.Error())
			return false
		}
	}
	PrependProcessPath(localBin)
	_ = Run(filepath.Join(localBin, "npm"), []string{"config", "set", "prefix", filepath.Join(Home(), ".local")}, RunOptions{})
	return Which("node") != "" && Which("npm") != ""
}

func extractTarGzStripRoot(path, dest string) error { return extractTarGz(path, dest, true) }

func ExtractTarGzFlat(path, dest string) error { return extractTarGz(path, dest, false) }

func extractTarGz(path, dest string, stripRoot bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		if stripRoot {
			idx := strings.IndexByte(rel, '/')
			if idx < 0 {
				continue
			}
			rel = rel[idx+1:]
		}
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
			continue
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			resolved := filepath.Join(filepath.Dir(target), filepath.FromSlash(hdr.Linkname))
			if r, err := filepath.Rel(dest, resolved); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(filepath.FromSlash(hdr.Linkname), target); err != nil {
				return err
			}
		}
	}
}
