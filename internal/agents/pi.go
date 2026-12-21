package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// --- paths ---

func piAgentDir() string {
	if d := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); d != "" {
		if d == "~" {
			return util.Home()
		}
		if strings.HasPrefix(d, "~/") {
			return filepath.Join(util.Home(), d[2:])
		}
		if filepath.IsAbs(d) {
			return filepath.Clean(d)
		}
		if abs, err := filepath.Abs(d); err == nil {
			return abs
		}
		return d
	}
	return filepath.Join(util.Home(), ".pi", "agent")
}

func piSettingsFile() string  { return filepath.Join(piAgentDir(), "settings.json") }
func piExtensionsDir() string { return filepath.Join(piAgentDir(), "extensions") }
func piMcpFile() string       { return filepath.Join(piAgentDir(), "mcp.json") }

func PiAgentDirResolved() string { return piAgentDir() }

func PiSettingsFile() string { return piSettingsFile() }

func HasPiRtkExtension() bool {
	return util.Exists(filepath.Join(piExtensionsDir(), "rtk.ts"))
}

func piKnownBinDirs() []string {
	dirs := []string{filepath.Join(util.Home(), ".pi", "agent", "bin")}
	dirs = append(dirs, util.ExpectedBinDirs()...)
	if goosForDetect == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "pi", "bin"))
		}
	}
	return dirs
}

func init() { core.RegisterAgent(pi) }

var pi = &core.AgentManifest{
	ID:        "pi",
	Label:     "Pi",
	Homepage:  "https://pi.dev",
	CLIBin:    "pi",
	ConfigDir: func() string { return piAgentDir() },
	Detect: func() core.Detection {
		return detectAgent("pi", piAgentDir(), piKnownBinDirs(), nil)
	},
}

// --- packages ---

const PiSrcMcpAdapter = "npm:pi-mcp-adapter"

func PiPackageList() []string { return []string{PiSrcMcpAdapter} }

var (
	piLegacyContextMode = []string{"npm:context-mode"}
	piLegacyCodegraph   = []string{
		"npm:@vndv/pi-codegraph", "npm:@estebanforge/pi-codegraph-enhanced",
		"npm:@alpsckr/pi-codegraph", "npm:@sean_pedersen/pi-codegraph",
		"npm:pi-codegraph-fix", "npm:pi-codegraph-extension", "git:github.com/vndv/pi-codegraph",
	}
)

func PiPurgeContextModePackages() int { return piPurge(piLegacyContextMode) }
func PiPurgeCodegraphPackages() int   { return piPurge(piLegacyCodegraph) }

func piPurge(sources []string) int {
	n := 0
	for _, src := range sources {
		if PiSourceHas(src) && PiRemoveSource(src) {
			util.L.Sub("removed pi package " + src)
			n++
		}
	}
	return n
}

// piPackagesLoad reads the Pi settings. ok is false when the file exists but does not parse; writers must then leave it alone.
func piPackagesLoad() (*util.OrderedMap, bool) {
	raw, exists := util.ReadFileSafe(piSettingsFile())
	if !exists {
		return util.NewOrderedMap(), true
	}
	if cfg := util.TryParseJsonc(raw); cfg != nil {
		return cfg, true
	}
	return util.NewOrderedMap(), false
}

// piWriteSettings writes cfg over the Pi settings text, keeping its comments.
func piWriteSettings(cfg *util.OrderedMap) bool {
	raw, _ := util.ReadFileSafe(piSettingsFile())
	return util.WriteJSONC(piSettingsFile(), raw, cfg) == nil
}

// piSettingsLoadWritable loads settings.json for a rewrite. It refuses when
// the file exists but cannot be read or parsed, so a broken user file is
// preserved instead of being replaced by a packages-only stub. JSONC
// comments are safe: piWriteSettings edits in place via WriteJSONC and
// preserves them (main #93), so they are not a refusal reason.
// A missing or empty file is safe.
func piSettingsLoadWritable() (*util.OrderedMap, bool) {
	f := piSettingsFile()
	raw, ok := util.ReadFileSafe(f)
	if !ok {
		if util.Exists(f) {
			return nil, false
		}
		return util.NewOrderedMap(), true
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return nil, false
	}
	if v, exists := cfg.Get("packages"); exists {
		if _, isArr := v.([]any); !isArr {
			// A non-array packages value is user data; its contents
			// cannot be proven or preserved by a packages rewrite.
			return nil, false
		}
	}
	return cfg, true
}

