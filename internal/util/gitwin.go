package util

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// minGitAsset matches the portable MinGit zip for 64-bit Windows.
var (
	minGitBusybox = regexp.MustCompile(`^MinGit-.*-busybox-64-bit\.zip$`)
	minGitPlain   = regexp.MustCompile(`^MinGit-.*-64-bit\.zip$`)
)

const gitReleasesURL = "https://api.github.com/repos/git-for-windows/git/releases/latest"

type ghRelease struct {
	Body   string `json:"body"`
	Assets []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		// Digest is the "sha256:<hex>" digest GitHub reports per asset.
		Digest string `json:"digest"`
	} `json:"assets"`
}

// minGitDownloadURL resolves the latest MinGit zip from git-for-windows.
func minGitDownloadURL() (string, bool) {
	asset, ok := minGitAsset()
	if !ok {
		return "", false
	}
	return asset.URL, true
}

// minGitAsset resolves the latest MinGit zip together with the SHA-256
// upstream publishes for it. git-for-windows publishes a SHA-256 for every
// release asset in two places on the same release: the per-asset digest in
// the GitHub API response and the filename/SHA-256 table in the release
// notes body. Either source is accepted; when neither carries a sum for
// the chosen asset, Sum stays empty and the installer fails closed rather
// than installing an unverified archive.
func minGitAsset() (ghAsset, bool) {
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest(http.MethodGet, gitReleasesURL, nil)
	if err != nil {
		return ghAsset{}, false
	}
	req.Header.Set("User-Agent", "tokless")
	resp, err := client.Do(req)
	if err != nil {
		return ghAsset{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ghAsset{}, false
	}
	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return ghAsset{}, false
	}
	return pickMinGitAssetFull(assetList(rel))
}

type ghAsset struct {
	Name, URL string
	// Sum is the published lowercase hex SHA-256 for the asset, or "".
	Sum string
}

func assetList(rel ghRelease) []ghAsset {
	out := make([]ghAsset, 0, len(rel.Assets))
	for _, a := range rel.Assets {
		sum := strings.TrimPrefix(strings.TrimSpace(a.Digest), "sha256:")
		if sum == "" {
			sum = checksumFromReleaseBody(rel.Body, a.Name)
		}
		out = append(out, ghAsset{Name: a.Name, URL: a.BrowserDownloadURL, Sum: strings.ToLower(sum)})
	}
	return out
}

var sha256HexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// checksumFromReleaseBody finds the SHA-256 published for name in a
// release-notes table (a line naming the asset alongside a 64-hex digest).
func checksumFromReleaseBody(body, name string) string {
	for _, line := range strings.Split(body, "\n") {
		if !strings.Contains(line, name) {
			continue
		}
		for _, field := range strings.FieldsFunc(line, func(r rune) bool {
			return r == '|' || r == ' ' || r == '\t' || r == '`'
		}) {
			if sha256HexRe.MatchString(field) {
				return field
			}
		}
	}
	return ""
}

// pickMinGitAsset prefers the busybox MinGit zip, falls back to plain 64-bit.
func pickMinGitAsset(assets []ghAsset) (string, bool) {
	asset, ok := pickMinGitAssetFull(assets)
	if !ok {
		return "", false
	}
	return asset.URL, true
}

// pickMinGitAssetFull is pickMinGitAsset returning the whole asset,
// including its published checksum when upstream provides one.
func pickMinGitAssetFull(assets []ghAsset) (ghAsset, bool) {
	for _, a := range assets {
		if minGitBusybox.MatchString(a.Name) {
			return a, true
		}
	}
	for _, a := range assets {
		if minGitPlain.MatchString(a.Name) {
			return a, true
		}
	}
	return ghAsset{}, false
}

// gitInstallDir is the user-local home for the zip-installed MinGit.
func gitInstallDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = filepath.Join(Home(), "AppData", "Local")
	}
	return filepath.Join(base, "tokless", "git")
}

// installGitWindowsZip installs MinGit without winget/UAC.
func installGitWindowsZip() bool {
	asset, ok := minGitAsset()
	if !ok {
		L.Err("couldn't resolve a MinGit download from git-for-windows releases")
		return false
	}
	if asset.Sum == "" {
		// Fail closed: no published SHA-256 for this asset in the release
		// digest or release notes, so there is nothing to verify against.
		L.Err("no published SHA-256 for " + asset.Name + "; refusing to install an unverified MinGit download")
		return false
	}
	L.Info("Downloading MinGit from github.com/git-for-windows…")
	zipPath, err := downloadToTemp(asset.URL)
	if err != nil {
		L.Err("MinGit download failed: " + err.Error())
		return false
	}
	defer os.Remove(zipPath)
	if err := verifySha256(zipPath, asset.Name, asset.Sum+"  "+asset.Name); err != nil {
		L.Err("MinGit checksum verification failed: " + err.Error())
		return false
	}

	dest := gitInstallDir()
	stage, err := stagingDirFor(dest)
	if err != nil {
		L.Err("MinGit staging failed: " + err.Error())
		return false
	}
	defer os.RemoveAll(stage)
	if err := extractZipFlat(zipPath, stage); err != nil {
		L.Err("MinGit extract failed: " + err.Error())
		return false
	}
	if !Exists(filepath.Join(stage, "cmd", "git.exe")) {
		L.Err("MinGit zip didn't contain cmd/git.exe")
		return false
	}
	if err := swapDirIntoPlace(stage, dest); err != nil {
		L.Err("MinGit install swap failed: " + err.Error())
		return false
	}
	bin := filepath.Join(dest, "cmd")
	if !Exists(filepath.Join(bin, "git.exe")) {
		L.Err("MinGit zip didn't contain cmd/git.exe")
		return false
	}
	PrependProcessPath(bin)
	persistWindowsPathDirs([]string{bin})
	return true
}
