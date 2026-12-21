package util

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// VersionInfo holds installed/latest for one tool. Pointers map to TS null.
type VersionInfo struct {
	Installed *string `json:"installed"`
	Latest    *string `json:"latest"`
	Channel   string  `json:"channel"`
	Present   bool    `json:"present"`
}

type cacheShape struct {
	Ts  int64                  `json:"ts"`
	Map map[string]VersionInfo `json:"map"`
	// EntryTs is the per-entry fetch time. The global Ts alone let one
	// tool's successful refresh re-stamp (launder) every other entry's
	// TTL, so a failing tool's stale "latest" could be extended
	// indefinitely. Entries written before EntryTs existed fall back
	// to the global Ts.
	EntryTs map[string]int64 `json:"entryTs,omitempty"`
}

func (c *cacheShape) entryFetchedAt(id string) int64 {
	if c.EntryTs != nil {
		if ts, ok := c.EntryTs[id]; ok {
			return ts
		}
	}
	return c.Ts
}

func (c *cacheShape) entryFresh(id string, now time.Time) bool {
	return now.Sub(time.UnixMilli(c.entryFetchedAt(id))) <= cacheTTL
}

func cachePath() string {
	home := Home()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cache", "tokless", "versions.json")
}

// VersionCachePath is the versions.json cache path (for tokless info).
func VersionCachePath() string { return cachePath() }

const cacheTTL = 6 * time.Hour

func loadCache() (*cacheShape, bool) {
	p := cachePath()
	if p == "" {
		return nil, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	var obj cacheShape
	if json.Unmarshal(b, &obj) != nil {
		return nil, false
	}
	fresh := time.Since(time.UnixMilli(obj.Ts)) <= cacheTTL
	return &obj, fresh
}

// VersionCacheReadOnly makes saveCache a no-op for doctor and --dry-run.
var VersionCacheReadOnly bool

func saveCache(m map[string]VersionInfo, entryTs map[string]int64) {
	if VersionCacheReadOnly {
		return
	}
	p := cachePath()
	if p == "" || VersionCacheReadOnly {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	var maxTs int64
	for _, ts := range entryTs {
		if ts > maxTs {
			maxTs = ts
		}
	}
	b, _ := json.MarshalIndent(cacheShape{Ts: maxTs, Map: m, EntryTs: entryTs}, "", "  ")
	_ = os.WriteFile(p, b, 0o644)
}

func fetchJSON(u string, out any) bool {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "tokless")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(resp.Body).Decode(out) == nil
}

func strp(s string) *string { return &s }

func pypiLatest(pkg string) *string {
	var data struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if !fetchJSON("https://pypi.org/pypi/"+url.QueryEscape(pkg)+"/json", &data) {
		return nil
	}
	return strp(data.Info.Version)
}

func npmLatest(pkg string) *string {
	// Primary: ask npm itself, so the user's registry/mirror/proxy/auth from
	// .npmrc are honored (a hardcoded npmjs.org GET ignores all of that and
	// fails on mirrored/proxied networks where npm install works fine).
	if v := npmViewLatest(pkg); v != nil {
		return v
	}
	// Fallback (npm not on PATH): direct registry GET against the configured base.
	var data struct {
		DistTags struct {
			Latest string `json:"latest"`
		} `json:"dist-tags"`
	}
	if !fetchJSON(npmRegistryBase()+url.QueryEscape(pkg), &data) {
		return nil
	}
	if data.DistTags.Latest == "" {
		return nil
	}
	return strp(data.DistTags.Latest)
}

func npmViewLatest(pkg string) *string {
	if m := reSemver.FindStringSubmatch(npmViewField(pkg+"@latest", "version")); m != nil {
		return strp(m[1])
	}
	return nil
}

func npmViewFields(spec string, fields ...string) map[string]string {
	if bun := installerBun(); bun != "" {
		return bunViewFields(bun, spec, fields...)
	}
	npmBin := resolveNpmBinary()
	if npmBin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, npmBin, append([]string{"info", spec}, append(fields, "--json")...)...)
	HideWindow(c)
	c.Env = append(os.Environ(), "NPM_CONFIG_PREFER_OFFLINE=false", "NPM_CONFIG_PREFER_ONLINE=true")
	out, err := CappedOutput(c)
	if err != nil {
		return nil
	}
	res := map[string]string{}
	raw := bytes.TrimSpace(out)
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		for k, v := range obj {
			if s, ok := v.(string); ok {
				res[k] = s
			}
		}
	} else if len(fields) == 1 {
		res[fields[0]] = strings.Trim(string(raw), "\"")
	}
	return res
}

