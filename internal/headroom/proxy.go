package headroom

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

const (
	// Headroom 0.45 preloads compressors before binding; cold starts exceed 15s.
	headroomProxyReadyTimeout = 60 * time.Second
	proxyStopTimeout          = 5 * time.Second
	proxyProbeTimeout         = 2 * time.Second
	proxyPollInterval         = 300 * time.Millisecond
	proxyIdentityTimeout      = 2 * time.Second
	proxyStartLockWait        = 30 * time.Second
	// Age backstop above a live hold; a dead holder is taken over at once.
	proxyStartLockStale       = 2 * headroomProxyReadyTimeout
	defaultAnthropicTargetURL = "https://api.anthropic.com"
	defaultOpenAITargetURL    = "https://api.openai.com"
)

type proxyOwnership struct {
	PID             int      `json:"pid"`
	Executable      string   `json:"executable"`
	Args            []string `json:"args"`
	Start           string   `json:"start_fingerprint"`
	AllowedBaseURLs string   `json:"allowed_base_urls,omitempty"`
}

type proxySupervisedState struct {
	PID             int      `json:"pid"`
	Executable      string   `json:"executable"`
	Args            []string `json:"args"`
	Start           string   `json:"start_fingerprint"`
	AllowedBaseURLs string   `json:"allowed_base_urls,omitempty"`
	ManagerArgs     []string `json:"manager_args,omitempty"`
}

var (
	proxyLiveZProbe      = proxyLiveZ
	proxySpawn           = spawnDetached
	proxyIdentity        = identifyProcess
	proxyKill            = killProcess
	proxyFindProcess     = os.FindProcess
	proxyWrite           = writeProxyOwnership
	proxyGone            = processGone
	proxyWait            = func(proc *os.Process) error { _, err := proc.Wait(); return err }
	proxySleep           = time.Sleep
	proxyNow             = time.Now
	proxyServingPIDProbe = proxyServingPID
	proxyProcessEnv      = readProcessEnv
	proxyChildExited     = childExited
)

func ProxyPort() int         { return util.HeadroomProxyPort() }
func ProxyURL() string       { return util.HeadroomProxyURL() }
func ProxyOpenAIURL() string { return util.HeadroomProxyOpenAIURL() }

// realUpstreamURLs are the provider hosts Headroom should reach.
func realUpstreamURLs() (anthropic, openai string) {
	anthropic, openai = defaultAnthropicTargetURL, defaultOpenAITargetURL
	if v, set := os.LookupEnv("TOKLESS_HEADROOM_ANTHROPIC_URL"); set {
		if strings.TrimSpace(v) != "" {
			anthropic = strings.TrimSpace(v)
		}
	} else if st, ok := util.ReadProxyRuntime(); ok && st.AnthropicURL != "" {
		anthropic = st.AnthropicURL
	}
	if v, set := os.LookupEnv("TOKLESS_HEADROOM_OPENAI_URL"); set {
		if strings.TrimSpace(v) != "" {
			openai = strings.TrimSpace(v)
		}
	} else if st, ok := util.ReadProxyRuntime(); ok && st.OpenAIURL != "" {
		openai = st.OpenAIURL
	}
	return
}

// ProxyUpstreamURLs returns the URLs passed to `headroom proxy --*-api-url`.
func ProxyUpstreamURLs() (anthropic, openai string) {
	return realUpstreamURLs()
}

// ProxyUpstreamGeminiURLs returns upstream overrides for the Gemini
// (`--gemini-api-url`) and CloudCode (`--cloudcode-api-url`) provider routes.
func ProxyUpstreamGeminiURLs() (gemini, cloudcode string) {
	if value, set := os.LookupEnv("TOKLESS_HEADROOM_GEMINI_URL"); set {
		gemini = strings.TrimSpace(value)
	} else if st, ok := util.ReadProxyRuntime(); ok {
		gemini = st.GeminiURL
	}
	if value, set := os.LookupEnv("TOKLESS_HEADROOM_CLOUDCODE_URL"); set {
		cloudcode = strings.TrimSpace(value)
	} else if value := strings.TrimSpace(os.Getenv("CLOUDCODE_TARGET_API_URL")); value != "" {
		cloudcode = value
	} else if st, ok := util.ReadProxyRuntime(); ok {
		cloudcode = st.CloudCodeURL
	}
	return
}

// defaultCloudCodeTargetURL is the Cloud Code upstream that lists every Antigravity model.
const defaultCloudCodeTargetURL = "https://daily-cloudcode-pa.googleapis.com"

func proxyArgs(port int) []string {
	anthropic, openai := ProxyUpstreamURLs()
	gemini, cloudcode := ProxyUpstreamGeminiURLs()
	return proxyArgsForURLs(port, anthropic, openai, gemini, cloudcode)
}

func proxyArgsForURLs(port int, anthropic, openai, gemini, cloudcode string) []string {
	args := []string{
		"proxy",
		"--port", strconv.Itoa(port),
		// Tokless keeps the provider-prefix cache but disables semantic
		// response caching (see ProxyCachePolicy): the proxy never re-runs or
		// re-serves a semantically-similar prompt.
		"--no-cache",
		"--anthropic-api-url", anthropic,
		"--openai-api-url", openai,
	}
	if gemini != "" {
		args = append(args, "--gemini-api-url", gemini)
	}
	if cloudcode == "" {
		cloudcode = defaultCloudCodeTargetURL
	}
	return append(args, "--cloudcode-api-url", cloudcode)
}

// proxyArgsFromRuntime rebuilds argv from the persisted runtime alone, not the environment.
func proxyArgsFromRuntime(port int) []string {
	if st, ok := util.ReadProxyRuntime(); ok {
		if strings.TrimSpace(st.AnthropicURL) != "" && strings.TrimSpace(st.OpenAIURL) != "" {
			return proxyArgsForURLs(port, st.AnthropicURL, st.OpenAIURL, st.GeminiURL, st.CloudCodeURL)
		}
	}
	return proxyArgs(port)
}

func proxyPortFromRuntime() int {
	if st, ok := util.ReadProxyRuntime(); ok {
		return st.Port
	}
	return ProxyPort()
}

const headroomUpstreamResolveTimeout = "8"

