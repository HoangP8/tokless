package agents

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

func ompAgentDir() string {
	root := ompConfigRoot()
	profile := ompProfile()
	if profile != "" {
		return filepath.Join(root, "profiles", profile, "agent")
	}
	if dir := ompEnvPath("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(root, "agent")
}

func ompConfigRoot() string {
	if root := os.Getenv("PI_CONFIG_DIR"); root != "" {
		if root == "~" {
			return util.Home()
		}
		if strings.HasPrefix(root, "~/") {
			return filepath.Join(util.Home(), root[2:])
		}
		if filepath.IsAbs(root) {
			return filepath.Clean(root)
		}
		return filepath.Join(util.Home(), root)
	}
	return filepath.Join(util.Home(), ".omp")
}

var ompProfileName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func ompProfile() string {
	profile, set := os.LookupEnv("OMP_PROFILE")
	if !set {
		profile = os.Getenv("PI_PROFILE")
	}
	profile = strings.TrimSpace(profile)
	if profile == "" || profile == "default" || !ompProfileName.MatchString(profile) || strings.HasSuffix(profile, ".") || ompReservedProfile(profile) {
		return ""
	}
	return profile
}

func ompReservedProfile(profile string) bool {
	base := strings.ToUpper(strings.SplitN(profile, ".", 2)[0])
	if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" {
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		return base[3] >= '0' && base[3] <= '9'
	}
	return false
}

func ompEnvPath(name string) string {
	dir := strings.TrimSpace(os.Getenv(name))
	if dir == "" {
		return ""
	}
	if dir == "~" {
		return util.Home()
	}
	if strings.HasPrefix(dir, "~/") {
		return filepath.Join(util.Home(), dir[2:])
	}
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

func ompMcpFile() string          { return filepath.Join(ompAgentDir(), "mcp.json") }
func ompExtensionsDir() string    { return filepath.Join(ompAgentDir(), "extensions") }
func OmpAgentDirResolved() string { return ompAgentDir() }

func OmpConfigFile() string { return ompConfigFile() }

func init() { core.RegisterAgent(omp) }

var omp = &core.AgentManifest{
	ID:        "omp",
	Label:     "Oh My Pi",
	Homepage:  "https://github.com/can1357/oh-my-pi",
	CLIBin:    "omp",
	ConfigDir: ompAgentDir,
	Detect: func() core.Detection {
		return detectAgent("omp", ompAgentDir(), util.ExpectedBinDirs(), nil)
	},
}

func ConfigureOmpMcp(toolID string) (changed bool, file string, err error) {
	if toolID == "headroom" {
		return false, ompMcpFile(), nil
	}
	f := ompMcpFile()
	_ = util.EnsureDir(filepath.Dir(f))
	raw, readable := util.ReadFileSafe(f)
	if !readable && util.Exists(f) {
		return false, f, nil
	}
	if util.HasJSONCComments(raw) {
		return false, f, nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if strings.TrimSpace(raw) != "" {
			return false, f, nil
		}
		cfg = util.NewOrderedMap()
	}
	servers, ok := mapChild(cfg, "mcpServers")
	if !ok {
		if _, exists := cfg.Get("mcpServers"); exists {
			return false, f, nil
		}
		servers = util.NewOrderedMap()
		cfg.Set("mcpServers", servers)
	}
	entry := ompMcpEntry(toolID)
	if existing, ok := servers.Get(toolID); ok {
		if ompMcpEqual(existing, entry) || !ompMcpManaged(toolID, existing) {
			return false, f, nil
		}
	}
	servers.Set(toolID, entry)
	next, err := util.EditJSONC(raw, cfg)
	if err != nil {
		return false, f, err
	}
	if next == raw {
		return false, f, nil
	}
	if err := util.WriteFile(f, next); err != nil {
		return false, f, err
	}
	return true, f, nil
}

func ompMcpEqual(existing any, desired *util.OrderedMap) bool {
	em, ok := existing.(*util.OrderedMap)
	if !ok {
		return false
	}
	if enabled, ok := em.Get("enabled"); ok && enabled == false {
		return false
	}
	for _, key := range []string{"type", "command", "args"} {
		want, wanted := desired.Get(key)
		got, has := em.Get(key)
		if wanted != has {
			return false
		}
		if !wanted {
			continue
		}
		if key == "args" {
			values, valid := ompStrings(got)
			wantValues, wantValid := ompStrings(want)
			if !valid || !wantValid || !argsEq(toAnySlice(values), wantValues) {
				return false
			}
		} else if got != want {
			return false
		}
	}
	return true
}

func ompMcpManaged(toolID string, existing any) bool {
	em, ok := existing.(*util.OrderedMap)
	if !ok {
		return false
	}
	typ, _ := em.Get("type")
	command, _ := em.Get("command")
	args, _ := em.Get("args")
	cmd, _ := command.(string)
	if typ != "stdio" || !util.IsToklessBinary(cmd) {
		return false
	}
	values, valid := ompStrings(args)
	if !valid {
		return false
	}
	if toolID == "codegraph" {
		return len(values) >= 6 && values[0] == "run-mcp" && values[1] == "--agent" && values[2] == "omp" && ompCodegraphTarget(values[3:])
	}
	if toolID == "context-mode" {
		_, target, ok := util.SplitContextModeArgs(values)
		return ok && ompContextModeTarget(target)
	}
	if toolID == "projectmem" {
		return argsEq(toAnySlice(values), util.McpSpawnForAgent("omp", toolID).Args)
	}
	return false
}

func ompCodegraphTarget(args []string) bool {
	if len(args) == 3 && isOmpBinary(args[0], "codegraph") {
		return args[1] == "serve" && args[2] == "--mcp"
	}
	if len(args) == 5 && isOmpCmd(args[0]) && args[1] == "/c" && isOmpBinary(args[2], "codegraph") {
		return args[3] == "serve" && args[4] == "--mcp"
	}
	if len(args) == 7 && isOmpCmd(args[0]) && args[1] == "/c" && isOmpBinary(args[2], "npx") {
		return args[3] == "--no-install" && args[4] == "@colbymchenry/codegraph" && args[5] == "serve" && args[6] == "--mcp"
	}
	return len(args) == 5 && isOmpBinary(args[0], "npx") && args[1] == "--no-install" && args[2] == "@colbymchenry/codegraph" && args[3] == "serve" && args[4] == "--mcp"
}

func ompContextModeTarget(args []string) bool {
	if len(args) == 1 && isOmpBinary(args[0], "context-mode") {
		return true
	}
	if len(args) == 3 && isOmpCmd(args[0]) && args[1] == "/c" && isOmpBinary(args[2], "context-mode") {
		return true
	}
	return len(args) == 3 && isOmpBinary(args[0], "npx") && args[1] == "--no-install" && args[2] == "context-mode" ||
		len(args) == 5 && isOmpCmd(args[0]) && args[1] == "/c" && isOmpBinary(args[2], "npx") && args[3] == "--no-install" && args[4] == "context-mode"
}

func isOmpCmd(command string) bool { return isOmpBinary(command, "cmd") }

func isOmpBinary(command, name string) bool {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(strings.ReplaceAll(command, "\\", "/"))), ".exe")
	return base == name || base == name+".cmd" || base == name+".bat"
}

