package util

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ExecResult mirrors the TS { code, stdout, stderr } shape.
type ExecResult struct {
	Code   int
	Stdout string
	Stderr string
}

// RunOptions controls stdio handling for Run.
type RunOptions struct {
	Capture bool
	Quiet   bool
	Cwd     string
	Env     []string
	Ctx     context.Context
}

// maxCaptureBytes bounds each captured stream. A chatty or hung child
// (npm install spew, a server printing in a loop) must not OOM the parent;
// output past the cap is drained and discarded so the child never blocks
// on a full pipe, and a truncation marker is appended.
const maxCaptureBytes = 10 << 20 // 10 MiB

// CappedBuffer holds at most maxCaptureBytes of a child's output.
type CappedBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *CappedBuffer) Write(p []byte) (int, error) {
	if room := maxCaptureBytes - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil // always consume: draining prevents pipe deadlock
}

func (b *CappedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + fmt.Sprintf("\n[tokless: output truncated at %d MiB]", maxCaptureBytes>>20)
	}
	return b.buf.String()
}

// CappedOutput is exec.Cmd.Output with stdout capped at maxCaptureBytes.
// Stderr discarded; ExitError.Stderr not set.
func CappedOutput(c *exec.Cmd) ([]byte, error) {
	var out CappedBuffer
	c.Stdout = &out
	err := c.Run()
	return []byte(out.String()), err
}

// CappedCombinedOutput is exec.Cmd.CombinedOutput with output capped at maxCaptureBytes.
func CappedCombinedOutput(c *exec.Cmd) ([]byte, error) {
	var out CappedBuffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	return []byte(out.String()), err
}

// Run executes a command; Capture pipes stdio, Quiet discards it, else inherit.
func Run(cmd string, args []string, opts RunOptions) ExecResult {
	c := exec.Command(cmd, args...)
	if opts.Capture || opts.Quiet {
		// Piped/discarded spawn: no console window. Inherit mode is a
		// foreground command the user watches, so it stays visible.
		HideWindow(c)
	}
	if opts.Ctx != nil {
		prepareCommandForTreeKill(c)
	}
	if opts.Cwd != "" {
		c.Dir = opts.Cwd
	}
	if opts.Env != nil {
		c.Env = append(os.Environ(), opts.Env...)
	}
	var outBuf, errBuf CappedBuffer
	if opts.Capture {
		c.Stdout = &outBuf
		c.Stderr = &errBuf
	} else if opts.Quiet {
		// discard
	} else {
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		c.Stdin = os.Stdin
	}
	err := runCmd(c, opts.Ctx)
	res := ExecResult{Stdout: outBuf.String(), Stderr: errBuf.String()}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			res.Code = ee.ExitCode()
		} else {
			// spawn failure (ENOENT etc.)
			res.Code = 127
			res.Stderr += err.Error()
		}
		return res
	}
	res.Code = 0
	return res
}

// PrepareCommandForTreeKill puts c in its own process group (unix) so
// KillProcessTree can reap grandchildren, e.g. behind cmd /c shims.
func PrepareCommandForTreeKill(c *exec.Cmd) { prepareCommandForTreeKill(c) }

// KillProcessTree force-kills c and its descendants.
func KillProcessTree(c *exec.Cmd) { killProcessTree(c) }

func runCmd(c *exec.Cmd, ctx context.Context) error {
	if ctx == nil {
		return c.Run()
	}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		killProcessTree(c)
		return <-done
	}
}

// executableExts are the PATHEXT entries exec.Command can actually run.
// PATHEXT often also lists .PS1/.VBS/.JS etc.; returning those gives a path
// that cannot be spawned directly.
var executableExts = map[string]bool{".exe": true, ".cmd": true, ".bat": true, ".com": true}