func proxyDaemonEnv() []string {
	blocked := map[string]bool{
		"TOKLESS_PROXY_PROVIDER":              true,
		"TOKLESS_HEADROOM_PROXY_PORT":         true,
		"TOKLESS_HEADROOM_ANTHROPIC_URL":      true,
		"TOKLESS_HEADROOM_OPENAI_URL":         true,
		"TOKLESS_HEADROOM_GEMINI_URL":         true,
		"TOKLESS_HEADROOM_CLOUDCODE_URL":      true,
		"OPENAI_TARGET_API_URL":               true,
		"ANTHROPIC_TARGET_API_URL":            true,
		"GROK_MODELS_BASE_URL":                true,
		"HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S": true,
		"HEADROOM_ALLOWED_BASE_URLS":          true,
	}
	env := os.Environ()
	out := env[:0]
	for _, value := range env {
		key, _, ok := strings.Cut(value, "=")
		// Windows env names are case-insensitive; a lowercase override must
		// not leak past the blocklist into the daemon.
		if !ok || !blocked[strings.ToUpper(key)] {
			out = append(out, value)
		}
	}
	timeout := strings.TrimSpace(os.Getenv("HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S"))
	if timeout == "" {
		timeout = headroomUpstreamResolveTimeout
	}
	out = append(out, "HEADROOM_UPSTREAM_RESOLVE_TIMEOUT_S="+timeout)
	if allowed := headroomAllowedBaseURLs(); allowed != "" {
		out = append(out, "HEADROOM_ALLOWED_BASE_URLS="+allowed)
	}
	out = append(out, headroomDarwinMallocEnv()...)
	return out
}

func headroomDarwinMallocEnv() []string {
	return headroomMallocEnvFor(runtime.GOOS)
}

func headroomChildEnvFor(goos string) []string {
	return append(os.Environ(), headroomMallocEnvFor(goos)...)
}

func headroomMallocEnvFor(goos string) []string {
	if goos != "darwin" {
		return nil
	}
	if val, ok := os.LookupEnv("HEADROOM_MALLOC_TUNING"); ok {
		switch strings.ToLower(val) {
		case "true", "1", "yes", "on":
		default:
			return nil
		}
	}
	out := make([]string, 0, 2)
	for _, entry := range [][2]string{
		{"MallocAggressiveMadvise", "1"},
		{"MallocLargeCache", "0"},
	} {
		if _, ok := os.LookupEnv(entry[0]); ok {
			continue
		}
		out = append(out, entry[0]+"="+entry[1])
	}
	return out
}

func canonicalAllowlistOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty origin")
	}
	if !strings.Contains(raw, "://") {
		return "", fmt.Errorf("origin missing scheme: %s", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.User != nil {
		return "", fmt.Errorf("origin must not contain userinfo: %s", raw)
	}
	if u.RawQuery != "" {
		return "", fmt.Errorf("origin must not contain query string: %s", raw)
	}
	if u.Fragment != "" {
		return "", fmt.Errorf("origin must not contain fragment: %s", raw)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("origin must not contain path: %s", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" {
		return "", fmt.Errorf("unsupported scheme: %s", scheme)
	}
	host := u.Host
	if strings.HasSuffix(host, ":") {
		return "", fmt.Errorf("origin has empty port: %s", raw)
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return "", fmt.Errorf("missing host in origin: %s", raw)
	}
	if strings.Contains(hostname, "%") {
		return "", fmt.Errorf("IPv6 zone identifiers not allowed: %s", raw)
	}
	if strings.ContainsAny(hostname, " \t\r\n") {
		return "", fmt.Errorf("host contains whitespace: %s", raw)
	}
	if strings.HasPrefix(u.Host, "[") || strings.Contains(u.Host, "]") {
		if !strings.HasPrefix(u.Host, "[") || !strings.Contains(u.Host, "]") {
			return "", fmt.Errorf("malformed IPv6 literal in origin: %s", raw)
		}
		if ip := net.ParseIP(hostname); ip == nil || ip.To4() != nil {
			return "", fmt.Errorf("invalid IPv6 address: %s", raw)
		}
	} else if strings.Contains(hostname, ":") {
		return "", fmt.Errorf("invalid colon in hostname: %s", raw)
	}
	port := u.Port()
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p <= 0 || p > 65535 {
			return "", fmt.Errorf("invalid port in origin: %s", raw)
		}
	}
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") || (scheme == "ws" && port == "80") || (scheme == "wss" && port == "443") {
		if strings.Contains(hostname, ":") {
			return fmt.Sprintf("%s://[%s]", scheme, hostname), nil
		}
		return fmt.Sprintf("%s://%s", scheme, hostname), nil
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(hostname, port)), nil
}

func headroomAllowedBaseURLs() string {
	allowed, _ := headroomAllowedBaseURLsChecked()
	return allowed
}

func headroomAllowedBaseURLsChecked() (string, error) {
	allowed := make(map[string]struct{})
	if existing := strings.TrimSpace(os.Getenv("HEADROOM_ALLOWED_BASE_URLS")); existing != "" {
		for _, part := range strings.Split(existing, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			canon, err := canonicalAllowlistOrigin(part)
			if err != nil {
				return "", fmt.Errorf("invalid HEADROOM_ALLOWED_BASE_URLS entry %q: %w", part, err)
			}
			allowed[canon] = struct{}{}
		}
	}
	portStr := strconv.Itoa(util.BYOKGatewayPort())
	for _, origin := range []string{
		"http://127.0.0.1:" + portStr,
		"http://localhost:" + portStr,
	} {
		if canon, err := canonicalAllowlistOrigin(origin); err == nil {
			allowed[canon] = struct{}{}
		}
	}
	routes, err := util.ReadBYOKRoutes()
	if err != nil {
		if os.IsNotExist(err) {
			routes = nil
		} else {
			util.L.Warn("reading BYOK routes for allowlist: " + err.Error())
			routesFile := filepath.Join(util.HeadroomPathsResolved().Root, "byok.routes.json")
			if util.Exists(routesFile) {
				return "", fmt.Errorf("failed to parse configured BYOK route registry: %w", err)
			}
			routes = nil
		}
	}
	for _, r := range routes {
		if r.Upstream != "" {
			if u, err := url.Parse(r.Upstream); err == nil && u.Scheme != "" && u.Host != "" {
				originRaw := fmt.Sprintf("%s://%s", u.Scheme, u.Host)
				if canon, err := canonicalAllowlistOrigin(originRaw); err == nil {
					allowed[canon] = struct{}{}
				} else {
					util.L.Warn("ignoring invalid BYOK upstream origin: " + r.Upstream)
				}
			} else {
				util.L.Warn("ignoring unparseable BYOK upstream: " + r.Upstream)
			}
		}
	}
	keys := make([]string, 0, len(allowed))
	for k := range allowed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ","), nil
}

func ResolveHeadroomBin() string {
	if util.HeadroomInstalled() {
		return util.HeadroomBin()
	}
	return util.Which("headroom")
}

// lastLogLine returns the last non-empty line of path, capped at 300 bytes.
func lastLogLine(path string) string {
	raw, _ := util.ReadFileSafe(path)
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if len(line) > 300 {
		line = strings.ToValidUTF8(line[:300], "")
	}
	return line
}