func ompStrings(v any) ([]string, bool) {
	a, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(a))
	for _, x := range a {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func RemoveOmpMcp(toolID string) bool {
	raw, ok := util.ReadFileSafe(ompMcpFile())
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
	v, ok := cfg.Get("mcpServers")
	if !ok {
		return false
	}
	servers, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	entry, ok := servers.Get(toolID)
	if !ok || !ompMcpManaged(toolID, entry) {
		return false
	}
	servers.Delete(toolID)
	return util.WriteJSONC(ompMcpFile(), raw, cfg) == nil
}

func OmpMcpHas(toolID string) bool {
	raw, ok := util.ReadFileSafe(ompMcpFile())
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	v, ok := cfg.Get("mcpServers")
	if !ok {
		return false
	}
	servers, ok := v.(*util.OrderedMap)
	if !ok {
		return false
	}
	entry, ok := servers.Get(toolID)
	if !ok {
		return false
	}
	return ompMcpEqual(entry, ompMcpEntry(toolID))
}

func ompMcpEntry(toolID string) *util.OrderedMap {
	var spawn util.McpSpawn
	if toolID == "codegraph" {
		spawn = util.WrapAutoIndex("omp", util.PickMcpSpawn("codegraph", "serve", "--mcp"))
	} else {
		spawn = util.McpSpawnForAgent("omp", toolID)
	}
	entry := util.NewOrderedMap()
	entry.Set("type", "stdio")
	entry.Set("command", spawn.Command)
	entry.Set("args", toAnySlice(spawn.Args))
	return entry
}

func HasOmpRtkExtension() bool {
	return util.Exists(filepath.Join(ompExtensionsDir(), "tokless-rtk.ts"))
}

// --- Oh My Pi (omp) headroom HTTP proxy ---

func ompModelsFile() string    { return filepath.Join(OmpAgentDirResolved(), "models.yml") }
func ompConfigFile() string    { return filepath.Join(OmpAgentDirResolved(), "config.yml") }
func ompRoleStateFile() string { return filepath.Join(util.ToklessDataDir(), "omp-role-prev") }

var ompWriteFile = util.WriteFile

const ompRoleModel = "deepseek-v4-flash"

func ompManagedHeadroomFields() map[string]string {
	return map[string]string{
		"baseUrl": ProxyEndpointFor("opencode"),
		"apiKey":  proxyWireKey(),
		"api":     "openai-completions",
	}
}

const ompDiscoveryType = "openai-models-list"

func ompRoleTarget() string { return "headroom/" + ompRoleModel + ":high" }

// ompRoleState records who owned modelRoles.default before tokless wired
// it, so unwire restores exactly that and nothing else. A default role
// that already pointed at the headroom target is foreign: it is recorded
// as pre-existing and left in place on unwire instead of being deleted.
// The same ownership record also marks a headroom provider that was
// already exactly managed before tokless touched the config, so unwire
// leaves that provider intact instead of deleting it.
type ompRoleState struct {
	mode                string // "absent", "value" or "preexisting"
	prev                string // previous default value when mode is "value"
	providerPreexisting bool   // headroom provider predates tokless wiring
}

const (
	ompRoleStatePrefix  = "tokless-omp-role-v1\n"
	ompProxyStatePrefix = "tokless-omp-state-v2\n"
)

func (s ompRoleState) encode() string {
	mode := s.mode
	if mode != "absent" && mode != "value" && mode != "preexisting" {
		mode = "preexisting"
	}
	if !s.providerPreexisting {
		if mode == "value" {
			return ompRoleStatePrefix + "value\n" + s.prev
		}
		return ompRoleStatePrefix + mode + "\n"
	}
	var b strings.Builder
	b.WriteString(ompProxyStatePrefix)
	b.WriteString("role=" + mode + "\n")
	if mode == "value" {
		b.WriteString("prev=" + s.prev + "\n")
	}
	b.WriteString("provider=preexisting\n")
	return b.String()
}

// decodeOmpRoleState also accepts the legacy plain previous-value format
// and the v1 role-only format; an empty legacy file meant there was no
// default role before wiring. A prefixed record with an unknown mode is
// corrupt: it decodes to a no-op state so it can never be written into
// config.yml as a role value.
func decodeOmpRoleState(raw string) ompRoleState {
	if strings.HasPrefix(raw, ompProxyStatePrefix) {
		// v2 records are only written for provider-preexisting ownership.
		st := ompRoleState{mode: "preexisting", providerPreexisting: true}
		for _, line := range strings.Split(raw[len(ompProxyStatePrefix):], "\n") {
			if line == "" {
				continue
			}
			key, val, ok := strings.Cut(line, "=")
			if !ok {
				st.mode = "preexisting"
				st.prev = ""
				continue
			}
			switch key {
			case "role":
				switch val {
				case "absent", "preexisting":
					st.mode = val
					st.prev = ""
				case "value":
					st.mode = "value"
					st.prev = ""
				default:
					st.mode = "preexisting"
					st.prev = ""
				}
			case "prev":
				if st.mode == "value" {
					st.prev = strings.TrimRight(val, "\r\n")
				}
			case "provider":
				// Any malformed provider marker is treated as corrupt,
				// and corrupt records must never delete the provider.
				st.providerPreexisting = true
			}
		}
		return st
	}
	if strings.HasPrefix(raw, ompRoleStatePrefix) {
		rest := raw[len(ompRoleStatePrefix):]
		mode, prev, _ := strings.Cut(rest, "\n")
		switch mode {
		case "absent", "preexisting":
			return ompRoleState{mode: mode}
		case "value":
			return ompRoleState{mode: "value", prev: strings.TrimRight(prev, "\r\n")}
		default:
			return ompRoleState{mode: "preexisting", providerPreexisting: true}
		}
	}
	if raw == "" {
		return ompRoleState{mode: "absent"}
	}
	raw = strings.TrimRight(raw, "\r\n")
	if raw == "" {
		return ompRoleState{mode: "absent"}
	}
	if raw == ompRoleTarget() {
		return ompRoleState{mode: "preexisting"}
	}
	return ompRoleState{mode: "value", prev: raw}
}

// ConfigureOmpProxy wires omp through its additive OpenAI-compatible provider.
func ConfigureOmpProxy() (changed bool, file string) {
	file = ompModelsFile()
	if err := withProxyRouteStashLock(func() error {
		changed, file = configureOmpProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("omp proxy lock failed: " + err.Error())
	}
	return changed, file
}

func configureOmpProxyLocked() (changed bool, file string) {
	p := ompModelsFile()
	if !proxyRouteStashValid("omp") {
		return false, p
	}
	raw, ok := util.ReadFileSafe(p)
	if !ok {
		return false, p
	}
	stashRaw, stashExists := util.ReadFileSafe(proxyRouteStashPath("omp"))
	nativeChanged, nativeHandled, nativeErr := func() (nativeChanged, nativeHandled bool, err error) {
		err = func() error {
			prevStashLen := len(loadProxyRouteStashLocked("omp"))
			if ompYamlHasDuplicateProviders(raw) {
				nativeHandled = true
				return nil
			}
			nativeRaw, nativeFound, nChanged, nativeStash, nativeOK := ompYamlWriteNativeRoutesLocked(raw)
			if !nativeFound && prevStashLen > 0 {
				if err := saveProxyRouteStash("omp", nativeStash); err != nil {
					return err
				}
				nativeHandled = true
				return nil
			}
			if nativeFound {
				nativeChanged = nChanged
				nativeHandled = true
				if !nativeOK {
					return nil
				}
				if !nChanged {
					if err := saveProxyRouteStash("omp", nativeStash); err != nil {
						return err
					}
					return nil
				}
				if err := saveProxyRouteStash("omp", nativeStash); err != nil {
					return err
				}
				if err := ompWriteFile(p, nativeRaw); err != nil {
					restoreProxyRouteStashLogged("omp", stashRaw, stashExists)
					return err
				}
			}
			return nil
		}()
		return
	}()
	if nativeErr != nil {
		return false, p
	}
	if nativeHandled {
		return nativeChanged, p
	}
	next, ok := ompYamlWriteHeadroom(raw)
	if !ok {
		return false, p
	}
	providerExact := false
	if ref := ompYamlScan(raw); ref.provider >= 0 {
		providerExact = ompYamlHeadroomManaged(raw)
	}
	config := ompConfigFile()
	modelsBefore := raw
	roleStateBefore, roleStateExisted := util.ReadFileSafe(ompRoleStateFile())
	if !roleStateExisted && util.Exists(ompRoleStateFile()) {
		// An unreadable ownership record must not be overwritten;
		// without it unwire could not tell foreign from managed.
		return false, p
	}
	existingState := ompRoleState{}
	providerPreexisting := false
	if roleStateExisted {
		existingState = decodeOmpRoleState(roleStateBefore)
		providerPreexisting = existingState.providerPreexisting && providerExact
	} else if providerExact {
		providerPreexisting = true
	}
	configRaw, configExisted := util.ReadFileSafe(config)
	if !configExisted {
		if util.Exists(config) {
			return false, p
		}
		configRaw = ""
	}
	roleNext, roleState, roleChanged, stateWrite, ok := ompYamlWriteRole(configRaw, ompRoleTarget(), roleStateExisted)
	if !ok {
		return false, p
	}
	if roleStateExisted && !stateWrite {
		if existingState.providerPreexisting != providerPreexisting {
			existingState.providerPreexisting = providerPreexisting
			roleState = existingState
			stateWrite = true
		}
	} else {
		roleState.providerPreexisting = providerPreexisting
	}
	if next != raw {
		if err := ompWriteFile(p, next); err != nil {
			return false, p
		}
		changed = true
	}
	if stateWrite {
		if err := util.WriteFile(ompRoleStateFile(), roleState.encode()); err != nil {
			if next != modelsBefore {
				_ = ompWriteFile(p, modelsBefore)
			}
			return false, p
		}
	}
	if roleChanged {
		if err := ompWriteFile(config, roleNext); err != nil {
			if roleStateExisted {
				_ = util.WriteFile(ompRoleStateFile(), roleStateBefore)
			} else {
				_ = os.Remove(ompRoleStateFile())
			}
			if next != modelsBefore {
				_ = ompWriteFile(p, modelsBefore)
			}
			if !configExisted {
				_ = os.Remove(config)
			}
			return false, p
		}
		changed = true
	}
	return changed, p
}

// ompYamlHasDuplicateProviders reports whether any provider key appears
// more than once under providers:, which makes YAML last-wins ambiguous.
func ompYamlHasDuplicateProviders(raw string) bool {
	ref := ompYamlScanProvider(raw, "\x00probe")
	if ref.prov < 0 {
		return false
	}
	lines := strings.Split(raw, "\n")
	directIndent := -1
	for i := ref.prov + 1; i < ref.provEnd; i++ {
		if ind, _, _, _ := ompYamlKeyLine(lines[i]); ind > 0 {
			directIndent = ind
			break
		}
	}
	seen := map[string]int{}
	for i := ref.prov + 1; i < ref.provEnd; i++ {
		if ind, key, _, _ := ompYamlKeyLine(lines[i]); ind == directIndent && key != "" {
			seen[key]++
			if seen[key] > 1 {
				return true
			}
		}
	}
	return false
}

// ompYamlReadableAPI returns the provider's api value when its block is
// structurally readable, even when the transport is unsupported.
func ompYamlReadableAPI(raw, id string) (string, bool) {
	ref := ompYamlScanProvider(raw, id)
	if ref.provider < 0 || ref.duplicate {
		return "", false
	}
	i, exists := ref.fields["api"]
	if !exists {
		return "", false
	}
	lines := strings.Split(raw, "\n")
	_, _, hasValue, v := ompYamlKeyLine(lines[i])
	return v, hasValue
}

func ompYamlWriteNativeRoutes(raw string) (next string, found, changed bool, stash map[string]proxyRouteStashEntry, ok bool) {
	return ompYamlWriteNativeRoutesLocked(raw)
}

// ompYamlWriteNativeRoutesLocked requires withProxyRouteStashLock held.
func ompYamlWriteNativeRoutesLocked(raw string) (next string, found, changed bool, stash map[string]proxyRouteStashEntry, ok bool) {
	stash = loadProxyRouteStashLocked("omp")
	next = raw
	routed := map[string]bool{}
	present := map[string]bool{}
	unsupported := map[string]bool{}
	for _, id := range ompYamlProviderNames(raw) {
		if id == "headroom" {
			continue
		}
		present[id] = true
		api, _, base, header, _, routeOK := ompYamlProviderRoute(next, id)
		if !routeOK {
			if a, readable := ompYamlReadableAPI(next, id); readable && proxyEndpointForAPI(a) == "" {
				unsupported[id] = true
			}
			continue
		}
		found = true
		endpoint := proxyEndpointForAPI(api)
		upstream := normalizedHeadroomUpstream(base, api)
		if sameProxyBase(base, endpoint) && header != "" {
			upstream = header
		}
		var entry proxyRouteStashEntry
		var routeChanged bool
		next, entry, routeChanged, _, ok = ompYamlWriteProviderRoute(next, id, endpoint, upstream)
		if !ok {
			return raw, found, false, stash, false
		}
		if entry.Provider != "" {
			if previous, exists := stash[id]; exists {
				entry = previous
			} else if !routeChanged {
				entry = proxyRouteStashEntry{}
			}
			if entry.Provider != "" {
				stash[id] = entry
			}
		}
		routed[id] = true
		changed = changed || routeChanged
	}
	for id := range stash {
		if !routed[id] && (!present[id] || unsupported[id]) {
			delete(stash, id)
		}
	}
	return next, found, changed, stash, true
}

func providerBaseFromOmp(raw, id string) string {
	_, _, base, _, _, _ := ompYamlProviderRoute(raw, id)
	return base
}

// RemoveOmpProxy removes only tokless-owned omp wiring and restores prior role.
var errOmpRemoveFailed = errors.New("omp models write failed")

func RemoveOmpProxy() bool {
	removed := false
	if err := withProxyRouteStashLock(func() error {
		removed = removeOmpProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("omp proxy lock failed: " + err.Error())
	}
	return removed
}

func removeOmpProxyLocked() bool {
	if !proxyRouteStashValid("omp") {
		return false
	}
	changed := false
	if len(loadProxyRouteStashLocked("omp")) > 0 {
		if err := func() error {
			stash := loadProxyRouteStashLocked("omp")
			if len(stash) == 0 {
				return nil
			}
			raw, ok := util.ReadFileSafe(ompModelsFile())
			if !ok {
				if util.Exists(ompModelsFile()) {
					return errOmpRemoveFailed
				}
				return nil
			}
			remaining := map[string]proxyRouteStashEntry{}
			next := raw
			for id, entry := range stash {
				var restored bool
				next, restored = ompYamlRestoreProviderRoute(next, entry)
				if !restored {
					remaining[id] = entry
				} else {
					changed = true
				}
			}
			if changed && ompWriteFile(ompModelsFile(), next) != nil {
				return errOmpRemoveFailed
			}
			if err := saveProxyRouteStash("omp", remaining); err != nil {
				_ = ompWriteFile(ompModelsFile(), raw)
				return err
			}
			// Continue below to clean legacy role state from older wiring.
			return nil
		}(); err != nil {
			return false
		}
	}
	stateRaw, stateReadable := util.ReadFileSafe(ompRoleStateFile())
	state := ompRoleState{mode: "preexisting", providerPreexisting: true}
	if stateReadable {
		state = decodeOmpRoleState(stateRaw)
	}
	skipHeadroom := !stateReadable || state.providerPreexisting
	modelsPath := ompModelsFile()
	modelsRaw, modelsReadable := util.ReadFileSafe(modelsPath)
	if util.Exists(modelsPath) && !modelsReadable {
		// Cannot inspect or remove pending managed model wiring; leave
		// ownership state and role intact for a retry.
		return false
	}
	if modelsReadable {
		next := modelsRaw
		headroomRemoved := false
		if !skipHeadroom {
			next, headroomRemoved = ompYamlRemoveHeadroom(next)
		}
		next, legacyRemoved := ompYamlRemoveLegacyAnthropic(next)
		if headroomRemoved || legacyRemoved {
			if ompWriteFile(modelsPath, next) != nil {
				return false
			}
			changed = true
		}
	}
	// Role unwire is ownership driven: only a recorded state may touch
	// modelRoles.default. With no state the role is foreign (or its
	// record is gone) and stays exactly as the user left it.
	if stateReadable {
		configRaw, configOK := util.ReadFileSafe(ompConfigFile())
		configExists := util.Exists(ompConfigFile())
		removeState := false
		if configOK {
			next, did := ompYamlRestoreRole(configRaw, state)
			if did {
				if ompWriteFile(ompConfigFile(), next) == nil {
					changed = true
					removeState = true
				}
			} else {
				removeState = true
			}
		} else if !configExists {
			removeState = true
		}
		if removeState {
			if err := os.Remove(ompRoleStateFile()); err == nil {
				changed = true
			}
		}
	}
	return changed
}

// OmpProxyWired reports whether managed provider and default role are present.
func OmpProxyWired() bool {
	models, ok := util.ReadFileSafe(ompModelsFile())
	if !ok {
		return false
	}
	if ompYamlHasDuplicateProviders(models) {
		return false
	}
	if stash := loadProxyRouteStash("omp"); len(stash) > 0 {
		matched := 0
		for id, entry := range stash {
			api, _, base, header, _, routeOK := ompYamlProviderRoute(models, id)
			if routeOK && sameProxyBase(base, proxyEndpointForAPI(api)) && header == entry.Upstream {
				matched++
			}
		}
		if matched != len(stash) {
			return false
		}
		for _, id := range ompYamlProviderNames(models) {
			if id == "headroom" {
				continue
			}
			api, _, base, header, _, routeOK := ompYamlProviderRoute(models, id)
			if !routeOK || proxyEndpointForAPI(api) == "" {
				continue
			}
			entry, ok := stash[id]
			if !ok || !sameProxyBase(base, proxyEndpointForAPI(api)) || header != entry.Upstream {
				return false
			}
		}
		return true
	}
	config, ok := util.ReadFileSafe(ompConfigFile())
	if !ok {
		return false
	}
	return ompYamlHeadroomManaged(models) && ompYamlRole(config) == ompRoleTarget()
}

// OmpProxyPresent reports whether tokless owns any omp proxy wiring: a
// native route stash or an ownership record that is not fully preexisting.
// A preexisting provider+role looks wired but belongs to the user.
func OmpProxyPresent() bool {
	if len(loadProxyRouteStash("omp")) > 0 {
		return true
	}
	raw, ok := util.ReadFileSafe(ompRoleStateFile())
	if !ok {
		return false
	}
	st := decodeOmpRoleState(raw)
	return !(st.mode == "preexisting" && st.providerPreexisting)
}

// ompYamlKeyRe matches a YAML mapping-key line: indent, key, then anything.
var ompYamlKeyRe = regexp.MustCompile(`^(\s*)([A-Za-z0-9_.-]+):(\s*)(.*)$`)

// ompYamlKeyLine parses a mapping-key line. (indent, key, hasValue, value).
func ompYamlKeyLine(line string) (int, string, bool, string) {
	m := ompYamlKeyRe.FindStringSubmatch(line)
	if m == nil {
		return -1, "", false, ""
	}
	rest := strings.TrimSpace(m[4])
	if strings.HasPrefix(rest, "#") {
		rest = ""
	}
	if rest != "" {
		if i := strings.Index(rest, " #"); i >= 0 {
			rest = strings.TrimSpace(rest[:i])
		}
		if rest != "" {
			if len(rest) >= 2 && (rest[0] == '"' || rest[0] == '\'') && rest[len(rest)-1] == rest[0] {
				rest = rest[1 : len(rest)-1]
			}
			return len(m[1]), m[2], true, rest
		}
	}
	return len(m[1]), m[2], false, ""
}

// ompYamlRef locates the providers → anthropic → baseUrl chain in models.yml.
type ompYamlRef struct {
	prov, provEnd, provider, providerIndent, providerEnd int
	fields                                               map[string]int
	duplicate                                            bool
}

func ompYamlScan(raw string) ompYamlRef {
	return ompYamlScanProvider(raw, "headroom")
}

func ompYamlScanProvider(raw, wanted string) ompYamlRef {
	ref := ompYamlRef{prov: -1, provider: -1, providerEnd: -1, fields: map[string]int{}}
	lines := strings.Split(raw, "\n")
	for i, l := range lines {
		if ind, key, _, _ := ompYamlKeyLine(l); ind == 0 && key == "providers" {
			ref.prov = i
			break
		}
	}
	if ref.prov == -1 {
		return ref
	}
	ref.provEnd = len(lines)
	for i := ref.prov + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if ind, _, _, _ := ompYamlKeyLine(lines[i]); ind == 0 {
			ref.provEnd = i
			break
		}
	}
	directIndent := -1
	for i := ref.prov + 1; i < ref.provEnd; i++ {
		if ind, _, _, _ := ompYamlKeyLine(lines[i]); ind > 0 {
			directIndent = ind
			break
		}
	}
	seen := 0
	for i := ref.prov + 1; i < ref.provEnd; i++ {
		if ind, key, _, _ := ompYamlKeyLine(lines[i]); key == wanted && ind == directIndent {
			seen++
			if seen == 1 {
				ref.provider, ref.providerIndent = i, ind
			}
		}
	}
	if seen > 1 {
		ref.duplicate = true
		ref.provider = -1
		return ref
	}
	if ref.provider == -1 {
		return ref
	}
	ref.providerEnd = ref.provEnd
	for i := ref.provider + 1; i < ref.provEnd; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if ind, _, _, _ := ompYamlKeyLine(lines[i]); ind >= 0 && ind <= ref.providerIndent {
			ref.providerEnd = i
			break
		}
	}
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		if ind, key, _, _ := ompYamlKeyLine(lines[i]); ind == ref.providerIndent+2 {
			ref.fields[key] = i
		}
	}
	return ref
}

