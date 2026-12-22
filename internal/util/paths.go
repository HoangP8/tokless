package util

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"unicode"
)

var IsWin = runtime.GOOS == "windows"

var toklessBinaryName = regexp.MustCompile(`^tokless(?:[-_](?:linux|darwin|windows)(?:[-_](?:x64|amd64|arm64))?)?(?:\.exe|\.cmd|\.bat)?$`)

// ShQuote quotes a string safely for POSIX shells.
func ShQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// SplitCommand splits a command line into arguments respecting single and double quotes.
func SplitCommand(cmd string) []string {
	var tokens []string
	var token strings.Builder
	inSingle, inDouble := false, false
	runes := []rune(cmd)

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' && i+1 < len(runes) {
			next := runes[i+1]
			// Inside double quotes backslash escapes $, `, " and \ in
			// POSIX shells; quotePersisted emits all four, so the
			// round-trip must unescape all four.
			if (inDouble && (next == '"' || next == '\\' || next == '$' || next == '`')) || (!inSingle && !inDouble && (next == '"' || next == '\'' || next == ' ' || next == '\t')) {
				token.WriteRune(next)
				i++
				continue
			}
		}
		if r == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if r == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if (r == ' ' || r == '\t') && !inSingle && !inDouble {
			if token.Len() > 0 {
				tokens = append(tokens, token.String())
				token.Reset()
			}
			continue
		}
		token.WriteRune(r)
	}
	if token.Len() > 0 {
		tokens = append(tokens, token.String())
	}
	return tokens
}

// shellMetaChars force quoting in a persisted hook command. Inside double
// quotes &, |, <, >, ^, () and ; are literal in both cmd.exe and POSIX
// shells; unquoted they split or redirect the command (e.g. a Windows
// username containing &). % is literal in POSIX shells but cmd.exe expands
// %VAR% even inside quotes and offers no escape outside batch files, so a
// %-path cannot be made safe for cmd.exe; quoting at least fixes POSIX.
const shellMetaChars = " \t&|<>^%();,='`$!\""