// startupExitError returns nil while proc is alive. Once the child has exited,
// it reports the exit with the last log line and removes pidFile only when it
// still holds this start's record, without signalling the possibly-reused PID.
func startupExitError(proc *os.Process, name, pidFile, pidRaw string, pidExists bool, logFile string) error {
	exited, status := proxyChildExited(proc)
	if !exited {
		return nil
	}
	msg := name + " exited during startup"
	if status != "" {
		msg += " (" + status + ")"
	}
	if line := lastLogLine(logFile); line != "" {
		msg += ": " + line
	}
	err := errors.New(msg + " — see " + logFile)
	if pidExists && proxyFileMatches(pidFile, pidRaw, pidExists) {
		if rmErr := os.Remove(pidFile); rmErr != nil && !os.IsNotExist(rmErr) {
			err = errors.Join(err, fmt.Errorf("remove ownership record: %w", rmErr))
		}
	}
	return err
}

func ProxyRunning() bool { return proxyLiveZProbe(proxyProbeTimeout) }

// EnsureProxyUp starts the daemon when it is not already running.
// Reloads the BYOK route table so a warm daemon still matches current keys.
// Quiet so hook/MCP stdout (JSON protocols) stays clean.
// ensureProxyUpMu serializes concurrent callers; swapping the global
// os.Stdout (the old approach) raced with any goroutine writing protocol
// output. Quiet logger flags are atomic; session-boot commands also route
// human-readable logs to stderr via util.SetLogStderr.
// The mutex is held across StartProxy on purpose: concurrent callers must
// not double-start the daemon or interleave WithQuiet save/restore.
// StartProxy must never call EnsureProxyUp (directly or transitively) or
// this deadlocks; the daemon it spawns is a separate process and the
// cross-process start lock inside StartProxy is a different lock.
var ensureProxyUpMu sync.Mutex

func EnsureProxyUp() error {
	if !util.ProxyRoutingEnabled() {
		return nil
	}
	ensureProxyUpMu.Lock()
	defer ensureProxyUpMu.Unlock()
	var startErr error
	util.WithQuiet(func() { startErr = StartProxy() })
	return startErr
}

// RunProxyForeground lets an OS service manager own the real Headroom process.
// Runtime state supplies URLs when no interactive shell environment exists.
func RunProxyForeground() error {
	if !util.ProxyRoutingEnabled() {
		return nil
	}
	if err := validateProxyUpstreams(); err != nil {
		return fmt.Errorf("headroom proxy upstream configuration: %w", err)
	}
	bin := ResolveHeadroomBin()
	if bin == "" {
		return fmt.Errorf("headroom binary not found — install headroom first (run `tokless`)")
	}
	port := proxyPortFromRuntime()
	args := proxyArgsFromRuntime(port)
	if _, ok := util.ReadProxyRuntime(); !ok {
		if err := persistProxyRuntime(port); err != nil {
			return fmt.Errorf("headroom proxy runtime record: %w", err)
		}
	}
	if err := runHeadroomForeground(bin, args); err != nil {
		return errors.Join(err, clearProxyRuntime())
	}
	return nil
}

func proxyLiveZ(timeout time.Duration) bool {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(ProxyURL() + "/livez")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var live struct {
		Service string `json:"service"`
	}
	return json.NewDecoder(resp.Body).Decode(&live) == nil && live.Service == "headroom-proxy"
}

// proxyServingPID returns the PID of the headroom proxy currently
// serving our port, as reported by its own /health endpoint.
func proxyServingPID(timeout time.Duration) (int, bool) {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(ProxyURL() + "/health")
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	var health struct {
		Config struct {
			PID int `json:"pid"`
		} `json:"config"`
	}
	if json.NewDecoder(resp.Body).Decode(&health) != nil || health.Config.PID <= 0 {
		return 0, false
	}
	return health.Config.PID, true
}