func ompYamlProviderNames(raw string) []string {
	lines := strings.Split(raw, "\n")
	ref := ompYamlRef{prov: -1, provEnd: len(lines)}
	for i, line := range lines {
		if ind, key, _, _ := ompYamlKeyLine(line); ind == 0 && key == "providers" {
			ref.prov = i
			break
		}
	}
	if ref.prov < 0 {
		return nil
	}
	for i := ref.prov + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if ind, _, _, _ := ompYamlKeyLine(lines[i]); ind == 0 {
			ref.provEnd = i
			break
		}
	}
	directIndent := -1
	for i := ref.prov + 1; i < ref.provEnd; i++ {
		if ind, _, _, _ := ompYamlKeyLine(lines[i]); ind > 0 {
			directIndent = ind
			break
		}
	}
	if directIndent < 0 {
		return nil
	}
	var names []string
	for i := ref.prov + 1; i < ref.provEnd; i++ {
		if ind, key, _, _ := ompYamlKeyLine(lines[i]); ind == directIndent && key != "" {
			names = append(names, key)
		}
	}
	return names
}

func ompYamlProviderRoute(raw, id string) (api, baseKey, base string, headerValue string, hadHeader bool, ok bool) {
	ref := ompYamlScanProvider(raw, id)
	if ref.provider < 0 || ref.duplicate {
		return "", "", "", "", false, false
	}
	lines := strings.Split(raw, "\n")
	api, apiOK := "", false
	if i, exists := ref.fields["api"]; exists {
		_, _, _, api = ompYamlKeyLine(lines[i])
		apiOK = true
	}
	if !apiOK || proxyEndpointForAPI(api) == "" {
		return "", "", "", "", false, false
	}
	for _, key := range []string{"baseUrl", "baseURL"} {
		if i, exists := ref.fields[key]; exists {
			_, _, _, base = ompYamlKeyLine(lines[i])
			baseKey = key
			break
		}
	}
	if baseKey == "" || strings.TrimSpace(base) == "" {
		return "", "", "", "", false, false
	}
	headerIndent := ref.providerIndent + 4
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		if strings.HasPrefix(lines[i], "\t") {
			return "", "", "", "", false, false
		}
		ind, key, hasValue, value := ompYamlKeyLine(lines[i])
		if ind == ref.providerIndent+2 && key == "headers" && hasValue {
			return "", "", "", "", false, false
		}
		if ind == headerIndent && key == headroomBaseURLHeader {
			return api, baseKey, base, value, true, true
		}
	}
	return api, baseKey, base, "", false, true
}