// whichCache memoizes Which per PATH/PATHEXT snapshot. Doctor/update call
// Which dozens of times; each uncached call stats every PATH dir per
// PATHEXT entry. Any PATH change (PrependProcessPath included) misses.
// IsWin is part of the key: it selects the separator, PATHEXT filtering
// and quote trimming, so a result cached under one mode must never be
// served under the other.
var (
	whichMu    sync.Mutex
	whichCache = map[string]string{}
)

func whichCacheKey(bin, pathEnv string) string {
	win := "0"
	if IsWin {
		win = "1"
	}
	return bin + "\x00" + pathEnv + "\x00" + os.Getenv("PATHEXT") + "\x00" + win
}

// Which finds an executable on PATH, honoring PATHEXT on Windows.
func Which(bin string) string {
	pathEnv := os.Getenv("PATH")
	key := whichCacheKey(bin, pathEnv)
	whichMu.Lock()
	if cached, ok := whichCache[key]; ok {
		whichMu.Unlock()
		return cached
	}
	whichMu.Unlock()
	found := whichUncached(bin, pathEnv)
	// Only hits are cached: a miss can become a hit without PATH changing
	// when an installer drops the binary into a dir already on PATH
	// (EnsureUV bootstraps uv exactly that way).
	if found != "" {
		whichMu.Lock()
		if len(whichCache) > 512 {
			whichCache = map[string]string{}
		}
		whichCache[key] = found
		whichMu.Unlock()
	}
	return found
}

func whichUncached(bin, pathEnv string) string {
	var exts []string
	sep := ":"
	if IsWin {
		sep = ";"
		pe := os.Getenv("PATHEXT")
		if pe == "" {
			pe = ".EXE;.CMD;.BAT"
		}
		if executableExts[strings.ToLower(filepath.Ext(bin))] {
			exts = []string{""} // already has an extension; do not append another
		} else {
			for _, e := range strings.Split(pe, ";") {
				// Lowercase: PATHEXT is usually uppercase (.EXE) but the
				// file on disk may not be, and case-sensitive filesystems
				// (and tests simulating Windows on Linux) would miss it.
				if e = strings.ToLower(strings.TrimSpace(e)); executableExts[e] {
					exts = append(exts, e)
				}
			}
			exts = append(exts, "") // bare name matches MSYS-style extensionless binaries
		}
	} else {
		exts = []string{""}
	}
	for _, dir := range strings.Split(pathEnv, sep) {
		if IsWin {
			dir = strings.Trim(strings.TrimSpace(dir), `"`) // quoted PATH entries are legal on Windows
		}
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			p := filepath.Join(dir, bin+ext)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p
			}
		}
	}
	return ""
}

func FindBinary(bin string, extraDirs []string) string {
	if p := Which(bin); p != "" {
		return p
	}
	names := []string{bin}
	if IsWin && !executableExts[strings.ToLower(filepath.Ext(bin))] {
		names = []string{bin + ".exe", bin + ".cmd", bin + ".bat", bin}
	}
	for _, dir := range extraDirs {
		if dir == "" {
			continue
		}
		for _, n := range names {
			p := filepath.Join(dir, n)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				PrependProcessPath(dir)
				return p
			}
		}
	}
	return ""
}

// PrependProcessPath puts dir at the front of this process's PATH (idempotent).
func PrependProcessPath(dir string) {
	sep := ":"
	if IsWin {
		sep = ";"
	}
	cur := os.Getenv("PATH")
	for _, d := range strings.Split(cur, sep) {
		if d == dir {
			return
		}
	}
	os.Setenv("PATH", dir+sep+cur)
}

// WhichAny returns the first found bin and its path.
func WhichAny(bins []string) (string, string) {
	for _, b := range bins {
		if p := Which(b); p != "" {
			return b, p
		}
	}
	return "", ""
}

// RtkInstallDirs returns well-known rtk install locations.
func RtkInstallDirs() []string {
	if IsWin {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return []string{filepath.Join(local, "rtk", "bin")}
		}
		return nil
	}
	return []string{filepath.Join(Home(), ".local", "bin")}
}

