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
	Assets []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

// latestMinGit resolves the latest MinGit zip from git-for-windows.
func latestMinGit() (ghAsset, bool) {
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
	return pickMinGitAsset(assetList(rel))
}

type ghAsset struct{ Name, URL, SHA256 string }

func assetList(rel ghRelease) []ghAsset {
	out := make([]ghAsset, 0, len(rel.Assets))
	for _, a := range rel.Assets {
		out = append(out, ghAsset{a.Name, a.BrowserDownloadURL, strings.TrimPrefix(a.Digest, "sha256:")})
	}
	return out
}

// pickMinGitAsset prefers the busybox MinGit zip, falls back to plain 64-bit.
func pickMinGitAsset(assets []ghAsset) (ghAsset, bool) {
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
	asset, ok := latestMinGit()
	if !ok {
		L.Err("couldn't resolve a MinGit download from git-for-windows releases")
		return false
	}
	L.Info("Downloading MinGit from github.com/git-for-windows…")
	dest := gitInstallDir()
	stage := dest + ".new"
	defer os.RemoveAll(stage)
	if err := unpackVerified(asset.URL, asset.Name, asset.SHA256+" "+asset.Name, stage, false); err != nil {
		L.Err("MinGit install failed: " + err.Error())
		return false
	}
	if !Exists(filepath.Join(stage, "cmd", "git.exe")) {
		L.Err("MinGit zip didn't contain cmd/git.exe")
		return false
	}
	if err := swapIntoPlace(stage, dest); err != nil {
		L.Err("MinGit install failed: " + err.Error())
		return false
	}
	bin := filepath.Join(dest, "cmd")
	PrependProcessPath(bin)
	persistWindowsPathDirs([]string{bin})
	return true
}