func ompYamlWriteProviderRoute(raw, id, endpoint, upstream string) (next string, original proxyRouteStashEntry, changed, found, ok bool) {
	_, baseKey, base, headerValue, hadHeader, routeOK := ompYamlProviderRoute(raw, id)
	if !routeOK {
		return raw, proxyRouteStashEntry{}, false, false, true
	}
	found = true
	if headerValue != "" && headerValue != upstream && !sameProxyBase(base, endpoint) {
		return raw, proxyRouteStashEntry{}, false, found, false
	}
	if sameProxyBase(base, endpoint) {
		if headerValue == upstream {
			return raw, proxyRouteStashEntry{Provider: id, BaseURL: base, Upstream: upstream, BaseKey: baseKey, HadHeader: hadHeader, Header: headerValue}, false, found, true
		}
		return raw, proxyRouteStashEntry{}, false, found, false
	}
	lines := strings.Split(raw, "\n")
	ref := ompYamlScanProvider(raw, id)
	baseIdx := ref.fields[baseKey]
	baseLine := lines[baseIdx]
	spliced := false
	if keyIdx := strings.Index(baseLine, baseKey+":"); keyIdx >= 0 {
		from := keyIdx + len(baseKey) + 1
		if i := strings.Index(baseLine[from:], base); i >= 0 {
			at := from + i
			lines[baseIdx] = baseLine[:at] + endpoint + baseLine[at+len(base):]
			spliced = true
		}
	}
	if !spliced {
		lines[baseIdx] = strings.Repeat(" ", ref.providerIndent+2) + baseKey + ": " + endpoint
		baseLine = ""
	}
	headerLineText := ""
	headerLine := -1
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		ind, key, _, _ := ompYamlKeyLine(lines[i])
		if ind == ref.providerIndent+2 && key == "headers" {
			prefix := lines[i][:len(lines[i])-len(strings.TrimLeft(lines[i], " \t"))]
			for j := i + 1; j < ref.providerEnd; j++ {
				if strings.TrimSpace(lines[j]) == "" {
					continue
				}
				childInd, childKey, _, _ := ompYamlKeyLine(lines[j])
				if childInd <= ind {
					break
				}
				if childInd == ind+2 && childKey == headroomBaseURLHeader {
					headerLine = j
					break
				}
			}
			if headerLine < 0 {
				lines = ompYamlInsertLine(lines, i+1, prefix+"  "+headroomBaseURLHeader+": "+upstream)
			} else if hdr := lines[headerLine]; headerValue != "" {
				hdrFrom := 0
				if k := strings.Index(hdr, headroomBaseURLHeader+":"); k >= 0 {
					hdrFrom = k + len(headroomBaseURLHeader) + 1
				}
				if j2 := strings.Index(hdr[hdrFrom:], headerValue); j2 >= 0 {
					headerLineText = lines[headerLine]
					at := hdrFrom + j2
					lines[headerLine] = hdr[:at] + upstream + hdr[at+len(headerValue):]
				} else {
					lines[headerLine] = prefix + "  " + headroomBaseURLHeader + ": " + upstream
				}
			} else {
				lines[headerLine] = prefix + "  " + headroomBaseURLHeader + ": " + upstream
			}
			return strings.Join(lines, "\n"), proxyRouteStashEntry{Provider: id, BaseURL: base, Upstream: upstream, BaseKey: baseKey, HadHeader: hadHeader, Header: headerValue, BaseLine: baseLine, HeaderLine: headerLineText}, true, found, true
		}
	}
	insertAt := ref.providerEnd
	for insertAt > ref.provider+1 && strings.TrimSpace(lines[insertAt-1]) == "" {
		insertAt--
	}
	lines = ompYamlInsertLines(lines, insertAt, strings.Repeat(" ", ref.providerIndent+2)+"headers:", strings.Repeat(" ", ref.providerIndent+4)+headroomBaseURLHeader+": "+upstream)
	return strings.Join(lines, "\n"), proxyRouteStashEntry{Provider: id, BaseURL: base, Upstream: upstream, BaseKey: baseKey, HadHeader: hadHeader, Header: headerValue, BaseLine: baseLine}, true, found, true
}