// binaryHealthyTimeout bounds --version probes so a hung binary cannot hang
// the caller; generous enough for a first run under AV/Gatekeeper scans.
var binaryHealthyTimeout = 8 * time.Second

type binaryHealthEntry struct {
	Size int64 `json:"size"`
	Mod  int64 `json:"mod"`
	OK   bool  `json:"ok"`
	Ts   int64 `json:"ts"`
}

// binaryHealthTTL bounds disk-cache staleness for shim targets that change
// without the shim file itself changing (npm .cmd wrappers). The entry is
// also keyed by size+mtime, so replacing the binary invalidates at once.
const binaryHealthTTL = time.Hour

var (
	binaryHealthMu  sync.Mutex
	binaryHealthMem = map[string]binaryHealthEntry{}
)

func binaryHealthCachePath() string {
	home := Home()
	if home == "" || os.Getenv("TOKLESS_TEST") == "1" {
		return ""
	}
	return filepath.Join(home, ".cache", "tokless", "binary-health.json")
}

func loadBinaryHealthDisk() map[string]binaryHealthEntry {
	path := binaryHealthCachePath()
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]binaryHealthEntry
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func storeBinaryHealthDisk(p string, entry binaryHealthEntry) {
	path := binaryHealthCachePath()
	if path == "" {
		return
	}
	m := loadBinaryHealthDisk()
	if m == nil {
		m = map[string]binaryHealthEntry{}
	}
	now := time.Now().UnixMilli()
	for k, v := range m {
		if now-v.Ts > binaryHealthTTL.Milliseconds() {
			delete(m, k)
		}
	}
	m[p] = entry
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	// Temp+rename: concurrent hook processes must not tear the cache file.
	tmp, err := os.CreateTemp(filepath.Dir(path), "binary-health-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return
	}
	if tmp.Close() != nil {
		os.Remove(tmpName)
		return
	}
	if os.Rename(tmpName, path) != nil {
		os.Remove(tmpName)
	}
}

// BinaryHealthyTimeout is the --version probe bound for callers outside util.
func BinaryHealthyTimeout() time.Duration { return binaryHealthyTimeout }

// rtkProbeTimeout bounds the --version probe in ResolveRtkBin.
var rtkProbeTimeout = 3 * time.Second

// BinaryHealthy probes --version for a dot — rejects shims and 0-byte files.
func BinaryHealthy(p string) bool {
	return binaryHealthyWithin(p, binaryHealthyTimeout)
}