func npmViewField(spec, field string) string { return npmViewFields(spec, field)[field] }

func githubLatestRelease(repo string) *string {
	var data struct {
		TagName string `json:"tag_name"`
		Name    string `json:"name"`
	}
	if !fetchJSON("https://api.github.com/repos/"+repo+"/releases/latest", &data) {
		return nil
	}
	tag := data.TagName
	if tag == "" {
		tag = data.Name
	}
	if tag == "" {
		return nil
	}
	return strp(strings.TrimPrefix(tag, "v"))
}

var reSemver = regexp.MustCompile(`(\d+\.\d+\.\d+)`)

func rtkInstalledVersion() *string {
	p := ResolveRtkBin()
	if p == "" {
		return nil
	}
	r := Run(p, []string{"--version"}, RunOptions{Capture: true})
	src := r.Stdout
	if src == "" {
		src = r.Stderr
	}
	if m := reSemver.FindStringSubmatch(src); m != nil {
		return strp(m[1])
	}
	return nil
}

var runNpmLs = func(npmBin, pkg string) ExecResult {
	return Run(npmBin, []string{"ls", "-g", "--depth=0", "--json", pkg}, RunOptions{Capture: true})
}

func npmInstalledVersion(pkg string) *string {
	prefix := npmPrefix()
	userPrefix := userLocalNpmPrefix()
	if dir := npmPkgDirFromPrefixes(pkg, prefix, userPrefix); dir != "" {
		if v := readPkgVersion(filepath.Join(dir, "package.json")); v != nil {
			return v
		}
	}

	npmBin := ResolveNpmBinary()
	if npmBin != "" {
		r := runNpmLs(npmBin, pkg)
		var j struct {
			Dependencies map[string]struct {
				Version string `json:"version"`
			} `json:"dependencies"`
		}
		if json.Unmarshal([]byte(r.Stdout), &j) == nil {
			if d, ok := j.Dependencies[pkg]; ok && d.Version != "" {
				return strp(d.Version)
			}
		}
		if v := npmPrefixInstalledVersion(prefix, pkg); v != nil {
			return v
		}
		if v := npmPrefixInstalledVersion(userPrefix, pkg); v != nil {
			return v
		}
	}
	return bunInstalledVersion(pkg)
}

func NpmInstalledVersionExported(pkg string) *string { return npmInstalledVersion(pkg) }

// bunInstalledVersion resolves a bun-linked bin (e.g. ~/.bun/bin/<pkg>) to its
// package.json and reads the version. Also checks ~/.bun/install/global.
func bunInstalledVersion(pkg string) *string {

	// 1. Resolve symlink: ~/.bun/bin/<pkg> -> ../../node_modules/<pkg>/...
	binLink := filepath.Join(BunHome(), "bin", pkg)
	if real, err := filepath.EvalSymlinks(binLink); err == nil && real != "" {
		dir := filepath.Dir(real)
		if v := readPkgVersion(filepath.Join(dir, "package.json")); v != nil {
			return v
		}
	}
	// 2. Bun global install: ~/.bun/install/global/node_modules/<pkg>/package.json
	if v := readPkgVersion(filepath.Join(BunHome(), "install", "global", "node_modules", pkg, "package.json")); v != nil {
		return v
	}
	return nil
}

func readPkgVersion(pj string) *string {
	b, err := os.ReadFile(pj)
	if err != nil {
		return nil
	}
	var p struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &p) != nil || p.Version == "" {
		return nil
	}
	return strp(p.Version)
}

// GatherVersions returns version info for all tools, cached for 6h.
func GatherVersions() map[string]VersionInfo { return gatherVersions(false) }

func GatherVersionsForce() map[string]VersionInfo { return gatherVersions(true) }

func GatherVersionsForceFor(ids []string) map[string]VersionInfo { return gatherVersions(true, ids...) }

var versionChannels = map[string]string{"rtk": "github", "codegraph": "npm", "context-mode": "npm", "tokless": "npm", "headroom": "uv", "projectmem": "uv"}