func ompYamlRestoreProviderRoute(raw string, entry proxyRouteStashEntry) (string, bool) {
	api, baseKey, base, headerValue, _, ok := ompYamlProviderRoute(raw, entry.Provider)
	if !ok || !sameProxyBase(base, proxyEndpointForAPI(api)) || headerValue != entry.Upstream {
		return raw, false
	}
	lines := strings.Split(raw, "\n")
	ref := ompYamlScanProvider(raw, entry.Provider)
	if baseIdx, exists := ref.fields[baseKey]; exists && entry.BaseLine != "" {
		lines[baseIdx] = entry.BaseLine
	} else if baseIdx, exists := ref.fields[baseKey]; exists {
		lines[baseIdx] = strings.Repeat(" ", ref.providerIndent+2) + baseKey + ": " + entry.BaseURL
	}
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		ind, key, _, _ := ompYamlKeyLine(lines[i])
		if ind != ref.providerIndent+2 || key != "headers" {
			continue
		}
		for j := i + 1; j < ref.providerEnd; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			childInd, childKey, _, _ := ompYamlKeyLine(lines[j])
			if childInd <= ind {
				break
			}
			if childInd == ind+2 && childKey == headroomBaseURLHeader {
				if entry.HadHeader {
					if entry.HeaderLine != "" {
						lines[j] = entry.HeaderLine
					} else {
						lines[j] = strings.Repeat(" ", childInd) + headroomBaseURLHeader + ": " + entry.Header
					}
				} else {
					lines = append(lines[:j], lines[j+1:]...)
				}
				break
			}
		}
		break
	}
	return ompYamlRemoveEmptyHeaders(strings.Join(lines, "\n"), entry.Provider), true
}