// binaryHealthyWithin is BinaryHealthy with a caller-chosen probe bound.
// The result is cached in-process and on disk keyed by path+size+mtime:
// this runs in the per-shell-command rtk-rewrite hook (fresh process each
// time), where the probe spawn cost roughly as much as tokless startup
// itself. A cached verdict is only ever stored for a probe that ran to
// completion, so it is timeout-independent and safe to serve under any
// bound (serving it spawns nothing). A probe killed by its timeout is
// never cached: the binary may be slow-but-healthy under a looser bound,
// or only transiently hung, and a cached false would poison both the
// tight ResolveRtkBin probe and BinaryHealthy for the whole TTL.
func binaryHealthyWithin(p string, timeout time.Duration) bool {
	info, statErr := os.Stat(p)
	if statErr == nil {
		binaryHealthMu.Lock()
		entry, ok := binaryHealthMem[p]
		binaryHealthMu.Unlock()
		if !ok {
			if disk := loadBinaryHealthDisk(); disk != nil {
				entry, ok = disk[p]
			}
		}
		if ok && entry.Size == info.Size() && entry.Mod == info.ModTime().UnixNano() &&
			time.Since(time.UnixMilli(entry.Ts)) <= binaryHealthTTL {
			binaryHealthMu.Lock()
			binaryHealthMem[p] = entry
			binaryHealthMu.Unlock()
			return entry.OK
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r := Run(p, []string{"--version"}, RunOptions{Capture: true, Ctx: ctx})
	ok := r.Code == 0 && strings.Contains(r.Stdout, ".")
	if statErr == nil && ctx.Err() == nil {
		entry := binaryHealthEntry{Size: info.Size(), Mod: info.ModTime().UnixNano(), OK: ok, Ts: time.Now().UnixMilli()}
		binaryHealthMu.Lock()
		binaryHealthMem[p] = entry
		binaryHealthMu.Unlock()
		storeBinaryHealthDisk(p, entry)
	}
	return ok
}

// ResolveRtkBin finds a working rtk binary, surviving PATH drift. A binary that
// fails its probe is still returned: a slow first run under AV is not a missing rtk.
func ResolveRtkBin() string { return resolveRtkBin(true) }

// ResolveRtkBinFast is ResolveRtkBin without the --version probe, for the
// per-command rewrite hook: the rewrite call itself stays bounded.
func ResolveRtkBinFast() string { return resolveRtkBin(false) }

func resolveRtkBin(probe bool) string {
	if p := Which("rtk"); p != "" && (!probe || binaryHealthyWithin(p, rtkProbeTimeout)) {
		return p
	}
	sep := ":"
	if IsWin {
		sep = ";"
	}
	cur := os.Getenv("PATH")
	prefix := ""
	for _, d := range RtkInstallDirs() {
		if d == "" {
			continue
		}
		prefix += d + sep
	}
	if prefix != "" {
		os.Setenv("PATH", prefix+cur)
	}
	return Which("rtk")
}

// nodeBinCandidates returns well-known node bin dirs across version managers.
func nodeBinCandidates() []string {
	h := Home()
	var dirs []string
	nvmNode := filepath.Join(h, ".nvm", "versions", "node")
	if entries, err := os.ReadDir(nvmNode); err == nil {
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() {
				dirs = append(dirs, filepath.Join(nvmNode, entries[i].Name(), "bin"))
			}
		}
	}
	fnmDir := filepath.Join(h, ".fnm", "node-versions")
	if entries, err := os.ReadDir(fnmDir); err == nil {
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() {
				dirs = append(dirs, filepath.Join(fnmDir, entries[i].Name(), "installation", "bin"))
			}
		}
	}
	if d := os.Getenv("FNM_MULTISHELL_PATH"); d != "" {
		dirs = append(dirs, d)
	}
	dirs = append(dirs, filepath.Join(h, ".volta", "bin"))
	dirs = append(dirs, filepath.Join(h, ".asdf", "shims"))
	nDir := filepath.Join(h, ".n", "versions", "node")
	if entries, err := os.ReadDir(nDir); err == nil {
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() {
				dirs = append(dirs, filepath.Join(nDir, entries[i].Name(), "bin"))
			}
		}
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	return dirs
}

// ResolveNodeBinary finds a working node binary, surviving PATH drift.
func ResolveNodeBinary() string {
	if p := Which("node"); p != "" {
		if BinaryHealthy(p) {
			return p
		}
	}
	for _, d := range nodeBinCandidates() {
		if d == "" || !Exists(d) {
			continue
		}
		p := filepath.Join(d, "node")
		if IsWin {
			p += ".exe"
		}
		if Exists(p) && BinaryHealthy(p) {
			PrependProcessPath(d)
			return p
		}
	}
	return ""
}

// ResolveNpmBinary finds npm, surviving PATH drift.
func ResolveNpmBinary() string {
	if p := Which("npm"); p != "" {
		return p
	}
	nodePath := ResolveNodeBinary()
	if nodePath == "" {
		return ""
	}
	dir := filepath.Dir(nodePath)
	p := filepath.Join(dir, "npm")
	if IsWin {
		p += ".cmd"
	}
	if Exists(p) {
		PrependProcessPath(dir)
		return p
	}
	return ""
}

