package util

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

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
	dest := nodeUnixInstallDir()
	if err := installNodeInto(dest, ""); err != nil {
		L.Err(err.Error())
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

func extractTarGz(archive, dest string, stripRoot bool) error {
	f, err := os.Open(archive)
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
		if hasSymlinkParent(dest, rel) {
			return fmt.Errorf("archive entry %s goes through a symlink", hdr.Name)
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
			_ = os.Remove(target) // never write through a symlink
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
			if path.IsAbs(hdr.Linkname) || filepath.IsAbs(hdr.Linkname) {
				continue
			}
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

// hasSymlinkParent reports whether a directory between dest and rel is a symlink.
func hasSymlinkParent(dest, rel string) bool {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if info, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(dir))); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}