func ompYamlRemoveEmptyHeaders(raw, id string) string {
	ref := ompYamlScanProvider(raw, id)
	if ref.provider < 0 {
		return raw
	}
	lines := strings.Split(raw, "\n")
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		ind, key, _, _ := ompYamlKeyLine(lines[i])
		if ind != ref.providerIndent+2 || key != "headers" {
			continue
		}
		end := i + 1
		for end < ref.providerEnd {
			if strings.TrimSpace(lines[end]) == "" {
				nxt := end + 1
				for nxt < ref.providerEnd && strings.TrimSpace(lines[nxt]) == "" {
					nxt++
				}
				if nxt >= ref.providerEnd {
					break
				}
				if childInd, _, _, _ := ompYamlKeyLine(lines[nxt]); childInd >= 0 && childInd <= ind {
					break
				}
				end = nxt
				continue
			}
			childInd, _, _, _ := ompYamlKeyLine(lines[end])
			if childInd >= 0 && childInd <= ind {
				break
			}
			end++
		}
		for j := i + 1; j < end; j++ {
			if _, childKey, _, _ := ompYamlKeyLine(lines[j]); childKey != "" {
				return raw
			}
		}
		return strings.Join(append(lines[:i], lines[end:]...), "\n")
	}
	return raw
}