// piSettingsWritable reports whether settings.json may be rewritten at all.
func piSettingsWritable() bool {
	_, ok := piSettingsLoadWritable()
	return ok
}

func warnPiSettingsPreserved() {
	util.L.Warn("pi settings.json is unreadable, unparseable, or has a non-array packages value; leaving it untouched: " + piSettingsFile())
}

func piPackageEntrySource(entry any) string {
	if s, ok := entry.(string); ok {
		return s
	}
	if m, ok := entry.(*util.OrderedMap); ok {
		if v, ok := m.Get("source"); ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

// piSourceIdentity strips npm/git version pins for equality checks.
func piSourceIdentity(source string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return ""
	}
	if strings.HasPrefix(source, "https://github.com/") || strings.HasPrefix(source, "http://github.com/") {
		rest := source
		if i := strings.Index(rest, "://"); i >= 0 {
			rest = rest[i+3:]
		}
		rest = strings.TrimSuffix(rest, ".git")
		if at := strings.IndexByte(rest, '@'); at >= 0 {
			rest = rest[:at]
		}
		if i := strings.IndexByte(rest, '#'); i >= 0 {
			rest = rest[:i]
		}
		return "git:" + rest
	}
	if strings.HasPrefix(source, "npm:") {
		rest := source[4:]
		if strings.HasPrefix(rest, "@") {
			slash := strings.IndexByte(rest, '/')
			if slash < 0 {
				return "npm:" + rest
			}
			if at := strings.IndexByte(rest[slash+1:], '@'); at >= 0 {
				return "npm:" + rest[:slash+1+at]
			}
			return "npm:" + rest
		}
		if at := strings.IndexByte(rest, '@'); at >= 0 {
			return "npm:" + rest[:at]
		}
		return "npm:" + rest
	}
	if strings.HasPrefix(source, "git:") {
		rest := source[4:]
		if strings.HasPrefix(rest, "git@") {
			if at := strings.LastIndexByte(rest, '@'); at > 4 && strings.Count(rest, "@") > 1 {
				rest = rest[:at]
			}
			return "git:" + rest
		}
		if at := strings.IndexByte(rest, '@'); at >= 0 {
			rest = rest[:at]
		}
		return "git:" + rest
	}
	return source
}

func PiSourceHas(source string) bool {
	want := piSourceIdentity(source)
	if want == "" {
		return false
	}
	pkgs, _ := piPackagesLoad()
	v, ok := pkgs.Get("packages")
	if !ok {
		return false
	}
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, entry := range arr {
		if piSourceIdentity(piPackageEntrySource(entry)) == want {
			return true
		}
	}
	return false
}

func PiPackageSettingsSource(source string) string {
	want := piSourceIdentity(source)
	if want == "" {
		return ""
	}
	pkgs, _ := piPackagesLoad()
	v, ok := pkgs.Get("packages")
	if !ok {
		return ""
	}
	arr, ok := v.([]any)
	if !ok {
		return ""
	}
	for _, entry := range arr {
		src := piPackageEntrySource(entry)
		if piSourceIdentity(src) == want {
			return src
		}
	}
	return ""
}

func piPackagesAdd(source string) bool {
	if !strings.Contains(source, ":") {
		source = "npm:" + source
	}
	source = piSourceIdentity(source)
	if source == "" {
		return false
	}
	cfg, ok := piSettingsLoadWritable()
	if !ok {
		warnPiSettingsPreserved()
		return false
	}
	arr := []any{}
	if v, exists := cfg.Get("packages"); exists {
		a, isArr := v.([]any)
		if !isArr {
			// A non-array packages value is user data; never replace it.
			warnPiSettingsPreserved()
			return false
		}
		arr = a
	}
	for _, entry := range arr {
		if piSourceIdentity(piPackageEntrySource(entry)) == source {
			return false
		}
	}
	cfg.Set("packages", append(arr, source))
	return piWriteSettings(cfg)
}

func piPackagesRemove(source string) bool {
	if !strings.Contains(source, ":") {
		source = "npm:" + source
	}
	want := piSourceIdentity(source)
	cfg, writable := piSettingsLoadWritable()
	if !writable {
		warnPiSettingsPreserved()
		return false
	}
	v, ok := cfg.Get("packages")
	if !ok {
		return false
	}
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	kept := make([]any, 0, len(arr))
	removed := false
	for _, entry := range arr {
		if piSourceIdentity(piPackageEntrySource(entry)) == want {
			removed = true
			continue
		}
		kept = append(kept, entry)
	}
	if !removed {
		return false
	}
	if len(kept) == 0 {
		cfg.Delete("packages")
	} else {
		cfg.Set("packages", kept)
	}
	return piWriteSettings(cfg)
}

func piIsPinned(src string) bool {
	id := piSourceIdentity(src)
	return id != "" && src != id
}

// piPackageTimeout bounds `pi` package-manager execs: installs fetch
// npm/git sources, so a stalled registry or remote must not hang the
// tokless run. Matches the npm install bound in util.
var piPackageTimeout = 15 * time.Minute

func piRun(args ...string) util.ExecResult {
	ctx, cancel := context.WithTimeout(context.Background(), piPackageTimeout)
	defer cancel()
	return util.Run("pi", args, util.RunOptions{Capture: true, Ctx: ctx})
}

var piPackageWarnOnce sync.Once

func warnPiPackage() {
	piPackageWarnOnce.Do(func() {
		util.L.Warn("Pi packages execute arbitrary code — review sources before install")
	})
}

func clipStr(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

func piUnpinIfNeeded(source string) bool {
	exact := PiPackageSettingsSource(source)
	if exact == "" || !piIsPinned(exact) {
		return true
	}
	util.L.Sub("unpinning " + exact + " → " + source)
	if os.Getenv("TOKLESS_TEST") == "1" || util.Which("pi") == "" {
		if !piPackagesRemove(source) {
			return false
		}
		return piPackagesAdd(source)
	}
	_ = piRun("remove", exact)
	warnPiPackage()
	r := piRun("install", source)
	if r.Code != 0 {
		util.L.Debug("pi reinstall unpinned " + source + " failed: " + clipStr(r.Stderr))
		return false
	}
	if got := PiPackageSettingsSource(source); piIsPinned(got) {
		_ = piPackagesRemove(source)
		_ = piPackagesAdd(source)
	}
	return PiSourceHas(source) && !piIsPinned(PiPackageSettingsSource(source))
}

// PiInstallSource installs unpinned source via `pi install`.
func PiInstallSource(source string) bool {
	if !strings.Contains(source, ":") {
		source = "npm:" + source
	}
	source = piSourceIdentity(source)
	if source == "" {
		return false
	}
	if PiSourceHas(source) {
		return piUnpinIfNeeded(source)
	}
	if !piSettingsWritable() {
		// Do not hand an unparseable settings.json to `pi install` either;
		// it may rewrite the file and drop what the user had there.
		warnPiSettingsPreserved()
		return false
	}
	if os.Getenv("TOKLESS_TEST") == "1" {
		_ = util.EnsureDir(piAgentDir())
		return piPackagesAdd(source)
	}
	if util.Which("pi") == "" {
		util.L.Err("pi CLI not found on PATH — install pi first")
		return false
	}
	warnPiPackage()
	util.L.Sub("installing " + source)
	r := piRun("install", source)
	if r.Code != 0 {
		util.L.Debug("pi install " + source + " failed: " + clipStr(r.Stderr))
		return false
	}
	if got := PiPackageSettingsSource(source); piIsPinned(got) {
		_ = piUnpinIfNeeded(source)
	}
	return PiSourceHas(source)
}

// PiRemoveSource removes via `pi remove`. True means the source is gone;
// an unparseable settings.json cannot prove absence, so it reports false
// and leaves the file untouched instead of claiming success.
func PiRemoveSource(source string) bool {
	if !strings.Contains(source, ":") {
		source = "npm:" + source
	}
	if !piSettingsWritable() {
		warnPiSettingsPreserved()
		return false
	}
	if !PiSourceHas(source) {
		return true
	}
	exact := source
	if got := PiPackageSettingsSource(source); got != "" {
		exact = got
	}
	if os.Getenv("TOKLESS_TEST") == "1" || util.Which("pi") == "" {
		return piPackagesRemove(source) && !PiSourceHas(source)
	}
	r := piRun("remove", exact)
	if r.Code != 0 {
		util.L.Debug("pi remove " + exact + " failed: " + clipStr(r.Stderr))
		return piPackagesRemove(source) && !PiSourceHas(source)
	}
	return !PiSourceHas(source)
}

// PiUpdatePackages refreshes tokless-managed sources only.
func PiUpdatePackages() {
	if os.Getenv("TOKLESS_TEST") == "1" {
		for _, src := range PiPackageList() {
			if PiSourceHas(src) {
				_ = piUnpinIfNeeded(src)
			}
		}
		return
	}
	if util.Which("pi") == "" {
		return
	}
	for _, src := range PiPackageList() {
		if !PiSourceHas(src) {
			continue
		}
		_ = piUnpinIfNeeded(src)
		util.L.Sub("pi update " + src)
		r := piRun("update", src)
		if r.Code != 0 {
			util.L.Debug("pi update " + src + " failed: " + clipStr(r.Stderr))
		}
	}
}

// --- MCP (~/.pi/agent/mcp.json) ---

// piMcpSpawn is the command Pi runs for a tokless-managed MCP server; only codegraph takes serve --mcp.
func piMcpSpawn(toolID string) util.McpSpawn {
	if toolID == "codegraph" {
		return util.WrapAutoIndex("pi", util.PickMcpSpawn(toolID, "serve", "--mcp"))
	}
	return util.McpSpawnForAgent("pi", toolID)
}

// piMcpEntryMatches reports whether em is exactly the entry tokless writes.
func piMcpEntryMatches(em *util.OrderedMap, spawn util.McpSpawn) bool {
	ec, _ := em.Get("command")
	ea, _ := em.Get("args")
	ex, _ := em.Get("exposure")
	_, lc := em.Get("lifecycle")
	_, dt := em.Get("directTools")
	return ec == spawn.Command && argsEq(ea, spawn.Args) && ex == "direct" && !lc && !dt
}

// piStripAdapterFields removes pi-mcp-adapter-only keys from the single
// entry tokless is migrating. Other servers and the top-level adapter
// settings block are foreign data and stay untouched.
func piStripAdapterFields(entry *util.OrderedMap) {
	entry.Delete("lifecycle")
	entry.Delete("directTools")
}

// ConfigurePiMcp writes the server to ~/.pi/agent/mcp.json. It migrates
// only the target entry: a foreign entry under the same toolID is refused
// with no write at all, so changed=true always means the target ended up
// wired, never that unrelated adapter fields were stripped elsewhere.
func ConfigurePiMcp(toolID string) (changed bool, file string) {
	if toolID == "headroom" {
		return false, piMcpFile()
	}
	spawn := piMcpSpawn(toolID)
	f := piMcpFile()
	_ = util.EnsureDir(filepath.Dir(f))
	raw, ok := util.ReadFileSafe(f)
	if !ok && util.Exists(f) {
		return false, f
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return false, f
		}
		cfg = util.NewOrderedMap()
	}
	servers, ok := mapChild(cfg, "mcpServers")
	if !ok {
		if _, exists := cfg.Get("mcpServers"); exists {
			return false, f
		}
		servers = util.NewOrderedMap()
		cfg.Set("mcpServers", servers)
	}

	if existing, exists := servers.Get(toolID); exists {
		em, isMap := existing.(*util.OrderedMap)
		if !isMap {
			return false, f
		}
		if ec, _ := em.Get("command"); ec != spawn.Command {
			// Foreign entry owns this slot; refuse rather than
			// overwrite it or report a strip elsewhere as success.
			return false, f
		}
		// Same command: migrate in place so extra keys the user set
		// on the entry (env, headers, timeouts) survive the rewrite.
		piStripAdapterFields(em)
		em.Set("command", spawn.Command)
		if len(spawn.Args) > 0 {
			em.Set("args", spawn.Args)
		} else {
			em.Delete("args")
		}
		em.Set("exposure", "direct")
	} else {
		entry := util.NewOrderedMap()
		entry.Set("command", spawn.Command)
		if len(spawn.Args) > 0 {
			entry.Set("args", spawn.Args)
		}
		entry.Set("exposure", "direct")
		servers.Set(toolID, entry)
	}
	next, err := util.EditJSONC(raw, cfg)
	if err != nil || next == raw {
		return false, f
	}
	if err := util.WriteFile(f, next); err != nil {
		return false, f
	}
	return true, f
}

func RemovePiMcp(toolID string) bool {
	raw, ok := util.ReadFileSafe(piMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	servers, ok := cfg.Get("mcpServers")
	if !ok {
		return false
	}
	sm, ok := servers.(*util.OrderedMap)
	if !ok {
		return false
	}
	existing, ok := sm.Get(toolID)
	if !ok {
		return false
	}
	spawn := piMcpSpawn(toolID)
	em, ok := existing.(*util.OrderedMap)
	if !ok {
		return false
	}
	if ec, _ := em.Get("command"); ec != spawn.Command {
		return false
	}
	sm.Delete(toolID)
	return util.WriteJSONC(piMcpFile(), raw, cfg) == nil
}

// PiMcpBounded reports whether the MCP entry for toolID spawns through tokless.
func PiMcpBounded(toolID string) bool {
	raw, ok := util.ReadFileSafe(piMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	s, ok := cfg.Get("mcpServers")
	sm, isMap := s.(*util.OrderedMap)
	if !ok || !isMap {
		return false
	}
	v, found := sm.Get(toolID)
	em, isMap := v.(*util.OrderedMap)
	return found && isMap && piMcpEntryMatches(em, piMcpSpawn(toolID))
}

// PiProjectmemMcpBounded reports whether the projectmem MCP entry is exactly the tokless-bounded entry.
func PiProjectmemMcpBounded() bool {
	return PiMcpBounded("projectmem")
}

func PiMcpHas(toolID string) bool {
	raw, ok := util.ReadFileSafe(piMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	if s, ok := cfg.Get("mcpServers"); ok {
		if sm, ok := s.(*util.OrderedMap); ok {
			_, found := sm.Get(toolID)
			return found
		}
	}
	return false
}

// --- Pi headroom HTTP proxy ---

const piProxyProvider = "tokless-headroom"

func piModelsFile() string { return filepath.Join(piAgentDir(), "models.json") }

// piProxyProviderEntry builds the provider entry injected into providers.<id>.
func piProxyProviderEntry(endpoint string) *util.OrderedMap {
	entry := util.NewOrderedMap()
	entry.Set("baseUrl", endpoint)
	entry.Set("api", "openai-completions")
	entry.Set("apiKey", proxyWireKey())
	model := util.NewOrderedMap()
	model.Set("id", proxyWireModel())
	model.Set("reasoning", false)
	entry.Set("models", []any{model})
	return entry
}

func piProviderRoute(provider *util.OrderedMap) (api, baseKey, base string, headers *util.OrderedMap, ok bool) {
	apiValue, exists := provider.Get("api")
	if !exists {
		return "", "", "", nil, false
	}
	api, ok = apiValue.(string)
	if !ok || proxyEndpointForAPI(api) == "" {
		return "", "", "", nil, false
	}
	for _, key := range []string{"baseUrl", "baseURL"} {
		if value, exists := provider.Get(key); exists {
			base, ok = value.(string)
			if ok && strings.TrimSpace(base) != "" {
				baseKey = key
				break
			}
		}
	}
	if baseKey == "" {
		return "", "", "", nil, false
	}
	if value, exists := provider.Get("headers"); exists {
		headers, ok = value.(*util.OrderedMap)
		if !ok {
			return "", "", "", nil, false
		}
	} else {
		headers = util.NewOrderedMap()
	}
	return api, baseKey, base, headers, true
}

func piNativeRoutes(cfg *util.OrderedMap, stash map[string]proxyRouteStashEntry) (bool, bool) {
	providers, ok := mapChild(cfg, "providers")
	if !ok {
		return false, false
	}
	routed := map[string]bool{}
	unsupported := map[string]bool{}
	changed, found := false, false
	for _, id := range providers.Keys() {
		if id == piProxyProvider {
			continue
		}
		value, exists := providers.Get(id)
		if !exists {
			continue
		}
		provider, ok := value.(*util.OrderedMap)
		if !ok {
			continue
		}
		if apiValue, hasAPI := provider.Get("api"); hasAPI {
			if apiString, isString := apiValue.(string); isString && proxyEndpointForAPI(apiString) == "" {
				// Readable but unsupported transport: release its stash.
				unsupported[id] = true
				continue
			}
		}
		api, baseKey, base, headers, ok := piProviderRoute(provider)
		if !ok {
			continue
		}
		endpoint := proxyEndpointForAPI(api)
		upstream := normalizedHeadroomUpstream(base, api)
		if current, exists := headers.Get(headroomBaseURLHeader); exists {
			if current != upstream && !sameProxyBase(base, endpoint) {
				continue
			}
		}
		found = true
		if sameProxyBase(base, endpoint) {
			current, exists := headers.Get(headroomBaseURLHeader)
			currentString, currentOK := current.(string)
			if !exists || !currentOK || currentString != upstream {
				continue
			}
			continue
		}
		hadHeader, header := false, ""
		if current, exists := headers.Get(headroomBaseURLHeader); exists {
			currentString, currentOK := current.(string)
			if !currentOK {
				continue
			}
			hadHeader, header = true, currentString
		}
		stash[id] = proxyRouteStashEntry{File: piModelsFile(), Provider: id, BaseURL: base, Upstream: upstream, BaseKey: baseKey, HadHeader: hadHeader, Header: header}
		routed[id] = true
		provider.Set(baseKey, endpoint)
		if _, exists := provider.Get("headers"); !exists {
			provider.Set("headers", headers)
		}
		headers.Set(headroomBaseURLHeader, upstream)
		changed = true
	}
	for id := range stash {
		if _, isRouted := routed[id]; !isRouted {
			_, stillPresent := providers.Get(id)
			if !stillPresent || unsupported[id] {
				delete(stash, id)
			}
		}
	}
	return changed, found
}

// ConfigurePiProxy injects providers.tokless-headroom into models.json,
// pointing at the OpenAI-compatible headroom daemon endpoint.
func ConfigurePiProxy() (changed bool, file string) {
	file = piModelsFile()
	if err := withProxyRouteStashLock(func() error {
		changed, file = configurePiProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("pi proxy lock failed: " + err.Error())
	}
	return changed, file
}

func configurePiProxyLocked() (changed bool, file string) {
	f := piModelsFile()
	if !proxyRouteStashValid("pi") {
		return false, f
	}
	_ = util.EnsureDir(piAgentDir())
	raw, ok := util.ReadFileSafe(f)
	if !ok && util.Exists(f) {
		return false, f
	}
	if util.HasJSONCComments(raw) {
		return false, f
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if ok {
			return false, f
		}
		cfg = util.NewOrderedMap()
	}
	providers, ok := mapChild(cfg, "providers")
	if !ok {
		if _, present := cfg.Get("providers"); present {
			return false, f
		}
		providers = util.NewOrderedMap()
		cfg.Set("providers", providers)
	}
	stash := loadProxyRouteStashLocked("pi")
	stashRaw, stashExists := util.ReadFileSafe(proxyRouteStashPath("pi"))
	prevStashLen := len(stash)
	if nativeChanged, nativeFound := piNativeRoutes(cfg, stash); nativeFound {
		if !nativeChanged {
			if saveProxyRouteStash("pi", stash) != nil {
				return false, f
			}
			return false, f
		}
		if saveProxyRouteStash("pi", stash) != nil {
			return false, f
		}
		if err := util.WriteFile(f, util.StringifyJSON(cfg)); err != nil {
			restoreProxyRouteStashLogged("pi", stashRaw, stashExists)
			return false, f
		}
		return true, f
	} else if prevStashLen > 0 {
		if saveProxyRouteStash("pi", stash) != nil {
			return false, f
		}
		return false, f
	}
	desired := piProxyProviderEntry(ProxyEndpointFor("pi"))
	if _, exists := providers.Get(piProxyProvider); exists {
		return false, f
	}
	providers.Set(piProxyProvider, desired)
	if err := util.WriteFile(f, util.StringifyJSON(cfg)); err != nil {
		return false, f
	}
	return true, f
}

// RemovePiProxy deletes providers.tokless-headroom only while its value still
// equals what tokless injected; a differing user entry is left untouched.
func RemovePiProxy() bool {
	removed := false
	if err := withProxyRouteStashLock(func() error {
		removed = removePiProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("pi proxy lock failed: " + err.Error())
	}
	return removed
}

func removePiProxyLocked() bool {
	if !proxyRouteStashValid("pi") {
		return false
	}
	f := piModelsFile()
	stashLen := len(loadProxyRouteStashLocked("pi"))
	if stashLen > 0 {
		result := false
		stash := loadProxyRouteStashLocked("pi")
		if len(stash) == 0 {
			return false
		}
		raw, ok := util.ReadFileSafe(f)
		if !ok || util.HasJSONCComments(raw) {
			return false
		}
		cfg := util.TryParseJsonc(raw)
		providers, ok := mapChild(cfg, "providers")
		if !ok {
			return false
		}
		changed := false
		remaining := map[string]proxyRouteStashEntry{}
		for id, entry := range stash {
			value, exists := providers.Get(id)
			provider, providerOK := value.(*util.OrderedMap)
			if !exists || !providerOK {
				remaining[id] = entry
				continue
			}
			api, baseKey, base, headers, routeOK := piProviderRoute(provider)
			if !routeOK || !sameProxyBase(base, proxyEndpointForAPI(api)) {
				remaining[id] = entry
				continue
			}
			value, exists = headers.Get(headroomBaseURLHeader)
			if !exists || value != entry.Upstream {
				remaining[id] = entry
				continue
			}
			provider.Set(baseKey, entry.BaseURL)
			if entry.HadHeader {
				headers.Set(headroomBaseURLHeader, entry.Header)
			} else {
				headers.Delete(headroomBaseURLHeader)
			}
			if headers.Len() == 0 {
				provider.Delete("headers")
			}
			changed = true
		}
		if !changed || util.WriteFile(f, util.StringifyJSON(cfg)) != nil {
			return false
		}
		if err := saveProxyRouteStash("pi", remaining); err != nil {
			_ = util.WriteFile(f, raw)
			return false
		}
		result = true
		return result
	}
	raw, ok := util.ReadFileSafe(f)
	if !ok {
		return false
	}
	if util.HasJSONCComments(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	providers, ok := mapChild(cfg, "providers")
	if !ok {
		return false
	}
	existing, ok := providers.Get(piProxyProvider)
	if !ok || !jsonEqual(existing, piProxyProviderEntry(ProxyEndpointFor("pi"))) {
		return false
	}
	providers.Delete(piProxyProvider)
	if providers.Len() == 0 {
		cfg.Delete("providers")
	}
	return util.WriteFile(f, util.StringifyJSON(cfg)) == nil
}

// PiProxyWired reports whether providers.tokless-headroom points at the
// headroom daemon endpoint.
func PiProxyWired() bool {
	raw, ok := util.ReadFileSafe(piModelsFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	if stash := loadProxyRouteStash("pi"); len(stash) > 0 {
		providers, ok := mapChild(cfg, "providers")
		if !ok {
			return false
		}
		matched := 0
		for id, entry := range stash {
			value, exists := providers.Get(id)
			provider, providerOK := value.(*util.OrderedMap)
			if !exists || !providerOK {
				continue
			}
			api, _, base, headers, routeOK := piProviderRoute(provider)
			if routeOK && sameProxyBase(base, proxyEndpointForAPI(api)) {
				if value, exists := headers.Get(headroomBaseURLHeader); exists && value == entry.Upstream {
					matched++
				}
			}
		}
		if matched != len(stash) {
			return false
		}
		for _, id := range providers.Keys() {
			if id == piProxyProvider {
				continue
			}
			value, exists := providers.Get(id)
			provider, providerOK := value.(*util.OrderedMap)
			if !exists || !providerOK {
				continue
			}
			if headersValue, present := provider.Get("headers"); present {
				if _, isMap := headersValue.(*util.OrderedMap); !isMap {
					return false
				}
			}
			api, _, base, headers, routeOK := piProviderRoute(provider)
			if !routeOK || proxyEndpointForAPI(api) == "" {
				continue
			}
			entry, ok := stash[id]
			headerValue, hasHeader := headers.Get(headroomBaseURLHeader)
			if !ok || !hasHeader || !sameProxyBase(base, proxyEndpointForAPI(api)) || headerValue != entry.Upstream {
				return false
			}
		}
		return true
	}
	providers, ok := mapChild(cfg, "providers")
	if !ok {
		return false
	}
	existing, ok := providers.Get(piProxyProvider)
	return ok && jsonEqual(existing, piProxyProviderEntry(ProxyEndpointFor("pi")))
}

// PiRemoveMcpAdapter removes pi-mcp-adapter. A settings.json that cannot
// be parsed (or has a non-array packages value) cannot load the adapter,
// so it is treated as already absent: warn and succeed without rewriting it.
func PiRemoveMcpAdapter() bool {
	if !piSettingsWritable() {
		warnPiSettingsPreserved()
		return true
	}
	if !PiSourceHas(PiSrcMcpAdapter) {
		return true
	}
	return PiRemoveSource(PiSrcMcpAdapter)
}
