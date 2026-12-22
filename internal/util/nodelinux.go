package util

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DownloadAndExtractTarGz fetches a tar.gz and unpacks it as-is into dest.
func DownloadAndExtractTarGz(url, dest string) error {
	tmp, err := downloadToTemp(url)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	return ExtractTarGzFlat(tmp, dest)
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
	_, _, url := nodeUnixArtifact(runtime.GOOS, arch, v)
	tarPath, err := downloadToTemp(url)
	if err != nil {
		L.Err("Node download failed: " + err.Error())
		return false
	}
	defer os.Remove(tarPath)

	dest := nodeUnixInstallDir()
	_ = os.RemoveAll(dest)
	if err := extractTarGzStripRoot(tarPath, dest); err != nil {
		L.Err("Node extract failed: " + err.Error())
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

// withinDir reports whether target is dest itself or lives underneath it.
// Both paths must already be absolute and clean.
func withinDir(dest, target string) bool {
	rel, err := filepath.Rel(dest, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkSymlinkWithinDest verifies that the symlink at linkPath does not
// resolve outside dest. The target is checked lexically (which also covers
// dangling links) and, when it can be fully resolved, through
// filepath.EvalSymlinks so chained links cannot hide an escape.
func checkSymlinkWithinDest(dest, linkPath string) error {
	raw, err := os.Readlink(linkPath)
	if err != nil {
		return err
	}
	resolved := filepath.FromSlash(raw)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(filepath.Dir(linkPath), resolved)
	}
	if !withinDir(dest, resolved) {
		return fmt.Errorf("tar: %q links outside the destination via %q", linkPath, raw)
	}
	if actual, err := filepath.EvalSymlinks(linkPath); err == nil && !withinDir(dest, actual) {
		return fmt.Errorf("tar: %q links outside the destination via %q", linkPath, raw)
	}
	return nil
}

// checkPathWithinDest walks every existing component of target below dest
// and fails if any of them is a symlink resolving outside dest. It is the
// write-through guard: creating or truncating a file whose path traverses
// such a link would land outside the destination even when the entry name
// itself is local.
func checkPathWithinDest(dest, target string) error {
	if !withinDir(dest, target) {
		return fmt.Errorf("tar: path %q escapes the destination", target)
	}
	rel, err := filepath.Rel(dest, target)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	cur := dest
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			// A missing component means nothing below it exists yet,
			// so no symlink further down can redirect the write.
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if err := checkSymlinkWithinDest(dest, cur); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateLinkTarget rejects a symlink or hardlink entry whose target is
// absolute or resolves outside dest. linkDir is the directory a relative
// symlink target is resolved against (the link's own directory); hardlink
// targets are archive member names and are resolved against dest instead.
func validateLinkTarget(dest, linkDir, name, linkname string) error {
	slash := strings.TrimPrefix(linkname, "./")
	if strings.HasPrefix(slash, "/") || filepath.IsAbs(filepath.FromSlash(linkname)) {
		return fmt.Errorf("tar: link %q has absolute target %q", name, linkname)
	}
	resolved := filepath.Join(linkDir, filepath.FromSlash(linkname))
	if !withinDir(dest, resolved) {
		return fmt.Errorf("tar: link %q target %q escapes the destination", name, linkname)
	}
	return nil
}

func extractTarGz(path, dest string, stripRoot bool) error {
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	// Canonicalise dest before any containment comparison: on Windows the
	// temp dir can carry an 8.3 short name (RUNNER~1) while EvalSymlinks
	// returns the long form, and on macOS /var resolves to /private/var.
	// Comparing a resolved link target against the uncanonicalised dest
	// then reads a contained link as escaping.
	if err := os.MkdirAll(destAbs, 0o755); err != nil {
		return err
	}
	if canonical, err := filepath.EvalSymlinks(destAbs); err == nil {
		destAbs = canonical
	}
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
		target := filepath.Join(destAbs, filepath.FromSlash(rel))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := checkPathWithinDest(destAbs, target); err != nil {
				return err
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := checkPathWithinDest(destAbs, filepath.Dir(target)); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			// Re-check now the parent exists, and include target itself:
			// an existing symlink at either place would redirect the
			// truncating write outside dest.
			if err := checkPathWithinDest(destAbs, target); err != nil {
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
			// filepath.Join alone is not a containment check here: it
			// keeps an absolute linkname lexically "inside" dest while
			// os.Symlink would create the link pointing outside verbatim.
			if err := validateLinkTarget(destAbs, filepath.Dir(target), hdr.Name, hdr.Linkname); err != nil {
				return err
			}
			if err := checkPathWithinDest(destAbs, filepath.Dir(target)); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(filepath.FromSlash(hdr.Linkname), target); err != nil {
				return err
			}
		case tar.TypeLink:
			// Hardlink targets name another archive member, so they are
			// resolved against dest. Escaping targets are rejected even
			// though hardlinks are not materialised (as before, in-dest
			// hardlink entries are skipped rather than created).
			if err := validateLinkTarget(destAbs, destAbs, hdr.Name, hdr.Linkname); err != nil {
				return err
			}
		}
	}
}