func ompYamlHeadroomManaged(raw string) bool {
	ref := ompYamlScan(raw)
	if ref.provider < 0 {
		return false
	}
	lines := strings.Split(raw, "\n")
	want := ompManagedHeadroomFields()
	for key, value := range want {
		i, ok := ref.fields[key]
		if !ok {
			return false
		}
		_, _, _, have := ompYamlKeyLine(lines[i])
		if have != value {
			return false
		}
	}
	discovery, ok := ref.fields["discovery"]
	if !ok {
		return false
	}
	if _, _, _, value := ompYamlKeyLine(lines[discovery]); value != "" {
		return false
	}
	typeOK := false
	for i := discovery + 1; i < ref.providerEnd; i++ {
		ind, key, _, value := ompYamlKeyLine(lines[i])
		if ind <= ref.providerIndent+2 {
			break
		}
		if ind == ref.providerIndent+4 && key == "type" && value == "openai-models-list" {
			typeOK = true
			break
		}
	}
	if !typeOK {
		return false
	}
	return true
}

func ompYamlWriteHeadroom(raw string) (string, bool) {
	ref := ompYamlScan(raw)
	if ref.duplicate {
		return raw, false
	}
	if ref.provider >= 0 {
		// A provider that is not already exactly managed belongs to
		// the user: adopting it and later stripping the managed-looking
		// fields would delete user-owned api/discovery.type values.
		if !ompYamlHeadroomManaged(raw) {
			return raw, false
		}
		return raw, true
	}
	lines := strings.Split(raw, "\n")
	want := ompManagedHeadroomFields()
	if ref.prov >= 0 {
		if _, _, hasValue, _ := ompYamlKeyLine(lines[ref.prov]); hasValue {
			return raw, false
		}
		return strings.Join(ompYamlInsertLines(lines, ref.provEnd, "  headroom:", "    baseUrl: "+want["baseUrl"], "    apiKey: "+want["apiKey"], "    api: "+want["api"], "    discovery:", "      type: "+ompDiscoveryType), "\n"), true
	}
	{
		out := raw
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "providers:\n  headroom:\n    baseUrl: " + want["baseUrl"] + "\n    apiKey: " + want["apiKey"] + "\n    api: " + want["api"] + "\n    discovery:\n      type: " + ompDiscoveryType + "\n"
		return out, true
	}
}

// ompYamlCommentOrBlank reports whether a YAML line carries no content.
// Blank and comment-only lines never make a provider block foreign.
func ompYamlCommentOrBlank(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "" || strings.HasPrefix(trimmed, "#")
}

// ompYamlRemoveHeadroom strips only the managed fields from the headroom
// provider. A provider the user already had (name, models, headers,
// extra discovery keys) keeps everything foreign; the block itself is
// deleted only when nothing but comments or blank lines remains, and
// comment lines are kept when the block is deleted.
func ompYamlRemoveHeadroom(raw string) (string, bool) {
	ref := ompYamlScan(raw)
	if ref.provider < 0 || !ompYamlHeadroomManaged(raw) {
		return raw, false
	}
	lines := strings.Split(raw, "\n")
	want := ompManagedHeadroomFields()
	remove := map[int]bool{}
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		ind, key, _, value := ompYamlKeyLine(lines[i])
		if ind == ref.providerIndent+2 {
			if managed, isManaged := want[key]; isManaged && value == managed {
				remove[i] = true
			}
		}
	}
	if discovery, exists := ref.fields["discovery"]; exists {
		childEnd := ref.providerEnd
		for j := discovery + 1; j < ref.providerEnd; j++ {
			if ind, _, _, _ := ompYamlKeyLine(lines[j]); ind >= 0 && ind <= ref.providerIndent+2 {
				childEnd = j
				break
			}
		}
		for j := discovery + 1; j < childEnd; j++ {
			ind, key, _, value := ompYamlKeyLine(lines[j])
			if ind == ref.providerIndent+4 && key == "type" && value == ompDiscoveryType {
				remove[j] = true
			}
		}
		discoveryEmpty := true
		for j := discovery + 1; j < childEnd; j++ {
			if !remove[j] && !ompYamlCommentOrBlank(lines[j]) {
				discoveryEmpty = false
				break
			}
		}
		if discoveryEmpty {
			remove[discovery] = true
		}
	}
	if len(remove) == 0 {
		return raw, false
	}
	for i := ref.provider + 1; i < ref.providerEnd; i++ {
		if remove[i] || ompYamlCommentOrBlank(lines[i]) {
			continue
		}
		// User-added fields make the block theirs: stripping the managed
		// fields could leave a provider without its required baseUrl/api.
		// Leave the whole block untouched and let it be treated as adopted.
		return raw, false
	}
	kept := make([]string, 0, len(lines))
	for i, line := range lines {
		if i == ref.provider || remove[i] {
			continue
		}
		if i > ref.provider && i < ref.providerEnd {
			if ompYamlCommentOrBlank(line) {
				kept = append(kept, line)
			}
			continue
		}
		kept = append(kept, line)
	}
	return ompYamlDropEmptyTopKey(strings.Join(kept, "\n"), "providers"), true
}