// codegraphBinCandidates returns well-known codegraph install dirs.
func codegraphBinCandidates() []string {
	h := Home()
	return []string{
		filepath.Join(h, ".local", "bin"),
		BunBinDir(),
		filepath.Join(h, ".bun", "bin"),
	}
}

// ResolveCodegraphBin finds codegraph, surviving PATH drift.
func ResolveCodegraphBin() string {
	if p := Which("codegraph"); p != "" {
		if CodegraphBinaryHealthy(p) {
			return p
		}
	}
	for _, d := range codegraphBinCandidates() {
		if d == "" || !Exists(d) {
			continue
		}
		p := filepath.Join(d, "codegraph")
		if IsWin {
			// Bun writes .exe shims; npm writes .cmd.
			if p += ".exe"; !Exists(p) {
				p = strings.TrimSuffix(p, ".exe") + ".cmd"
			}
		}
		if Exists(p) && CodegraphBinaryHealthy(p) {
			PrependProcessPath(d)
			return p
		}
	}
	// Fall back to nvm node bin dir (npm global install lands there)
	nodePath := ResolveNodeBinary()
	if nodePath != "" {
		dir := filepath.Dir(nodePath)
		p := filepath.Join(dir, "codegraph")
		if IsWin {
			p += ".cmd"
		}
		if Exists(p) && CodegraphBinaryHealthy(p) {
			PrependProcessPath(dir)
			return p
		}
	}
	for _, prefix := range []string{npmPrefix(), userLocalNpmPrefix()} {
		if prefix == "" {
			continue
		}
		dir := npmGlobalBinDir(prefix, IsWin)
		p := filepath.Join(dir, "codegraph")
		if IsWin {
			p += ".cmd"
		}
		if Exists(p) && CodegraphBinaryHealthy(p) {
			PrependProcessPath(dir)
			return p
		}
	}
	return ""
}

// BunFallback returns bun when no Node.js is installed, else "". Bun runs the
// npm packages tokless installs (codegraph, context-mode) in place of Node.
var BunFallback = func() string {
	if ResolveNodeBinary() != "" {
		return ""
	}
	return ResolveBunBinary()
}

// IsNodeShebangScript reports a script that names node in its shebang. Such a
// script cannot start on its own without a node binary on PATH.
func IsNodeShebangScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 32)
	n, _ := f.Read(buf)
	prefix := string(buf[:n])
	return strings.HasPrefix(prefix, "#!/usr/bin/env node") ||
		strings.HasPrefix(prefix, "#!/usr/bin/env -S node") ||
		strings.HasPrefix(prefix, "#!/usr/bin/node")
}

// BunOnlyUnix reports Bun standing in for a missing Node.js on a shebang platform.
func BunOnlyUnix() bool {
	return bunOnlyUnix(IsWin, BunFallback())
}

func bunOnlyUnix(isWin bool, bun string) bool {
	return !isWin && bun != ""
}

// BunHome is bun's install root: $BUN_INSTALL, else $XDG_CACHE_HOME/.bun, else ~/.bun.
func BunHome() string {
	if d := os.Getenv("BUN_INSTALL"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, ".bun")
	}
	return filepath.Join(Home(), ".bun")
}

// ResolveBunBinary finds bun, surviving PATH drift.
func ResolveBunBinary() string {
	if p := Which("bun"); p != "" && BinaryHealthy(p) {
		return p
	}
	// The installer puts bun in $BUN_INSTALL or ~/.bun; packages may live under XDG_CACHE_HOME.
	for _, root := range []string{BunHome(), filepath.Join(Home(), ".bun")} {
		p := filepath.Join(root, "bin", "bun")
		if IsWin {
			p += ".exe"
		}
		if Exists(p) && BinaryHealthy(p) {
			PrependProcessPath(filepath.Dir(p))
			return p
		}
	}
	return ""
}
