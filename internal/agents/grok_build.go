package agents

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/HoangP8/tokless/internal/util"
)

const grokBuildMarkerStart = "# --- headroom:grok-build:start ---"
const grokBuildMarkerEnd = "# --- headroom:grok-build:end ---"

var grokBuildBlockRE = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(grokBuildMarkerStart) + `.*?` + regexp.QuoteMeta(grokBuildMarkerEnd) + `\n?`)

var grokBuildTableRE = regexp.MustCompile(`(?m)^\[model\.grok-build\]\s*(?:#[^\n]*)?$`)
var grokBuildNextTableRE = regexp.MustCompile(`(?m)^\[`)

func grokBuildHomeDir() string {
	if v := strings.TrimSpace(os.Getenv("GROK_HOME")); v != "" {
		return v
	}
	return filepath.Join(util.Home(), ".grok")
}

func grokBuildConfigFile() string { return filepath.Join(grokBuildHomeDir(), "config.toml") }

// grokBuildBareTableOwned reports whether a bare [model.grok-build] section
// (one outside the marker fences) is tokless-owned. Ownership is proven only
// by the section's own base_url pointing at the headroom proxy endpoint:
// every bare table tokless/the legacy flow wrote carries that base_url,
// while a user's own xAI override points elsewhere (or has no base_url at
// all). Marker presence is deliberately not proof — the fenced block and a
// bare table are separate sections, and the bare one may be the user's
// replacement written after the marker block was installed.
func grokBuildBareTableOwned(section string) bool {
	base := util.TomlBlockField(section, "model.grok-build", "base_url")
	return base != "" && sameProxyBase(base, grokProxyEndpoint())
}

func stripGrokBuildBlocks(content string) string {
	// The marker-fenced block is always tokless-owned: strip it unconditionally.
	stripped := grokBuildBlockRE.ReplaceAllString(content, "")
	// A bare [model.grok-build] table is stripped only when it is
	// tokless-owned (proxy base_url). Any other bare table — a foreign
	// base_url, or foreign keys such as api_key with no proxy base_url —
	// is the user's own model override and is preserved verbatim.
	if section, start, end := grokBuildTableSection(stripped); section != "" && grokBuildBareTableOwned(section) {
		stripped = stripped[:start] + stripped[end:]
	}
	if stripped == content {
		return content
	}
	stripped = regexp.MustCompile(`\n{3,}`).ReplaceAllString(stripped, "\n\n")
	return strings.TrimRight(stripped, "\n")
}

func nextGrokBuildTableIndex(content string, from int) int {
	loc := grokBuildNextTableRE.FindStringIndex(content[from:])
	if loc == nil {
		return len(content)
	}
	return from + loc[0]
}

func grokBuildTableSection(content string) (string, int, int) {
	match := grokBuildTableRE.FindStringIndex(content)
	if match == nil {
		return "", 0, 0
	}
	sectionStart := match[1]
	sectionEnd := nextGrokBuildTableIndex(content, sectionStart)
	return content[match[0]:sectionEnd], match[0], sectionEnd
}

func RemoveGrokBuildProxy() bool {
	removed := false
	_ = withProxyRouteStashLock(func() error {
		removed = removeGrokBuildProxyLocked()
		return nil
	})
	return removed
}

func removeGrokBuildProxyLocked() bool {
	cfg := grokBuildConfigFile()
	data, err := util.ReadFileRetry(cfg)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		return false
	}
	stripped := stripGrokBuildBlocks(string(data))
	if strings.TrimSpace(stripped) == "" {
		_ = os.Remove(cfg)
		return true
	}
	if stripped == string(data) {
		return false
	}
	return util.WriteFileAtomic(cfg, stripped, 0o600) == nil
}
