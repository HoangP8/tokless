package util

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// bunViewFields is npmViewFields for machines without npm. Bun reads the same
// .npmrc registry, proxy and auth, and needs a package.json in its cwd.
func bunViewFields(bun, spec string, fields ...string) map[string]string {
	dir, err := os.MkdirTemp("", "tokless-bunview-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	if os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o600) != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := Run(bun, []string{"pm", "view", spec, "--json"}, RunOptions{Capture: true, Ctx: ctx, Cwd: dir})
	if r.Code != 0 {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(r.Stdout)), &doc) != nil {
		return nil
	}
	res := map[string]string{}
	for _, f := range fields {
		var cur any = doc
		for _, part := range strings.Split(f, ".") {
			m, ok := cur.(map[string]any)
			if !ok {
				cur = nil
				break
			}
			cur = m[part]
		}
		if v, ok := cur.(string); ok {
			res[f] = v
		}
	}
	return res
}

func isBunBinary(p string) bool {
	b := strings.TrimSuffix(strings.ToLower(filepath.Base(p)), ".exe")
	return b == "bun"
}

// bunNodeVersion is the Node.js version Bun claims in process.version; the
// packages tokless installs gate on that, not on Bun's own version.
func bunNodeVersion(bun string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := Run(bun, []string{"-e", "console.log(process.versions.node)"}, RunOptions{Capture: true, Ctx: ctx})
	if r.Code != 0 {
		return ""
	}
	if m := reSemver.FindStringSubmatch(strings.TrimSpace(r.Stdout)); m != nil {
		return m[1]
	}
	return ""
}

func bunNodeAtLeast(bun, min string) bool {
	v := bunNodeVersion(bun)
	return v != "" && SemverGte(v, min)
}

// BunGlobalInstalled reports whether pkg lives in bun's global install dir.
func BunGlobalInstalled(pkg string) bool {
	return Exists(filepath.Join(BunHome(), "install", "global", "node_modules", pkg, "package.json"))
}

// BunGlobalRemove runs `bun remove -g pkg`.
func BunGlobalRemove(pkg string) bool {
	bun := ResolveBunBinary()
	return bun != "" && runBun(bun, []string{"remove", "-g", pkg}).Code == 0
}

// EnsureNodeOnPath makes `node` resolve to runtime for child tools that spawn
// it (context-mode's ctx_execute). A private `node` symlink in its own dir goes
// first on PATH, so the runtime's own dir (npm, npx, ...) stays off PATH.
// Windows is skipped: symlinks need privileges and Bun ships its own shim.
func EnsureNodeOnPath(runtime string) {
	if runtime == "" || IsWin {
		return
	}
	if p := Which("node"); p != "" && sameFile(p, runtime) {
		return
	}
	dir := NodeShimDir()
	link := filepath.Join(dir, "node")
	if cur, err := os.Readlink(link); err != nil || cur != runtime {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.Remove(link)
		if os.Symlink(runtime, link) != nil {
			return
		}
	}
	PrependProcessPath(dir)
}

func sameFile(a, b string) bool {
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

// npmOK caches npm paths that ran `npm --version` successfully.
var npmOK sync.Map

// npmWorks reports an npm that starts; version-manager shims (asdf, mise) exit
// non-zero when no version is set.
var npmWorks = func() bool {
	p := resolveNpmBinary()
	if p == "" {
		return false
	}
	if _, ok := npmOK.Load(p); ok {
		return true
	}
	if runNpmWithTimeout([]string{"--version"}, nil, npmConfigTimeout).Code != 0 {
		return false
	}
	npmOK.Store(p, true)
	return true
}

// installerBun is the Bun that installs and queries packages: set when npm is
// missing or broken, empty when npm works.
func installerBun() string {
	if npmWorks() {
		return ""
	}
	if b := BunFallback(); b != "" {
		return b
	}
	return ResolveBunBinary()
}

var bunBinDirs sync.Map

// BunBinDir is where `bun add -g` links executables: $BUN_INSTALL_BIN, what
// `bun pm bin -g` reports (honours bunfig), else BunHome()/bin.
func BunBinDir() string {
	if d := os.Getenv("BUN_INSTALL_BIN"); d != "" {
		return d
	}
	if bun := ResolveBunBinary(); bun != "" {
		key := strings.Join([]string{bun, BunHome(), os.Getenv("HOME")}, "\x00")
		if d, ok := bunBinDirs.Load(key); ok {
			return d.(string)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if r := Run(bun, []string{"pm", "bin", "-g"}, RunOptions{Capture: true, Ctx: ctx}); r.Code == 0 {
			if d := strings.TrimSpace(r.Stdout); filepath.IsAbs(d) {
				bunBinDirs.Store(key, d)
				return d
			}
		}
	}
	return filepath.Join(BunHome(), "bin")
}

// NodeShimDir holds the private `node` symlink EnsureNodeOnPath creates.
func NodeShimDir() string {
	return filepath.Join(filepath.Dir(PortableRuntimeDir()), "node-shim")
}