func quotePersisted(s string) string {
	if !strings.ContainsAny(s, shellMetaChars) {
		return s
	}
	if IsWin {
		// Hook commands run through a POSIX-style shell on Windows (hence
		// forward slashes); escape the chars still special inside double
		// quotes there: $, `, " and \.
		r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`")
		return `"` + r.Replace(s) + `"`
	}
	return ShQuote(s)
}

// BatchEscape doubles % for a value written into a .cmd file, where %VAR%
// expands even inside double quotes.
func BatchEscape(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

// PersistedToklessCommand builds a shell command stored in an agent config.
func PersistedToklessCommand(exe string, args ...string) string {
	if exe == "" {
		return ""
	}
	if IsWin {
		exe = strings.ReplaceAll(exe, "\\", "/")
	}
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quotePersisted(exe))
	for _, arg := range args {
		parts = append(parts, quotePersisted(arg))
	}
	return strings.Join(parts, " ")
}

// IsToklessBinary reports whether command runs tokless: the installed name or a
// release-asset name (tokless-linux-x64, tokless_linux_amd64.exe, ...).
func IsToklessBinary(command string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(command, "\\", "/")))
	return toklessBinaryName.MatchString(base)
}

// IsToklessCommand reports whether command runs tokless with exactly the trailing args.
// An unquoted path with spaces splits into several fields, so the joined prefix is checked.
func IsToklessCommand(command string, args ...string) bool {
	fields := SplitCommand(strings.TrimSpace(command))
	n := len(fields) - len(args)
	if n < 1 {
		return false
	}
	for i, arg := range args {
		if fields[n+i] != arg {
			return false
		}
	}
	if n > 1 && !spacedPathPrefix(fields[:n]) {
		return false
	}
	return IsToklessBinary(strings.Join(fields[:n], " "))
}

var driveLetter = regexp.MustCompile(`^[A-Za-z]:`)

// spacedPathPrefix reports whether fields are one absolute path split at its spaces.
// A wrapper such as env, nice or timeout ahead of the binary fails these checks.
func spacedPathPrefix(fields []string) bool {
	head := fields[0]
	if !strings.HasPrefix(head, "/") && !driveLetter.MatchString(head) {
		return false
	}
	for _, f := range fields[1:] {
		if strings.HasPrefix(f, "/") || strings.HasPrefix(f, "-") || driveLetter.MatchString(f) {
			return false
		}
	}
	return strings.ContainsAny(fields[len(fields)-1], `/\`)
}

var homeOverride string

// SetHomeOverride redirects all home-relative paths (used by tests/sandbox).
func SetHomeOverride(p string) { homeOverride = p }

func resolveHome() string {
	if IsWin {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			return h
		}
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func Home() string {
	if homeOverride != "" {
		return homeOverride
	}
	return resolveHome()
}

// goosForUserConfig lets tests exercise every platform path on one host.
var goosForUserConfig = runtime.GOOS

// UserConfigDir mirrors dirs::config_dir() on each platform.
func UserConfigDir() string {
	if homeOverride != "" {
		switch goosForUserConfig {
		case "windows":
			return filepath.Join(homeOverride, "AppData", "Roaming")
		case "darwin":
			return filepath.Join(homeOverride, "Library", "Application Support")
		default:
			return filepath.Join(homeOverride, ".config")
		}
	}
	switch goosForUserConfig {
	case "windows":
		if base := os.Getenv("APPDATA"); base != "" {
			return base
		}
		return filepath.Join(Home(), "AppData", "Roaming")
	case "darwin":
		return filepath.Join(Home(), "Library", "Application Support")
	default:
		if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
			return x
		}
		return filepath.Join(Home(), ".config")
	}
}

// ToklessAbs returns the absolute path to the running tokless binary.
func ToklessAbs() string {
	exe, err := os.Executable()
	if err != nil {
		return whichToklessOrBare()
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	if strings.ContainsAny(exe, " \t") {
		return whichToklessOrBare()
	}
	if IsGoTestExecutable(exe) {
		return whichToklessOrBare()
	}
	return exe
}

var persistedPin string

func PinToklessPersisted(p string) { persistedPin = p }

// ToklessPersistedAbs resolves the stable installed executable written into agent config.
func ToklessPersistedAbs() string {
	if persistedPin != "" {
		return persistedPin
	}
	if raw, ok := ReadFileSafe(InstallMarkerPath()); ok {
		var marker InstallRecord
		if json.Unmarshal([]byte(raw), &marker) == nil && stableExecutable(marker.Path) {
			return marker.Path
		}
	}
	known := []string{filepath.Join(Home(), ".local", "bin", "tokless")}
	if IsWin {
		known = nil
		local := os.Getenv("LOCALAPPDATA")
		if homeOverride != "" {
			local = filepath.Join(homeOverride, "AppData", "Local")
		}
		if local != "" {
			known = append(known, filepath.Join(local, "Programs", "tokless", "tokless.exe"))
		}
	} else if homeOverride == "" {
		// A sandboxed home must not pick up the machine-wide install.
		known = append(known, "/usr/local/bin/tokless")
	}
	for _, path := range known {
		if stableExecutable(path) {
			return path
		}
	}
	if path := Which("tokless"); filepath.IsAbs(path) && stableExecutable(path) {
		return path
	}
	if os.Getenv("TOKLESS_TEST") == "1" {
		return "tokless"
	}
	return ""
}

func stableExecutable(path string) bool {
	if path == "" || !filepath.IsAbs(path) || strings.IndexFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || (unicode.IsSpace(r) && r != ' ')
	}) >= 0 || strings.TrimSpace(path) != path {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if IsWin {
		ext := strings.ToLower(filepath.Ext(path))
		pathext := os.Getenv("PATHEXT")
		if pathext == "" {
			pathext = ".EXE;.CMD;.BAT;.COM"
		}
		for _, candidate := range strings.Split(pathext, ";") {
			if strings.EqualFold(strings.TrimSpace(candidate), ext) {
				return true
			}
		}
		return false
	}
	return info.Mode()&0o111 != 0
}

// IsGoTestExecutable reports go test binaries and go-build cache paths.
func IsGoTestExecutable(exe string) bool {
	base := strings.ToLower(filepath.Base(exe))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe") || strings.Contains(exe, string(filepath.Separator)+"go-build")
}

// ToklessAbsStrict returns the absolute tokless path, or "" when only a bare-name fallback exists.
func ToklessAbsStrict() string {
	exe, err := os.Executable()
	if err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			exe = resolved
		}
		if !strings.ContainsAny(exe, " \t") && !IsGoTestExecutable(exe) {
			return exe
		}
	}
	if w := Which("tokless"); w != "" && filepath.IsAbs(w) {
		return w
	}
	return ""
}

func whichToklessOrBare() string {
	if w := Which("tokless"); w != "" {
		return w
	}
	return "tokless"
}

// opencodeConfigDir mirrors opencode's own resolution (xdg-basedir under Bun):
func opencodeConfigDir() string {
	if d := os.Getenv("OPENCODE_CONFIG_DIR"); d != "" && !isOpencodeV2Dir(d) {
		return d
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "opencode")
	}
	return filepath.Join(Home(), ".config", "opencode")
}

// isOpencodeV2Dir spots an OPENCODE_CONFIG_DIR inherited from an OpenCode v2 session.
func isOpencodeV2Dir(d string) bool {
	base := filepath.Base(d)
	return base == "opencode2" || base == ".opencode2"
}

// opencodeConfigDirV2 resolves the OpenCode v2 config dir.
func opencodeConfigDirV2() string {
	if d := os.Getenv("OPENCODE_CONFIG_DIR_V2"); d != "" {
		return d
	}
	if d := os.Getenv("OPENCODE_CONFIG_DIR"); isOpencodeV2Dir(d) {
		return d
	}
	v2Dir := filepath.Join(Home(), ".config", "opencode2")
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		v2Dir = filepath.Join(x, "opencode2")
	}
	legacyDir := filepath.Join(Home(), ".opencode2")
	for _, dir := range []string{v2Dir, legacyDir} {
		for _, name := range []string{"opencode2.jsonc", "opencode2.json", "opencode2.config.json", "opencode.jsonc", "opencode.json", "config.json"} {
			if Exists(filepath.Join(dir, name)) {
				return dir
			}
		}
	}
	for _, dir := range []string{v2Dir, legacyDir} {
		if Exists(dir) {
			return dir
		}
	}
	return opencodeConfigDir()
}

func EnsureDir(p string) error { return os.MkdirAll(p, 0o755) }

func ReadFileSafe(p string) (string, bool) {
	b, err := ReadFileRetry(p)
	if err != nil {
		return "", false
	}
	return string(b), true
}

var writeFileOverride func(string, string) error

// SetWriteFileOverride installs a narrow persistence seam for tests.
func SetWriteFileOverride(fn func(string, string) error) { writeFileOverride = fn }

// resolveWriteTarget returns the file a write replaces. Devices, FIFOs and
// directories are refused: a rename would replace them.
func resolveWriteTarget(p string) (string, os.FileMode, bool, error) {
	target, exists, err := followWriteLink(p)
	if err != nil || !exists {
		return target, 0, false, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", 0, false, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, false, errors.New("write " + p + ": not a regular file")
	}
	return target, info.Mode().Perm(), true, nil
}

// followWriteLink follows a symlinked destination to the real file so
// atomic replacement updates the target instead of detaching the link
// (the dotfiles case). A dangling link returns the link itself with exists
// false; writeFileAtomic then writes through it.
func followWriteLink(p string) (string, bool, error) {
	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return p, false, nil
		}
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return p, true, nil
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return p, false, nil
	}
	return resolved, true, nil
}

func WriteFile(p, content string) error {
	return WriteFileMode(p, content, 0o644)
}

// WriteFileAtomic replaces a file without exposing a truncated intermediate.
// Symlinks are followed to their target. The requested mode applies to new
// files. An existing file keeps its mode, plus requested exec bits for each
// class that can read it; a request with no group/other bits (a secret) also
// clears group/other bits.
func WriteFileAtomic(p, content string, mode os.FileMode) error {
	if writeFileOverride != nil {
		return writeFileOverride(p, content)
	}
	target, existing, exists, err := resolveWriteTarget(p)
	if err != nil {
		return err
	}
	if exists {
		keep := existing | mode&0o111&((existing&0o444)>>2)
		if mode&0o077 == 0 {
			keep &^= 0o077
		}
		mode = keep
	}
	if err := EnsureDir(filepath.Dir(target)); err != nil {
		return err
	}
	return writeFileAtomic(target, content, mode)
}

// replaceFileFn is a seam so tests can force rename errors.
var replaceFileFn = ReplaceFile

// writeInPlace is the fallback when an atomic replace is impossible. It
// rewrites the existing file, then applies mode, which os.WriteFile skips.
// Chmod is skipped when the mode already matches, so a file the user does
// not own (a bind mount) still takes the write.
func writeInPlace(p, content string, mode os.FileMode) error {
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		return err
	}
	if info, err := os.Stat(p); err == nil && info.Mode().Perm() == mode {
		return nil
	}
	return os.Chmod(p, mode)
}

func writeFileAtomic(p, content string, mode os.FileMode) error {
	// Dangling link: write through it so the kernel resolves the target. A
	// rename would replace the link itself.
	if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return writeInPlace(p, content, mode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tokless-write-*")
	if err != nil {
		// Directory not writable: write in place, as before atomic writes.
		if errors.Is(err, fs.ErrPermission) {
			return writeInPlace(p, content, mode)
		}
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := replaceFileFn(tmpPath, p); err != nil {
		// Rename cannot replace a bind-mounted file (EXDEV, EBUSY): write in place.
		if errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EBUSY) {
			return writeInPlace(p, content, mode)
		}
		return err
	}
	// Best-effort: make the rename itself durable, not just the file
	// contents. The content has already landed, so a dir-fsync failure
	// (unsupported on some NFS/FAT/tmpfs setups) must not report the
	// write as failed.
	_ = syncDir(filepath.Dir(p))
	return nil
}

// syncDir is a seam so tests can force a dir-fsync failure.
var syncDir = SyncDir

// WriteFileMode writes content, using mode for new files and preserving the
// existing mode (through symlinks) otherwise.
func WriteFileMode(p, content string, mode os.FileMode) error {
	if writeFileOverride != nil {
		return writeFileOverride(p, content)
	}
	target, existing, exists, err := resolveWriteTarget(p)
	if err != nil {
		return err
	}
	if exists {
		mode = existing
	}
	if err := EnsureDir(filepath.Dir(target)); err != nil {
		return err
	}
	return writeFileAtomic(target, content, mode)
}

func Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// SafeProjectPath returns root/rel when rel is relative and no existing path
// component under root is a symlink. Project-local writes use it to refuse
// leaves and parent directories that would escape the project.
func SafeProjectPath(root, rel string) (string, bool) {
	if root == "" || rel == "" || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", false
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || strings.HasPrefix(clean, string(filepath.Separator)) {
		return "", false
	}
	cur := filepath.Clean(root)
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", false
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return "", false
		}
	}
	return filepath.Join(root, clean), true
}

// ClaudePaths holds Claude Code config locations.
type ClaudePaths struct {
	Dir, Settings, GlobalJSON, Instructions string
}

func ClaudeCodePaths() ClaudePaths {
	h := Home()
	dir := filepath.Join(h, ".claude")
	globalJSON := filepath.Join(h, ".claude.json")
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dir = d
		globalJSON = filepath.Join(d, ".claude.json")
	}
	return ClaudePaths{
		Dir:          dir,
		Settings:     filepath.Join(dir, "settings.json"),
		GlobalJSON:   globalJSON,
		Instructions: filepath.Join(dir, "CLAUDE.md"),
	}
}

// OpenCodePaths holds OpenCode config locations.
type OpenCodePaths struct {
	Dir, Config, Instructions, PluginsDir, RulesDir string
}

func OpenCodePathsResolved() OpenCodePaths {
	dir := opencodeConfigDir()
	candidates := []string{
		filepath.Join(dir, "opencode.jsonc"),
		filepath.Join(dir, "opencode.json"),
		filepath.Join(dir, "config.json"),
	}
	config := filepath.Join(dir, "opencode.jsonc")
	if custom := os.Getenv("OPENCODE_CONFIG"); custom != "" {
		config = custom
		candidates = nil
	}
	for _, c := range candidates {
		if Exists(c) {
			config = c
			break
		}
	}
	return OpenCodePaths{
		Dir:          dir,
		Config:       config,
		Instructions: filepath.Join(dir, "AGENTS.md"),
		PluginsDir:   filepath.Join(dir, "plugins"),
		RulesDir:     filepath.Join(dir, "rules"),
	}
}

func OpenCodePathsV2() OpenCodePaths {
	dir := opencodeConfigDirV2()
	config := filepath.Join(dir, "opencode.jsonc")
	for _, name := range []string{"opencode2.jsonc", "opencode2.json", "opencode2.config.json", "opencode.jsonc", "opencode.json", "config.json"} {
		candidate := filepath.Join(dir, name)
		if Exists(candidate) {
			config = candidate
			break
		}
	}
	return OpenCodePaths{
		Dir:          dir,
		Config:       config,
		Instructions: filepath.Join(dir, "AGENTS.md"),
		PluginsDir:   filepath.Join(dir, "plugins"),
		RulesDir:     filepath.Join(dir, "rules"),
	}
}

// KiloPaths holds Kilo's shared configuration location.
type KiloPaths struct {
	Dir, Config, PluginsDir string
}

func KiloPathsResolved() KiloPaths {
	dir := os.Getenv("KILO_CONFIG_DIR")
	if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(Home(), strings.TrimPrefix(dir, "~/"))
	}
	if dir == "" {
		if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
			dir = filepath.Join(x, "kilo")
		} else {
			dir = filepath.Join(Home(), ".config", "kilo")
		}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return KiloPaths{Dir: dir, Config: filepath.Join(dir, "kilo.jsonc"), PluginsDir: filepath.Join(dir, "plugin")}
}

// ClinePaths holds Cline config locations.
type ClinePaths struct {
	Dir, DataDir, McpConfig, HooksDir, RulesDir, Instructions string
}

func ClinePathsResolved() ClinePaths {
	dir := os.Getenv("CLINE_DIR")
	if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(Home(), strings.TrimPrefix(dir, "~/"))
	}
	if dir == "" {
		dir = filepath.Join(Home(), ".cline")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	dataDir := os.Getenv("CLINE_DATA_DIR")
	if strings.HasPrefix(dataDir, "~/") {
		dataDir = filepath.Join(Home(), strings.TrimPrefix(dataDir, "~/"))
	}
	if dataDir == "" {
		dataDir = filepath.Join(dir, "data")
	}
	mcpConfig := os.Getenv("CLINE_MCP_SETTINGS_PATH")
	if strings.HasPrefix(mcpConfig, "~/") {
		mcpConfig = filepath.Join(Home(), strings.TrimPrefix(mcpConfig, "~/"))
	}
	if mcpConfig == "" {
		mcpConfig = filepath.Join(dataDir, "settings", "cline_mcp_settings.json")
	}
	rulesDir := filepath.Join(dir, "rules")
	return ClinePaths{
		Dir:          dir,
		DataDir:      dataDir,
		McpConfig:    mcpConfig,
		HooksDir:     filepath.Join(dir, "hooks"),
		RulesDir:     rulesDir,
		Instructions: filepath.Join(rulesDir, "AGENTS.md"),
	}
}

// CodexPaths holds Codex config locations.
type CodexPaths struct {
	Dir, Config, Instructions string
}

func CodexPathsResolved() CodexPaths {
	dir := filepath.Join(Home(), ".codex")
	if env := os.Getenv("CODEX_HOME"); env != "" {
		dir = env
	}
	return CodexPaths{
		Dir:          dir,
		Config:       filepath.Join(dir, "config.toml"),
		Instructions: filepath.Join(dir, "AGENTS.md"),
	}
}

// AntigravityPaths holds Antigravity config locations.
type AntigravityPaths struct {
	Dir, McpConfig, McpConfigCLI, Settings, Instructions string
}

func AntigravityPathsResolved() AntigravityPaths {
	gemini := filepath.Join(Home(), ".gemini")
	dir := filepath.Join(gemini, "antigravity")
	return AntigravityPaths{
		Dir:          dir,
		McpConfig:    filepath.Join(dir, "mcp_config.json"),
		McpConfigCLI: filepath.Join(gemini, "config", "mcp_config.json"),
		Settings:     filepath.Join(gemini, "settings.json"),
		Instructions: filepath.Join(gemini, "GEMINI.md"),
	}
}

// CopilotPaths holds GitHub Copilot CLI config locations.
type CopilotPaths struct {
	Dir, McpConfig, Settings, HooksDir, Instructions string
}

func CopilotPathsResolved() CopilotPaths {
	dir := filepath.Join(Home(), ".copilot")
	if env := os.Getenv("COPILOT_HOME"); env != "" {
		dir = env
	} else if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		dir = filepath.Join(x, "copilot")
	}
	return CopilotPaths{
		Dir:          dir,
		McpConfig:    filepath.Join(dir, "mcp-config.json"),
		Settings:     filepath.Join(dir, "settings.json"),
		HooksDir:     filepath.Join(dir, "hooks"),
		Instructions: filepath.Join(dir, "copilot-instructions.md"),
	}
}

// CursorPaths holds Cursor's user configuration locations.
type CursorPaths struct {
	Dir, McpConfig string
}

func CursorPathsResolved() CursorPaths {
	dir := filepath.Join(Home(), ".cursor")
	if !IsWin && runtime.GOOS != "darwin" {
		if env := os.Getenv("CURSOR_CONFIG_DIR"); env != "" {
			dir = env
		} else if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
			dir = filepath.Join(x, "cursor")
		}
	}
	return CursorPaths{Dir: dir, McpConfig: filepath.Join(dir, "mcp.json")}
}

func CursorGlobalMcpPath() string { return CursorPathsResolved().McpConfig }

type ZcodePaths struct {
	Dir, Config, Instructions, McpConfig string
}

func ZcodePathsResolved() ZcodePaths {
	home := os.Getenv("ZCODE_DIST_HOME")
	if strings.HasPrefix(home, "~/") {
		home = filepath.Join(Home(), strings.TrimPrefix(home, "~/"))
	}
	if home == "" {
		home = filepath.Join(Home(), ".zcode", "runtime")
	}
	return ZcodePaths{
		Dir:          home,
		Config:       filepath.Join(Home(), ".zcode", "cli", "config.json"),
		Instructions: filepath.Join(Home(), ".zcode", "AGENTS.md"),
		McpConfig:    filepath.Join(Home(), ".zcode", "cli", "config.json"),
	}
}

// KimiPaths holds Kimi Code CLI paths.
type KimiPaths struct {
	Dir, Config, Instructions, McpConfig string
}

func KimiPathsResolved() KimiPaths {
	home := os.Getenv("KIMI_CODE_HOME")
	if strings.HasPrefix(home, "~/") {
		home = filepath.Join(Home(), strings.TrimPrefix(home, "~/"))
	}
	if home == "" {
		home = filepath.Join(Home(), ".kimi-code")
	}
	return KimiPaths{
		Dir:          home,
		Config:       filepath.Join(home, "config.toml"),
		Instructions: filepath.Join(home, "AGENTS.md"),
		McpConfig:    filepath.Join(home, "mcp.json"),
	}
}

// AmpPaths holds Amp CLI paths.
type AmpPaths struct {
	Dir, Config, Instructions string
}

func AmpPathsResolved() AmpPaths {
	dir := os.Getenv("AMP_CONFIG_DIR")
	if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(Home(), strings.TrimPrefix(dir, "~/"))
	}
	if dir == "" {
		dir = filepath.Join(Home(), ".config", "amp")
	}
	return AmpPaths{
		Dir:          dir,
		Config:       filepath.Join(dir, "settings.json"),
		Instructions: filepath.Join(dir, "AGENTS.md"),
	}
}

// CopyDirMerge recursively copies src into dst, overwriting files.
func CopyDirMerge(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		mode := os.FileMode(0o644)
		if info != nil && info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		return os.WriteFile(target, b, mode)
	})
}
