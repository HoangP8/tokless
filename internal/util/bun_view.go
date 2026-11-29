package util

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	res := map[string]string{}
	for _, f := range fields {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		r := Run(bun, []string{"pm", "view", spec, f, "--json"}, RunOptions{Capture: true, Ctx: ctx, Cwd: dir})
		cancel()
		if r.Code != 0 {
			continue
		}
		raw := strings.TrimSpace(r.Stdout)
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			res[f] = s
		} else if raw != "" {
			res[f] = raw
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