// ompYamlDropEmptyTopKey removes an empty top-level mapping key so unwire
// does not leave "providers: null" or "modelRoles: null" behind. An inline
// comment on the dropped key line is preserved as a standalone comment.
func ompYamlDropEmptyTopKey(raw, key string) string {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		ind, k, hasValue, _ := ompYamlKeyLine(line)
		if ind != 0 || k != key || hasValue {
			continue
		}
		hasContent := false
		for j := i + 1; j < len(lines); j++ {
			childInd, childKey, _, _ := ompYamlKeyLine(lines[j])
			if childInd == 0 && childKey != "" {
				break
			}
			if ompYamlCommentOrBlank(lines[j]) {
				continue
			}
			if childInd > 0 {
				hasContent = true
				break
			}
			// Unknown top-level content: keep the key rather than guess.
			hasContent = true
			break
		}
		if hasContent {
			return raw
		}
		replacement := ""
		if idx := strings.Index(line, "#"); idx >= 0 {
			replacement = strings.Repeat(" ", ind) + line[idx:]
		}
		out := make([]string, 0, len(lines))
		out = append(out, lines[:i]...)
		if replacement != "" {
			out = append(out, replacement)
		}
		out = append(out, lines[i+1:]...)
		return strings.Join(out, "\n")
	}
	return raw
}

func ompYamlRemoveLegacyAnthropic(raw string) (string, bool) {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		ind, key, _, _ := ompYamlKeyLine(line)
		if ind != 2 || key != "anthropic" {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			childInd, childKey, _, value := ompYamlKeyLine(lines[j])
			if childInd <= ind {
				break
			}
			if childInd == ind+2 && childKey == "baseUrl" && value == util.HeadroomProxyURL() {
				return strings.Join(append(lines[:j], lines[j+1:]...), "\n"), true
			}
		}
	}
	return raw, false
}

func ompYamlRole(raw string) string {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		_, key, _, _ := ompYamlKeyLine(line)
		if key != "modelRoles" {
			continue
		}
		for _, child := range lines[i+1:] {
			ind, k, _, v := ompYamlKeyLine(child)
			if ind > 0 && k == "default" {
				return v
			}
			if ind == 0 {
				break
			}
		}
	}
	return ""
}

// ompYamlRawAfterColon returns the original text after a mapping key's
// colon, including its leading spacing, so role restore preserves quotes,
// comments, and formatting.
func ompYamlRawAfterColon(line string) string {
	m := ompYamlKeyRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return m[3] + m[4]
}

// ompYamlWriteRole points modelRoles.default at target and reports the
// ownership state to persist. When the default already is the target and
// no state exists yet, the role is foreign: stateWrite records it as
// pre-existing so a later unwire leaves it alone. When state already
// exists, tokless wired the role earlier and the recorded state stands.
func ompYamlWriteRole(raw, target string, stateExisted bool) (next string, state ompRoleState, roleChanged, stateWrite, ok bool) {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		ind, key, hasValue, _ := ompYamlKeyLine(line)
		if ind != 0 || key != "modelRoles" {
			continue
		}
		if hasValue {
			// A scalar or flow mapping cannot take a nested default
			// line without corrupting the file; refuse.
			return raw, ompRoleState{}, false, false, false
		}
		for j := i + 1; j < len(lines); j++ {
			childInd, childKey, _, value := ompYamlKeyLine(lines[j])
			if childInd == 0 {
				break
			}
			if childKey == "default" {
				if value == target {
					return raw, ompRoleState{mode: "preexisting"}, false, !stateExisted, true
				}
				prevRaw := ompYamlRawAfterColon(lines[j])
				lines[j] = strings.Repeat(" ", childInd) + "default: " + target
				return strings.Join(lines, "\n"), ompRoleState{mode: "value", prev: prevRaw}, true, true, true
			}
		}
		return strings.Join(ompYamlInsertLine(lines, i+1, "  default: "+target), "\n"), ompRoleState{mode: "absent"}, true, true, true
	}
	return strings.Join(ompYamlInsertLines(lines, len(lines), "modelRoles: ", "  default: "+target), "\n"), ompRoleState{mode: "absent"}, true, true, true
}

// ompYamlRestoreRole undoes a tokless role write per the recorded
// ownership state. It acts only while the default still is the headroom
// target: a pre-existing foreign role stays, and a role the user changed
// after wiring is theirs, not something unwire may overwrite.
func ompYamlRestoreRole(raw string, state ompRoleState) (string, bool) {
	if state.mode == "preexisting" {
		return raw, false
	}
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		ind, key, _, _ := ompYamlKeyLine(line)
		if ind != 0 || key != "modelRoles" {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			ci, ck, _, value := ompYamlKeyLine(lines[j])
			if ci == 0 {
				break
			}
			if ck == "default" {
				if value != ompRoleTarget() {
					return raw, false
				}
				if state.mode == "absent" {
					next := strings.Join(append(lines[:j], lines[j+1:]...), "\n")
					return ompYamlDropEmptyTopKey(next, "modelRoles"), true
				}
				roleLine := "default: " + state.prev
				if state.prev == "" || state.prev[0] == ' ' || state.prev[0] == '\t' {
					roleLine = "default:" + state.prev
				}
				lines[j] = strings.Repeat(" ", ci) + roleLine
				return strings.Join(lines, "\n"), true
			}
		}
	}
	return raw, false
}

func ompYamlInsertLine(lines []string, at int, line string) []string {
	return append(lines[:at], append([]string{line}, lines[at:]...)...)
}

func ompYamlInsertLines(lines []string, at int, inserted ...string) []string {
	return append(lines[:at], append(inserted, lines[at:]...)...)
}