// readProcessEnv returns the environment of a live process read
// from /proc.
func readProcessEnv(pid int) map[string]string {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
	if err != nil {
		return nil
	}
	env := map[string]string{}
	for _, entry := range strings.Split(string(data), "\x00") {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	return env
}

// adoptCompatibleProxy re-records ownership of an already-running
// headroom proxy that tokless can prove it spawned.
func adoptCompatibleProxy(port int) bool {
	pid, ok := proxyServingPIDProbe(proxyProbeTimeout)
	if !ok {
		return false
	}
	identity, err := proxyIdentity(pid)
	if err != nil {
		return false
	}
	bin, want := ResolveHeadroomBin(), proxyArgs(port)
	if !identity.matches(bin, want) && !identity.matches(bin, withoutCloudCodeFlag(want)) {
		return false
	}
	allowed := headroomAllowedBaseURLs()
	if runtime.GOOS == "linux" {
		env := proxyProcessEnv(pid)
		if env == nil || env["HEADROOM_ALLOWED_BASE_URLS"] != allowed {
			return false
		}
	} else {
		allowed = recordedProxyAllowedBaseURLs(pid)
	}
	pidFile, _ := proxyFiles()
	if err := proxyWrite(pidFile, proxyOwnership{
		PID:             pid,
		Executable:      identity.Executable,
		Args:            identity.Args,
		Start:           identity.Start,
		AllowedBaseURLs: allowed,
	}); err != nil {
		return false
	}
	util.L.Sub("headroom proxy already running on " + ProxyURL() + " (adopted pid " + strconv.Itoa(pid) + ")")
	return true
}

func proxyFiles() (pidFile, logFile string) {
	root := util.HeadroomPathsResolved().Root
	return filepath.Join(root, "proxy.pid"), filepath.Join(root, "proxy.log")
}

func recordedProxyAllowedBaseURLs(pid int) string {
	pidFile, _ := proxyFiles()
	if raw, ok := util.ReadFileSafe(pidFile); ok {
		var record proxyOwnership
		if json.Unmarshal([]byte(raw), &record) == nil && record.AllowedBaseURLs != "" && record.PID == pid {
			return record.AllowedBaseURLs
		}
	}
	if raw, ok := util.ReadFileSafe(proxySupervisedFile()); ok {
		var state proxySupervisedState
		if json.Unmarshal([]byte(raw), &state) == nil && state.AllowedBaseURLs != "" {
			return state.AllowedBaseURLs
		}
	}
	return ""
}

func proxySupervisedFile() string {
	return filepath.Join(util.HeadroomPathsResolved().Root, "proxy.supervised.json")
}

func writeProxySupervisedState(pid int, bin string, args, managerArgs []string, start string) error {
	data, err := json.Marshal(proxySupervisedState{
		PID:             pid,
		Executable:      bin,
		Args:            args,
		Start:           start,
		AllowedBaseURLs: headroomAllowedBaseURLs(),
		ManagerArgs:     managerArgs,
	})
	if err != nil {
		return err
	}
	return util.WriteFileAtomic(proxySupervisedFile(), string(data), 0o600)
}

func clearProxySupervisedState() error {
	err := os.Remove(proxySupervisedFile())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func clearProxyState(pidFile string) error {
	return clearProxyStateWithRuntime(pidFile, true)
}

func clearProxyStateWithRuntime(pidFile string, clearRuntime bool) error {
	var errs []error
	if pidFile != "" {
		if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	if err := clearProxySupervisedState(); err != nil {
		errs = append(errs, err)
	}
	if clearRuntime {
		if err := clearProxyRuntime(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func proxyFileMatches(path, expected string, expectedExists bool) bool {
	raw, exists := util.ReadFileSafe(path)
	return exists == expectedExists && (!exists || raw == expected)
}

func clearProxyStateWithRuntimeIfUnchanged(pidFile, pidRaw string, pidExists bool, supervisedRaw string, supervisedExists bool, clearRuntime bool) error {
	if pidFile != "" && !proxyFileMatches(pidFile, pidRaw, pidExists) {
		return fmt.Errorf("proxy ownership record changed during cleanup — refusing to remove replacement record")
	}
	if !proxyFileMatches(proxySupervisedFile(), supervisedRaw, supervisedExists) {
		return fmt.Errorf("supervised proxy record changed during cleanup — refusing to remove replacement record")
	}
	var errs []error
	if pidExists {
		if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	if supervisedExists {
		if err := os.Remove(proxySupervisedFile()); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	if clearRuntime {
		if err := clearProxyRuntime(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func proxySupervisedArgsMatch(port int) bool {
	raw, ok := util.ReadFileSafe(proxySupervisedFile())
	if !ok {
		return false
	}
	var state proxySupervisedState
	if json.Unmarshal([]byte(raw), &state) != nil || state.PID <= 0 || state.Executable == "" || state.Start == "" {
		return false
	}
	identity, err := proxyIdentity(state.PID)
	checkArgs := state.Args
	if len(state.ManagerArgs) > 0 {
		checkArgs = state.ManagerArgs
	}
	return err == nil && identity.Start == state.Start && identity.matches(state.Executable, checkArgs) && equalStrings(state.Args, proxyArgsFromRuntime(port))
}

// proxyStartLock returns the cross-process start-lock path. Multiple opencode
// MCP workers may call StartProxy concurrently (separate OS processes); this
// lock makes exactly one of them own the spawn+readiness critical section.
func proxyStartLock() string {
	root := util.HeadroomPathsResolved().Root
	return filepath.Join(root, "proxy.start.lock")
}

func proxyLifecycleLock() string {
	return filepath.Join(util.ToklessDataDir(), "proxy.lifecycle.lock")
}

// acquireProxyStartLock takes the start lock, waiting (bounded) for a
// concurrent caller to finish, and stealing the lock when it looks stale
// (crashed holder). It returns a release func for the caller.
func acquireProxyStartLock(now func() time.Time) (func(), error) {
	return acquireProxyLock(proxyStartLock(), now)
}

// AcquireProxyLifecycleLock serializes proxy lifecycle commands.
func AcquireProxyLifecycleLock() (func(), error) {
	return acquireProxyLock(proxyLifecycleLock(), proxyNow)
}

func configLifecycleLock() string {
	return filepath.Join(util.ToklessDataDir(), "config.lifecycle.lock")
}

// AcquireConfigLifecycleLock serializes config-mutating commands (init,
// update, disable) against each other, using the same bounded lock
// pattern as the proxy lifecycle lock but a separate lock file, so a
// config command holding it can still run proxy sub-operations that
// take the proxy lock.
func AcquireConfigLifecycleLock() (func(), error) {
	return acquireProxyLock(configLifecycleLock(), proxyNow)
}

func acquireProxyLock(path string, now func() time.Time) (func(), error) {
	if err := util.EnsureDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	deadline := now().Add(proxyStartLockWait)
	token := fmt.Sprintf("%d-%d", os.Getpid(), now().UnixNano())
	for {
		f, err := util.CreateLockFile(path)
		if err == nil {
			if _, writeErr := f.Write([]byte(token)); writeErr != nil {
				_ = f.Close()
				_ = os.Remove(path)
				return nil, writeErr
			}
			if closeErr := f.Close(); closeErr != nil {
				_ = os.Remove(path)
				return nil, closeErr
			}
			return func() {
				if content, readErr := util.ReadFileRetry(path); readErr == nil && string(content) == token {
					_ = util.RemoveLockFile(path)
				}
			}, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		if st, serr := os.Stat(path); serr == nil && (now().Sub(st.ModTime()) > proxyStartLockStale || lockHolderGone(path)) {
			stale := fmt.Sprintf("%s.stale.%d", path, now().UnixNano())
			if os.Rename(path, stale) == nil {
				_ = util.RemoveLockFile(stale)
				continue
			}
		}
		if !now().Before(deadline) {
			return nil, fmt.Errorf("timed out waiting for another proxy start to finish")
		}
		proxySleep(proxyPollInterval)
	}
}

// lockHolderGone reports whether the lock token's process has exited.
func lockHolderGone(path string) bool {
	raw, err := util.ReadFileRetry(path)
	if err != nil {
		return false
	}
	pidText, _, ok := strings.Cut(string(raw), "-")
	if !ok {
		return false
	}
	pid, err := strconv.Atoi(pidText)
	return err == nil && pid > 0 && proxyGone(&os.Process{Pid: pid})
}

// proxyArgsMatchRecorded reports whether the persisted ownership record (when
// present) lists the argv tokless would launch today.
func proxyArgsMatchRecorded(port int) bool {
	pidFile, _ := proxyFiles()
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		return false
	}
	var record proxyOwnership
	if err := json.Unmarshal([]byte(raw), &record); err != nil || record.PID <= 0 || record.Executable == "" || record.Start == "" || len(record.Args) == 0 {
		return false
	}
	identity, err := proxyIdentity(record.PID)
	if err != nil || !identity.matchesRecord(record) {
		return false
	}
	want := proxyArgsFromRuntime(port)
	return argsHaveSuffix(record.Args, want)
}

// withoutCloudCodeFlag strips the trailing --cloudcode-api-url pair.
func withoutCloudCodeFlag(args []string) []string { return args[:len(args)-2] }

// argsHaveSuffix reports whether have ends with want; records may carry a launcher prefix.
func argsHaveSuffix(have, want []string) bool {
	if equalStrings(have, want) {
		return true
	}
	return len(have) > len(want) && equalStrings(have[len(have)-len(want):], want)
}

// proxyCloudCodeDefaultPending reports a live proxy started before tokless pinned Cloud Code.
func proxyCloudCodeDefaultPending(port int) bool {
	legacy := withoutCloudCodeFlag(proxyArgsFromRuntime(port))
	pidFile, _ := proxyFiles()
	if raw, ok := util.ReadFileSafe(pidFile); ok {
		var record proxyOwnership
		if json.Unmarshal([]byte(raw), &record) == nil && record.PID > 0 && record.Executable != "" && record.Start != "" && argsHaveSuffix(record.Args, legacy) {
			if identity, err := proxyIdentity(record.PID); err == nil && identity.matchesRecord(record) {
				return true
			}
		}
	}
	raw, ok := util.ReadFileSafe(proxySupervisedFile())
	if !ok {
		return false
	}
	var state proxySupervisedState
	if json.Unmarshal([]byte(raw), &state) != nil || state.PID <= 0 || state.Executable == "" || state.Start == "" || !argsHaveSuffix(state.Args, legacy) {
		return false
	}
	checkArgs := state.Args
	if len(state.ManagerArgs) > 0 {
		checkArgs = state.ManagerArgs
	}
	identity, err := proxyIdentity(state.PID)
	return err == nil && identity.Start == state.Start && identity.matches(state.Executable, checkArgs)
}

func proxyAllowedBaseURLsMatchRecorded() bool {
	pidFile, _ := proxyFiles()
	currentAllowed, err := headroomAllowedBaseURLsChecked()
	if err != nil {
		return false
	}
	if raw, ok := util.ReadFileSafe(pidFile); ok {
		var record proxyOwnership
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return false
		}
		if record.AllowedBaseURLs == "" || record.AllowedBaseURLs != currentAllowed {
			return false
		}
	}
	if raw, ok := util.ReadFileSafe(proxySupervisedFile()); ok {
		var state proxySupervisedState
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			return false
		}
		if state.AllowedBaseURLs == "" || state.AllowedBaseURLs != currentAllowed {
			return false
		}
	}
	return true
}

// proxyHealthy reports a live proxy worth keeping: the supervisor's child when
// supervised, else an owned daemon that StartProxy would leave running.
func proxyHealthy(supervised bool) bool {
	port := proxyPortFromRuntime()
	if !ProxyRunning() {
		return false
	}
	if supervised {
		return proxySupervisedArgsMatch(port)
	}
	return (proxyArgsMatchRecorded(port) || proxySupervisedArgsMatch(port)) && proxyAllowedBaseURLsMatchRecorded()
}

func proxyOwnedProcessLive() bool {
	pidFile, _ := proxyFiles()
	if raw, ok := util.ReadFileSafe(pidFile); ok {
		var record proxyOwnership
		if json.Unmarshal([]byte(raw), &record) == nil && record.PID > 0 && record.Executable != "" && len(record.Args) > 0 && record.Start != "" {
			identity, err := proxyIdentity(record.PID)
			if err == nil && identity.matchesRecord(record) {
				return true
			}
		}
	}
	raw, ok := util.ReadFileSafe(proxySupervisedFile())
	if !ok {
		return false
	}
	var state proxySupervisedState
	if json.Unmarshal([]byte(raw), &state) != nil || state.PID <= 0 || state.Executable == "" || len(state.Args) == 0 || state.Start == "" {
		return false
	}
	checkArgs := state.Args
	if len(state.ManagerArgs) > 0 {
		checkArgs = state.ManagerArgs
	}
	identity, err := proxyIdentity(state.PID)
	return err == nil && identity.Start == state.Start && identity.matches(state.Executable, checkArgs)
}

// validateProxyUpstreams rejects configured upstream URLs the daemon would
// only fail on opaquely at request time (bad scheme, credentials, query).
func validateProxyUpstreams() error {
	anthropic, openai := ProxyUpstreamURLs()
	gemini, cloudcode := ProxyUpstreamGeminiURLs()
	for name, raw := range map[string]string{
		"anthropic": anthropic, "openai": openai, "gemini": gemini, "cloudcode": cloudcode,
	} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("invalid %s upstream URL %q: want http(s) URL without credentials, query, or fragment", name, raw)
		}
	}
	return nil
}

func StartProxy() error {
	if err := validateProxyUpstreams(); err != nil {
		return fmt.Errorf("headroom proxy upstream configuration: %w", err)
	}
	if _, err := headroomAllowedBaseURLsChecked(); err != nil {
		return fmt.Errorf("headroom proxy allowlist configuration: %w", err)
	}
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return fmt.Errorf("headroom proxy start: %w", err)
	}
	defer release()
	byokNeeded := BYOKRoutesConfigured()
	byokStarted := false
	proxyStarted := false
	if byokNeeded {
		byokStarted = !byokGatewayLive()
		if err := StartBYOKGateway(); err != nil {
			return fmt.Errorf("BYOK gateway start: %w", err)
		}
	}
	defer func() {
		if byokStarted && !proxyStarted {
			_ = StopBYOKGateway()
		}
	}()
	cleanupLegacyRouteState()
	port := ProxyPort()
	staleCloudCode := proxyCloudCodeDefaultPending(port)
	if staleCloudCode {
		util.L.Sub("headroom proxy needs the Cloud Code upstream — restarting proxy")
	}
	// Stop a supervised proxy through its supervisor, which would otherwise
	// respawn it and race the replacement for the port.
	staleAllowlist := (proxyArgsMatchRecorded(port) || proxySupervisedArgsMatch(port)) && !proxyAllowedBaseURLsMatchRecorded()
	if staleAllowlist {
		util.L.Sub("headroom proxy allowlist updated — restarting proxy")
	}
	if applyCloudCodePatch() || staleCloudCode || staleAllowlist {
		if err := stopProxySupervisorForPatch(); err != nil {
			return errors.Join(fmt.Errorf("stop proxy supervisor for restart: %w", err), clearProxyStopRequest())
		}
		// The supervisor may already have stopped the proxy; its record still
		// holds the old allowlist and must go too.
		if staleAllowlist || proxyOwnedProcessLive() || ProxyRunning() {
			if err := stopHeadroomDaemonForHandoff(); err != nil {
				return errors.Join(fmt.Errorf("restart proxy: %w", err), clearProxyStopRequest())
			}
		}
	}
	args := proxyArgs(port)
	pidFile, _ := proxyFiles()
	stopRequested, err := proxyStopRequested()
	if err != nil {
		return fmt.Errorf("headroom proxy stop state: %w", err)
	}
	if stopRequested {
		if proxyOwnedProcessLive() {
			return fmt.Errorf("headroom proxy stop is in progress")
		}
		if err := clearProxyStopRequest(); err != nil {
			return fmt.Errorf("headroom proxy stale stop state: %w", err)
		}
	}
	running := ProxyRunning()
	owned := proxyOwnedProcessLive()
	if running || owned {
		argsMatch := proxyArgsMatchRecorded(port) || proxySupervisedArgsMatch(port)
		if argsMatch && proxyAllowedBaseURLsMatchRecorded() {
			if err := persistProxyRuntime(port); err != nil {
				return fmt.Errorf("headroom proxy runtime record: %w", err)
			}
			util.L.Sub("headroom proxy already running on " + ProxyURL())
			proxyStarted = true
			byokStarted = false
			return nil
		}
		stopDaemon := stopHeadroomDaemon
		if !owned {
			if !adoptCompatibleProxy(port) {
				return fmt.Errorf("headroom proxy is running without tokless ownership — refusing to replace")
			}
			if !proxyCloudCodeDefaultPending(port) {
				if err := persistProxyRuntime(port); err != nil {
					return fmt.Errorf("headroom proxy runtime record: %w", err)
				}
				proxyStarted = true
				byokStarted = false
				return nil
			}
			util.L.Sub("headroom proxy needs the Cloud Code upstream — restarting proxy")
			stopDaemon = stopHeadroomDaemonForHandoff
		} else if !argsMatch {
			return fmt.Errorf("headroom proxy is running with stale arguments — refusing to replace")
		} else {
			util.L.Sub("headroom proxy allowlist updated — restarting proxy")
		}
		if err := stopDaemon(); err != nil {
			return fmt.Errorf("stopping stale headroom proxy: %w", err)
		}
		cleanupLegacyRouteState()
	}
	bin := ResolveHeadroomBin()
	if bin == "" {
		return fmt.Errorf("headroom binary not found — install headroom first (run `tokless`)")
	}
	if !processIdentitySupported() {
		return fmt.Errorf("headroom proxy lifecycle is unsupported on this platform: trustworthy process identity is unavailable")
	}
	_, logFile := proxyFiles()
	if err := util.EnsureDir(filepath.Dir(logFile)); err != nil {
		return err
	}
	log, err := openDaemonLog(logFile)
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, args...)
	util.HideWindow(cmd) // daemon, output to log file
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Env = proxyDaemonEnv()
	if err := proxySpawn(cmd); err != nil {
		_ = log.Close()
		return fmt.Errorf("headroom proxy failed to start: %w", err)
	}
	_ = log.Close()
	if cmd.Process == nil {
		return fmt.Errorf("headroom proxy started without a process")
	}
	pid := cmd.Process.Pid
	identity, err := verifyIdentityWithRetry(pid, bin, args)
	if err != nil {
		cause := fmt.Errorf("headroom proxy startup identity unavailable; refusing to signal pid %d: %w", pid, err)
		if identity.Executable == "" {
			if line := lastLogLine(logFile); line != "" {
				cause = fmt.Errorf("%w: %s", cause, line)
			}
			return cleanupUnverifiedChild(cmd.Process, cause)
		}
		return cause
	}
	if err := proxyWrite(pidFile, proxyOwnership{
		PID:             pid,
		Executable:      identity.Executable,
		Args:            identity.Args,
		Start:           identity.Start,
		AllowedBaseURLs: headroomAllowedBaseURLs(),
	}); err != nil {
		return rollbackProxyWithIdentity(cmd.Process, pidFile, &identity, fmt.Errorf("headroom proxy ownership record: %w", err))
	}
	pidRaw, pidExists := util.ReadFileSafe(pidFile)
	util.L.Sub("headroom proxy on " + ProxyURL() + " (semantic cache off; log: " + logFile + ")")
	deadline := proxyNow().Add(headroomProxyReadyTimeout)
	for proxyNow().Before(deadline) {
		if err := startupExitError(cmd.Process, "headroom proxy", pidFile, pidRaw, pidExists, logFile); err != nil {
			return err
		}
		current, identityErr := proxyIdentity(pid)
		if proxyLiveZProbe(proxyProbeTimeout) && identityErr == nil && current.Start == identity.Start && current.matches(bin, args) {
			if !current.equal(identity) {
				if err := proxyWrite(pidFile, proxyOwnership{
					PID:             pid,
					Executable:      current.Executable,
					Args:            current.Args,
					Start:           current.Start,
					AllowedBaseURLs: headroomAllowedBaseURLs(),
				}); err != nil {
					return rollbackProxyWithIdentity(cmd.Process, pidFile, &current, fmt.Errorf("headroom proxy ownership record: %w", err))
				}
			}
			if err := persistProxyRuntime(port); err != nil {
				return rollbackProxyWithIdentity(cmd.Process, pidFile, &identity, fmt.Errorf("headroom proxy runtime record: %w", err))
			}
			util.L.Ok("headroom proxy ready")
			byokStarted = false
			return nil
		}
		proxySleep(proxyPollInterval)
	}
	return rollbackProxyWithIdentity(cmd.Process, pidFile, &identity, fmt.Errorf("headroom proxy did not become ready within %s — see %s", headroomProxyReadyTimeout, logFile))
}

func cleanupUnverifiedChild(proc *os.Process, cause error) error {
	if err := proxyKill(proc); err != nil {
		return fmt.Errorf("%w; cleanup kill for pid %d: %v", cause, proc.Pid, err)
	}
	if err := proxyWait(proc); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("%w; cleanup wait for pid %d: %v", cause, proc.Pid, err)
	}
	return cause
}

func restoreProxyAfterAutostartRollback(wasRunning bool) error {
	if !wasRunning {
		return nil
	}
	return StartProxy()
}

// verifyIdentityWithRetry captures the spawned process identity, tolerating the
// brief window right after exec where /proc is not yet fully populated (lookup
// errors), but failing fast on a verified-but-mismatched identity.
func verifyIdentityWithRetry(pid int, bin string, args []string) (processIdentityInfo, error) {
	var lastErr error
	deadline := proxyNow().Add(proxyIdentityTimeout)
	for proxyNow().Before(deadline) {
		identity, err := proxyIdentity(pid)
		if err != nil {
			lastErr = err
			proxySleep(proxyPollInterval)
			continue
		}
		if !identity.matches(bin, args) {
			return identity, fmt.Errorf("headroom proxy identity could not be verified")
		}
		return identity, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("identity never surfaced")
	}
	return processIdentityInfo{}, fmt.Errorf("headroom proxy identity could not be verified: %w", lastErr)
}

// persistProxyRuntime saves the effective daemon runtime (port + upstreams +
// selected provider) so a later `tokless proxy` invocation reproduces the same
// setup without requiring the original env vars.
func persistProxyRuntime(port int) error {
	anthropic, openai := realUpstreamURLs()
	gemini, cloudcode := ProxyUpstreamGeminiURLs()
	p := util.ProxyRuntime{
		Port:         port,
		AnthropicURL: anthropic,
		OpenAIURL:    openai,
		GeminiURL:    gemini,
		CloudCodeURL: cloudcode,
	}
	if v, set := os.LookupEnv(providerEnvVar()); set {
		p.Provider = strings.TrimSpace(v)
	} else if st, ok := util.ReadProxyRuntime(); ok {
		p.Provider = st.Provider
	}
	return util.SaveHeadroomProxyRuntime(p)
}

// providerEnvVar is the module-literal for the BYOK provider selector, kept
// string-stable here so headroom's proxy never depends on the agents package.
func providerEnvVar() string { return "TOKLESS_PROXY_PROVIDER" }

// stopHeadroomDaemon stops the Headroom process.
func stopHeadroomDaemon() error {
	return stopHeadroomDaemonWithRuntime(true)
}

func stopHeadroomDaemonForHandoff() error {
	return stopHeadroomDaemonWithRuntime(false)
}

// StopProxyPreservingAutostart stops the daemon while retaining a managed
// supervisor configuration for rollback to its prior inactive state.
func StopProxyPreservingAutostart() error {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return fmt.Errorf("headroom proxy rollback stop: %w", err)
	}
	defer release()
	return stopHeadroomDaemonForHandoff()
}

func stopHeadroomDaemonWithRuntime(clearRuntime bool) error {
	pidFile, _ := proxyFiles()
	supervisedRaw, supervisedExists := util.ReadFileSafe(proxySupervisedFile())
	raw, ok := util.ReadFileSafe(pidFile)
	if !ok {
		if err := stopSupervisedDaemonWithRuntime(clearRuntime); err != nil {
			return err
		}
		if proxyLiveZProbe(proxyProbeTimeout) {
			return fmt.Errorf("headroom proxy is running without tokless ownership — refusing to stop")
		}
		return nil
	}
	var record proxyOwnership
	if err := json.Unmarshal([]byte(raw), &record); err != nil || record.PID <= 0 || record.Executable == "" || len(record.Args) == 0 || record.Start == "" {
		return fmt.Errorf("invalid proxy ownership record %s — refusing to stop", pidFile)
	}
	identity, err := proxyIdentity(record.PID)
	if err != nil {
		if proxySupervisedArgsMatch(proxyPortFromRuntime()) {
			if !proxyFileMatches(pidFile, raw, true) || !proxyFileMatches(proxySupervisedFile(), supervisedRaw, supervisedExists) {
				return fmt.Errorf("proxy ownership record changed during stale cleanup — refusing to remove replacement record")
			}
			if err := stopSupervisedDaemonWithRuntime(false); err != nil {
				return err
			}
			current, currentOK := util.ReadFileSafe(pidFile)
			if !currentOK || current != raw {
				return fmt.Errorf("proxy ownership record changed during stale cleanup — refusing to remove replacement record")
			}
			if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove stale proxy ownership record %s: %w", pidFile, err)
			}
			if clearRuntime {
				return clearProxyRuntime()
			}
			return nil
		}
		if proxyGone(&os.Process{Pid: record.PID}) {
			if proxyLiveZProbe(proxyProbeTimeout) {
				return fmt.Errorf("headroom proxy pid %d is gone but a healthy listener remains — refusing to remove ownership record", record.PID)
			}
			util.L.Sub("headroom proxy already stopped — removing stale ownership record")
			if err := clearProxyStateWithRuntimeIfUnchanged(pidFile, raw, true, supervisedRaw, supervisedExists, clearRuntime); err != nil {
				return fmt.Errorf("headroom proxy already stopped but state could not be cleared: %w", err)
			}
			return nil
		}
		return fmt.Errorf("proxy pid %d identity could not be verified — refusing to stop", record.PID)
	}
	if !identity.matchesRecordShape(record) {
		if proxySupervisedArgsMatch(proxyPortFromRuntime()) {
			if !proxyFileMatches(pidFile, raw, true) || !proxyFileMatches(proxySupervisedFile(), supervisedRaw, supervisedExists) {
				return fmt.Errorf("proxy ownership record changed during stale cleanup — refusing to remove replacement record")
			}
			if err := stopSupervisedDaemonWithRuntime(false); err != nil {
				return err
			}
			current, currentOK := util.ReadFileSafe(pidFile)
			if !currentOK || current != raw {
				return fmt.Errorf("proxy ownership record changed during stale cleanup — refusing to remove replacement record")
			}
			if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove stale proxy ownership record %s: %w", pidFile, err)
			}
			if clearRuntime {
				return clearProxyRuntime()
			}
			return nil
		}
		return fmt.Errorf("proxy pid %d identity could not be verified — refusing to stop", record.PID)
	}
	proc, err := proxyFindProcess(record.PID)
	if err != nil {
		return fmt.Errorf("failed to find headroom proxy pid %d: %w", record.PID, err)
	}
	if err := proxyKill(proc); err != nil {
		return fmt.Errorf("failed to stop headroom proxy pid %d: %w", record.PID, err)
	}
	if waitErr := proxyWait(proc); waitErr != nil && !errors.Is(waitErr, os.ErrProcessDone) {
		util.L.Sub("headroom proxy wait: " + waitErr.Error())
	}
	deadline := proxyNow().Add(proxyStopTimeout)
	for proxyNow().Before(deadline) {
		if proxyGone(proc) && !proxyLiveZProbe(proxyProbeTimeout) {
			if err := clearProxyStateWithRuntimeIfUnchanged(pidFile, raw, true, supervisedRaw, supervisedExists, clearRuntime); err != nil {
				return fmt.Errorf("headroom proxy stopped but state could not be cleared: %w", err)
			}
			util.L.Ok("headroom proxy stopped")
			return nil
		}
		proxySleep(proxyPollInterval)
	}
	return fmt.Errorf("headroom proxy did not stop (pid %d)", record.PID)
}

func stopSupervisedDaemon() error {
	return stopSupervisedDaemonWithRuntime(true)
}

func stopSupervisedDaemonWithRuntime(clearRuntime bool) error {
	supervisedPath := proxySupervisedFile()
	raw, ok := util.ReadFileSafe(supervisedPath)
	if !ok {
		return nil
	}
	var state proxySupervisedState
	if err := json.Unmarshal([]byte(raw), &state); err != nil || state.PID <= 0 || state.Executable == "" || len(state.Args) == 0 || state.Start == "" {
		return fmt.Errorf("invalid supervised proxy record — refusing to stop")
	}
	identity, err := proxyIdentity(state.PID)
	if err != nil || identity.Start != state.Start || !identity.matches(state.Executable, state.Args) {
		if proxyGone(&os.Process{Pid: state.PID}) {
			if err := clearProxyStateWithRuntimeIfUnchanged("", "", false, raw, true, clearRuntime); err != nil {
				return fmt.Errorf("supervised proxy stopped but state could not be cleared: %w", err)
			}
			return nil
		}
		return fmt.Errorf("supervised proxy pid %d identity could not be verified — refusing to stop", state.PID)
	}
	proc, err := proxyFindProcess(state.PID)
	if err != nil {
		return err
	}
	if err := proxyKill(proc); err != nil {
		return fmt.Errorf("failed to stop supervised proxy pid %d: %w", state.PID, err)
	}
	if waitErr := proxyWait(proc); waitErr != nil && !errors.Is(waitErr, os.ErrProcessDone) {
		util.L.Sub("supervised headroom proxy wait: " + waitErr.Error())
	}
	deadline := proxyNow().Add(proxyStopTimeout)
	for proxyNow().Before(deadline) {
		if proxyGone(proc) && !proxyLiveZProbe(proxyProbeTimeout) {
			if err := clearProxyStateWithRuntimeIfUnchanged("", "", false, raw, true, clearRuntime); err != nil {
				return fmt.Errorf("supervised proxy stopped but state could not be cleared: %w", err)
			}
			return nil
		}
		proxySleep(proxyPollInterval)
	}
	return fmt.Errorf("supervised proxy did not stop (pid %d)", state.PID)
}

// StopProxy stops the Headroom daemon.
func StopProxy() error {
	release, err := acquireProxyStartLock(proxyNow)
	if err != nil {
		return fmt.Errorf("headroom proxy stop: %w", err)
	}
	defer release()
	defer func() { _ = StopBYOKGateway() }()
	if err := requestProxyStop(); err != nil {
		return fmt.Errorf("headroom proxy stop request: %w", err)
	}
	err = DisableProxyAutostart()
	if err != nil {
		cleanupLegacyRouteState()
		return errors.Join(err, clearProxyStopRequest())
	}
	err = stopHeadroomDaemon()
	if err == nil {
		if stopErr := clearProxyStopRequest(); stopErr != nil {
			err = stopErr
		}
	}
	if err == nil {
		if runtimeErr := clearProxyRuntime(); runtimeErr != nil {
			err = runtimeErr
		}
	}
	cleanupLegacyRouteState()
	return err
}

// clearProxyRuntime drops the persisted runtime after daemon resources are gone.
func clearProxyRuntime() error { return util.ClearHeadroomProxyRuntime() }

// cleanupLegacyRouteState removes the retired per-key route proxy state.
func cleanupLegacyRouteState() {
	root := util.HeadroomPathsResolved().Root
	pidFile := filepath.Join(root, "proxy.route.pid")
	raw, ok := util.ReadFileSafe(pidFile)
	if ok {
		if pid, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && pid > 0 && processIdentitySupported() {
			if identity, err := proxyIdentity(pid); err == nil && len(identity.Args) > 0 && identity.Args[0] == "__route-proxy-serve" {
				if proc, err := os.FindProcess(pid); err == nil {
					_ = proxyKill(proc)
				}
			}
		}
		_ = os.Remove(pidFile)
	}
	_ = os.Remove(filepath.Join(root, "proxy.routes.json"))
	_ = os.Remove(filepath.Join(root, "proxy.route.log"))
}

func (p processIdentityInfo) matches(executable string, args []string) bool {
	want, err := normalizedExecutable(executable)
	if err != nil {
		return false
	}
	if sameExecutablePath(p.Executable, want) && equalStrings(p.Args, args) {
		return true
	}
	if len(p.Args) >= 2 && p.Args[0] == "-m" && p.Args[1] == "headroom.cli" &&
		equalStrings(p.Args[2:], args) &&
		launcherInterpreterIs(want, p.Executable) {
		return true
	}
	if len(p.Args) == 0 || !equalStrings(p.Args[1:], args) {
		return false
	}
	launcher, err := normalizedExecutable(p.Args[0])
	return err == nil && launcher == want
}

func launcherInterpreterIs(launcher, interpreter string) bool {
	raw, err := os.ReadFile(launcher)
	if err != nil {
		return false
	}
	line := strings.SplitN(string(raw), "\n", 2)[0]
	if !strings.HasPrefix(line, "#!") {
		return false
	}
	fields := strings.Fields(strings.TrimPrefix(line, "#!"))
	if len(fields) == 0 {
		return false
	}
	declared, err := os.Stat(fields[0])
	if err != nil {
		return false
	}
	actual, err := os.Stat(interpreter)
	if err != nil {
		return false
	}
	return os.SameFile(declared, actual)
}

func (p processIdentityInfo) matchesRecord(r proxyOwnership) bool {
	return p.Start == r.Start && sameExecutablePath(p.Executable, r.Executable) && equalStrings(p.Args, r.Args)
}

func (p processIdentityInfo) matchesRecordShape(r proxyOwnership) bool {
	if p.matchesRecord(r) {
		return true
	}
	return p.Start == r.Start &&
		len(p.Args) >= 2 && p.Args[0] == "-m" && p.Args[1] == "headroom.cli" &&
		equalStrings(p.Args[2:], r.Args) &&
		(sameExecutablePath(p.Executable, r.Executable) || launcherInterpreterIs(r.Executable, p.Executable))
}

// sameExecutablePath reports whether two executable paths denote the same file.
// Both sides must resolve; otherwise a bogus or moved path never matches a real
// one. Symlinked temp dirs and Windows short/long names would otherwise read as
// different executables.
func sameExecutablePath(a, b string) bool {
	if a == b {
		return true
	}
	na, errA := normalizedExecutable(a)
	nb, errB := normalizedExecutable(b)
	if errA != nil || errB != nil {
		return false
	}
	if na == nb {
		return true
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(stripExtendedPrefix(na), stripExtendedPrefix(nb))
	}
	return false
}

// stripExtendedPrefix removes the Windows \\?\ extended-length prefix so the
// same file compares equal with and without it.
func stripExtendedPrefix(p string) string {
	return filepath.Clean(strings.TrimPrefix(p, `\\?\`))
}

func normalizeIdentityExecutable(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.Join(resolved, filepath.Base(abs))), nil
}
func normalizedExecutable(path string) (string, error) {
	return normalizeIdentityExecutable(path)
}
func (p processIdentityInfo) equal(other processIdentityInfo) bool {
	return p.Start == other.Start && p.Executable == other.Executable && equalStrings(p.Args, other.Args)
}
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func writeProxyOwnership(path string, record proxyOwnership) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return util.WriteFileAtomic(path, string(data), 0o600)
}

func rollbackProxy(proc *os.Process, pidFile string, cause error) error {
	return rollbackProxyWithIdentity(proc, pidFile, nil, cause)
}

func rollbackProxyWithIdentity(proc *os.Process, pidFile string, expected *processIdentityInfo, cause error) error {
	pidRaw, pidExists := util.ReadFileSafe(pidFile)
	supervisedPath := proxySupervisedFile()
	supervisedRaw, supervisedExists := util.ReadFileSafe(supervisedPath)
	if expected != nil && expected.Executable != "" {
		current, err := proxyIdentity(proc.Pid)
		if err != nil || current.Start != expected.Start {
			return cause
		}
	}
	if err := proxyKill(proc); err != nil {
		return fmt.Errorf("%w; rollback kill for pid %d: %v", cause, proc.Pid, err)
	}
	if err := proxyWait(proc); err != nil {
		return fmt.Errorf("%w; rollback wait for pid %d: %v", cause, proc.Pid, err)
	}
	if !proxyFileMatches(pidFile, pidRaw, pidExists) || !proxyFileMatches(supervisedPath, supervisedRaw, supervisedExists) {
		return fmt.Errorf("%w; proxy ownership record changed during rollback — refusing to remove replacement record", cause)
	}
	var cleanupErr error
	if pidExists {
		if err := os.Remove(pidFile); err != nil && !os.IsNotExist(err) {
			cleanupErr = fmt.Errorf("rollback record removal: %w", err)
		}
	}
	if supervisedExists {
		if err := os.Remove(supervisedPath); err != nil && !os.IsNotExist(err) {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	return errors.Join(cause, cleanupErr)
}