// gatherVersions probes ids (all tools when empty).
func gatherVersions(force bool, ids ...string) map[string]VersionInfo {
	if os.Getenv("TOKLESS_TEST") == "1" {
		all := map[string]VersionInfo{
			"rtk":          {Installed: strp("0.43.0"), Latest: strp("0.43.0"), Channel: "github", Present: false},
			"codegraph":    {Installed: nil, Latest: strp("1.1.6"), Channel: "npm", Present: false},
			"context-mode": {Installed: strp("1.0.169"), Latest: strp("1.0.169"), Channel: "npm", Present: false},
			"headroom":     {Installed: strp("0.35.0"), Latest: strp("0.35.0"), Channel: "uv", Present: HeadroomInstalled()},
			"tokless":      {Installed: strp("0.1.0"), Latest: strp("0.1.0"), Channel: "npm", Present: false},
			"projectmem":   {Installed: strp("0.3.4"), Latest: strp("0.3.4"), Channel: "uv", Present: false},
		}
		if len(ids) == 0 {
			return all
		}
		out := map[string]VersionInfo{}
		for id, v := range all {
			if slices.Contains(ids, id) {
				out[id] = v
			}
		}
		return out
	}
	if len(ids) == 0 {
		ids = toolIDs
	}
	// Latest (slow, network) is cached; installed (fast, local) is always live.
	latest := cachedLatestFor(force, ids)
	out := map[string]VersionInfo{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, id := range ids {
		ch, ok := versionChannels[id]
		if !ok {
			continue
		}
		wg.Add(1)
		go func(id, ch string) {
			defer wg.Done()
			installed := InstalledVersionFor(id)
			present := installed != nil
			switch id {
			case "headroom":
				present = HeadroomInstalled()
			case "projectmem":
				present = ProjectmemInstalled()
			}
			mu.Lock()
			out[id] = VersionInfo{Installed: installed, Latest: latest[id], Channel: ch, Present: present}
			mu.Unlock()
		}(id, ch)
	}
	wg.Wait()
	return out
}

// LatestVersionFor returns one tool's latest available version (cached).
func LatestVersionFor(id string) *string {
	return cachedLatest(false)[id]
}

// InstalledVersionFor reads one tool's live installed version (nil if absent).
func InstalledVersionFor(id string) *string {
	switch id {
	case "rtk":
		return rtkInstalledVersion()
	case "codegraph":
		return npmInstalledVersion("@colbymchenry/codegraph")
	case "context-mode":
		return npmInstalledVersion("context-mode")
	case "headroom":
		return HeadroomInstalledVersion()
	case "projectmem":
		return ProjectmemInstalledVersion()
	case "tokless":
		return npmInstalledVersion("tokless")
	}
	return nil
}

// InstalledPathFor returns a tool's on-disk path, or "" if missing.
func InstalledPathFor(id string) string {
	switch id {
	case "rtk":
		return ResolveRtkBin()
	case "codegraph":
		return npmPkgDir("@colbymchenry/codegraph")
	case "context-mode":
		return npmPkgDir("context-mode")
	case "tokless":
		return npmPkgDir("tokless")
	case "headroom":
		if !HeadroomInstalled() {
			return ""
		}
		return HeadroomBin()
	case "projectmem":
		return uvToolPath("projectmem", "pjm")
	}
	return ""
}

// uvToolPath returns the uv-installed tool's bin path for id, or "".
func uvToolPath(id, exe string) string {
	if exe == "" {
		return ""
	}
	for _, tools := range headroomUVToolDirs() {
		bin := filepath.Join(tools, id, "bin", exe)
		if Exists(bin) {
			return bin
		}
	}
	return ""
}

// npmPkgDir finds a global npm/bun package directory.
func npmPkgDir(pkg string) string {
	return npmPkgDirFromPrefixes(pkg, npmPrefix(), userLocalNpmPrefix())
}

func npmPkgDirFromPrefixes(pkg, npmPrefix, userPrefix string) string {
	var dirs []string
	for _, prefix := range []string{npmPrefix, userPrefix} {
		if prefix == "" {
			continue
		}
		if IsWin {
			dirs = append(dirs, filepath.Join(prefix, "node_modules", pkg))
		} else {
			dirs = append(dirs, filepath.Join(prefix, "lib", "node_modules", pkg))
		}
	}
	dirs = append(dirs, filepath.Join(BunHome(), "install", "global", "node_modules", pkg))
	if npmBin := resolveNpmBinary(); npmBin != "" && filepath.Base(filepath.Dir(npmBin)) == "bin" {
		prefix := filepath.Dir(filepath.Dir(npmBin))
		if IsWin {
			dirs = append(dirs, filepath.Join(prefix, "node_modules", pkg))
		} else {
			dirs = append(dirs, filepath.Join(prefix, "lib", "node_modules", pkg))
		}
	}
	for _, d := range dirs {
		if Exists(filepath.Join(d, "package.json")) {
			return d
		}
	}
	return ""
}

var toolIDs = []string{"rtk", "codegraph", "context-mode", "tokless", "headroom", "projectmem"}

var latestFetcher = fetchLatestFor

// fetchLatestFor resolves one tool's latest upstream version (nil on failure).
func fetchLatestFor(id string) *string {
	switch id {
	case "rtk":
		return githubLatestRelease("rtk-ai/rtk")
	case "codegraph":
		return npmLatest("@colbymchenry/codegraph")
	case "context-mode": // capped at the supported major
		if v, err := ContextModeLatestVersion(); err == nil {
			return &v
		}
		return nil
	case "tokless":
		return npmLatest("tokless")
	case "headroom":
		return pypiLatest("headroom-ai")
	case "projectmem":
		return pypiLatest("projectmem")
	}
	return nil
}

// cachedLatest returns the latest-version lookups, cached to disk (6h TTL).
func cachedLatest(force bool) map[string]*string { return cachedLatestFor(force, toolIDs) }

func cachedLatestFor(force bool, ids []string) map[string]*string {
	if os.Getenv("TOKLESS_TEST") == "1" {
		m := map[string]*string{}
		for k, v := range GatherVersions() {
			m[k] = v.Latest
		}
		return m
	}

	cache, _ := loadCache()
	now := time.Now()
	result := map[string]*string{}
	if cache != nil {
		for k, v := range cache.Map {
			if v.Latest != nil {
				result[k] = v.Latest
			}
		}
	}

	// Fetch needed ids in parallel; npm CLI spawn is heavy, so pay it once in
	// wall-clock time rather than once per tool.
	var todo []string
	for _, id := range ids {
		if result[id] != nil && !force && cache != nil && cache.entryFresh(id, now) {
			continue
		}
		todo = append(todo, id)
	}
	fetchedIDs := map[string]bool{}
	if len(todo) > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		got := make(map[string]*string, len(todo))
		for _, id := range todo {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				if v := latestFetcher(id); v != nil {
					mu.Lock()
					got[id] = v
					mu.Unlock()
				}
			}(id)
		}
		wg.Wait()
		for id, v := range got {
			result[id] = v
			fetchedIDs[id] = true
		}
	}

	// Persist only when at least one fetch succeeded, and stamp only
	// the entries actually fetched: a forced refresh where every fetch
	// fails must not re-stamp the cache and suppress retries for
	// another TTL, and one tool's success must not extend another
	// tool's stale entry.
	if len(fetchedIDs) > 0 {
		store := map[string]VersionInfo{}
		entryTs := map[string]int64{}
		stamp := time.Now().UnixMilli()
		for k, v := range result {
			if v != nil {
				store[k] = VersionInfo{Latest: v}
				if fetchedIDs[k] {
					entryTs[k] = stamp
				} else if cache != nil {
					entryTs[k] = cache.entryFetchedAt(k)
				} else {
					entryTs[k] = stamp
				}
			}
		}
		saveCache(store, entryTs)
	}
	return result
}

func parseSemverParts(s string) []int {
	s = strings.TrimPrefix(s, "v")
	parts := strings.Split(s, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, _ := strconv.Atoi(p)
		out[i] = n
	}
	return out
}

// SemverCompare returns -1/0/1 comparing two version strings.
func SemverCompare(a, b *string) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	pa, pb := parseSemverParts(*a), parseSemverParts(*b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		da, db := 0, 0
		if i < len(pa) {
			da = pa[i]
		}
		if i < len(pb) {
			db = pb[i]
		}
		if da != db {
			if da > db {
				return 1
			}
			return -1
		}
	}
	return 0
}

func SemverGte(a, b string) bool { return SemverCompare(&a, &b) >= 0 }

func CountOutdated(m map[string]VersionInfo) int {
	n := 0
	for _, v := range m {
		if v.Installed != nil && v.Latest != nil && SemverCompare(v.Installed, v.Latest) < 0 {
			n++
		}
	}
	return n
}

func BustVersionCache() {
	_ = os.Remove(cachePath())
}
