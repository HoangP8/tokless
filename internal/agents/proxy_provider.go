package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

type BYOKRoute = util.BYOKRoute

type byokRouteRollback struct {
	id       string
	previous BYOKRoute
}

const proxyProviderEnv = "TOKLESS_PROXY_PROVIDER"

// ProviderModel is the model metadata a provider-block spec carries.
type ProviderModel struct {
	ID        string
	Display   string
	Context   int
	Output    int
	Reasoning bool
	ToolCall  bool
}

// ProviderSpec is one selectable proxy backend identity.
type ProviderSpec struct {
	ID     string
	Key    string
	Npm    string
	Name   string
	KeyEnv string
	Models []ProviderModel
}

func DefaultProviderSpec() ProviderSpec {
	return ProviderSpec{
		ID:   "headroom",
		Key:  "headroom",
		Npm:  "@ai-sdk/openai-compatible",
		Name: "Headroom Proxy",
		Models: []ProviderModel{
			{ID: "gpt-4o", Display: "GPT-4o", Context: 128000, Output: 16384},
			{ID: "gpt-4.1", Display: "GPT-4.1", Context: 1048576, Output: 32768},
		},
	}
}

// ProviderSpecActive returns the managed headroom proxy identity.
func ProviderSpecActive() ProviderSpec {
	return DefaultProviderSpec()
}

// proxyWireModel returns the model id tokless pins into OpenAI-compatible
// agent configs.
func proxyWireModel() string {
	if v := strings.TrimSpace(os.Getenv("TOKLESS_PROXY_MODEL")); v != "" {
		return v
	}
	return "headroom"
}

// proxyWireKey returns the API key tokless pins into agent configs that have
// no environment-key mechanism.
func proxyWireKey() string {
	if v := strings.TrimSpace(os.Getenv("TOKLESS_PROXY_KEY")); v != "" {
		return v
	}
	return "tokless"
}

type proxyRouteStashEntry struct {
	File          string `json:"file"`
	Provider      string `json:"provider"`
	BaseURL       string `json:"base_url"`
	Upstream      string `json:"upstream,omitempty"`
	BaseKey       string `json:"base_key,omitempty"`
	HadBaseKey    bool   `json:"had_base_key,omitempty"`
	HadAuth       bool   `json:"had_auth_token,omitempty"`
	MovedBase     bool   `json:"moved_base_key,omitempty"`
	HadHeader     bool   `json:"had_header,omitempty"`
	Header        string `json:"header,omitempty"`
	BaseLine      string `json:"base_line,omitempty"`
	HeaderLine    string `json:"header_line,omitempty"`
	ManagedNative bool   `json:"managed_native,omitempty"`
	Original      []byte `json:"original,omitempty"`
	Managed       []byte `json:"managed,omitempty"`
}

type proxyRouteStashFile struct {
	Providers map[string]proxyRouteStashEntry `json:"providers"`
}

func proxyRouteStashPath(agent string) string {
	return filepath.Join(util.HeadroomPathsResolved().Root, agent+".byok.stash.json")
}

func proxyRouteStashLock() string {
	return filepath.Join(util.HeadroomPathsResolved().Root, "byok.stash.lock")
}

var proxyStashLockTimeout = 30 * time.Second

var proxyStashLockAbandonedAfter = 5 * time.Minute

func tryTakeOverProxyStashLock(path, expectedContent string) bool {
	if expectedContent != "" {
		content, err := os.ReadFile(path)
		if err != nil || string(content) != expectedContent {
			return false
		}
	}
	stale := fmt.Sprintf("%s.stale.%d", path, time.Now().UnixNano())
	if os.Rename(path, stale) != nil {
		return false
	}
	if expectedContent != "" {
		content, err := os.ReadFile(stale)
		if err != nil || string(content) != expectedContent {
			if _, serr := os.Stat(path); os.IsNotExist(serr) {
				_ = os.Rename(stale, path)
			} else {
				_ = os.Remove(stale)
			}
			return false
		}
	}
	_ = os.Remove(stale)
	return true
}

// withProxyRouteStashLock runs fn with an exclusive advisory lock held for the
// duration of the call.
func withProxyRouteStashLock(fn func() error) error {
	if err := util.EnsureDir(util.HeadroomPathsResolved().Root); err != nil {
		return err
	}
	path := proxyRouteStashLock()
	token := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	started := time.Now()
	timedOut := func() (error, bool) {
		if proxyStashLockTimeout > 0 && time.Since(started) >= proxyStashLockTimeout {
			return fmt.Errorf("timed out after %s waiting for proxy route stash lock %s (held by another process; if no tokless process is running, remove the lock file)", proxyStashLockTimeout, path), true
		}
		return nil, false
	}
	for {
		f, err := util.CreateLockFile(path)
		if err == nil {
			if _, writeErr := f.Write([]byte(token)); writeErr != nil {
				_ = f.Close()
				_ = os.Remove(path)
				return writeErr
			}
			if closeErr := f.Close(); closeErr != nil {
				_ = os.Remove(path)
				return closeErr
			}
			fnErr := fn()
			if content, readErr := util.ReadFileRetry(path); readErr == nil && string(content) == token {
				_ = util.RemoveLockFile(path)
			}
			return fnErr
		}
		if !os.IsExist(err) {
			return err
		}
		st, serr := os.Stat(path)
		if serr != nil {
			if err, ok := timedOut(); ok {
				return err
			}
			continue
		}
		if time.Since(st.ModTime()) > 10*time.Second {
			content, rerr := util.ReadFileRetry(path)
			parts := strings.SplitN(strings.TrimSpace(string(content)), "-", 2)
			pid, perr := strconv.Atoi(parts[0])
			if rerr == nil && perr == nil && pid > 0 && pid == os.Getpid() {
				if err, ok := timedOut(); ok {
					return err
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			live := false
			if rerr == nil && perr == nil && pid > 0 {
				live = proxyProcessAlive(pid)
			}
			if !live {
				stale := fmt.Sprintf("%s.stale.%d", path, time.Now().UnixNano())
				if os.Rename(path, stale) == nil {
					_ = util.RemoveLockFile(stale)
					continue
				}
			} else if proxyStashLockAbandonedAfter > 0 && time.Since(st.ModTime()) > proxyStashLockAbandonedAfter {
				if rerr == nil && len(content) > 0 && tryTakeOverProxyStashLock(path, string(content)) {
					continue
				}
			}
		}
		if err, ok := timedOut(); ok {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stashTxn runs fn with exclusive access, providing the current stash for mutation.
// The entire read-modify-write is atomic under the advisory lock.
func stashTxn(agent string, fn func(map[string]proxyRouteStashEntry) error) error {
	return withProxyRouteStashLock(func() error {
		all := loadProxyRouteStashLocked(agent)
		return fn(all)
	})
}

func loadProxyRouteStashLocked(agent string) map[string]proxyRouteStashEntry {
	raw, ok := util.ReadFileSafe(proxyRouteStashPath(agent))
	if !ok {
		return map[string]proxyRouteStashEntry{}
	}
	var f proxyRouteStashFile
	if err := json.Unmarshal([]byte(raw), &f); err != nil || f.Providers == nil {
		return map[string]proxyRouteStashEntry{}
	}
	return f.Providers
}

func proxyRouteStashValid(agent string) bool {
	raw, ok := util.ReadFileSafe(proxyRouteStashPath(agent))
	if !ok {
		return true
	}
	var f proxyRouteStashFile
	return json.Unmarshal([]byte(raw), &f) == nil && f.Providers != nil
}

func restoreProxyRouteStash(agent, raw string, exists bool) error {
	path := proxyRouteStashPath(agent)
	if exists {
		return util.WriteFileMode(path, raw, 0o600)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func restoreProxyRouteStashLogged(agent, raw string, exists bool) bool {
	if err := restoreProxyRouteStash(agent, raw, exists); err != nil {
		util.L.Err(fmt.Sprintf("%s proxy stash rollback failed: %v", agent, err))
		return false
	}
	return true
}

// saveProxyRouteStash writes the stash state atomically.
func saveProxyRouteStash(agent string, providers map[string]proxyRouteStashEntry) error {
	if len(providers) == 0 {
		path := proxyRouteStashPath(agent)
		if raw, ok := util.ReadFileSafe(path); ok {
			var f proxyRouteStashFile
			if err := json.Unmarshal([]byte(raw), &f); err != nil || f.Providers == nil {
				return fmt.Errorf("refusing to replace malformed proxy stash %s", path)
			}
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(proxyRouteStashFile{Providers: providers})
	if err != nil {
		return err
	}
	path := proxyRouteStashPath(agent)
	return util.WriteFileAtomic(path, string(b), 0o600)
}

// loadProxyRouteStash is deprecated: it bypasses the lock.
func loadProxyRouteStash(agent string) map[string]proxyRouteStashEntry {
	return loadProxyRouteStashLocked(agent)
}

// routeUpstreamToBaseURL restores the trimmed /v1 suffix for OpenAI-compatible routes.
func routeUpstreamToBaseURL(upstream, api string) string {
	upstream = strings.TrimRight(strings.TrimSpace(upstream), "/")
	if upstream == "" {
		return ""
	}
	if (api == "openai-completions" || api == "openai-responses") &&
		!strings.HasSuffix(strings.ToLower(upstream), "/v1") {
		return upstream + "/v1"
	}
	return upstream
}

func normalizedHeadroomUpstream(baseURL, api string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if (api == "openai-completions" || api == "openai-responses") && strings.HasSuffix(strings.ToLower(baseURL), "/v1") {
		return baseURL[:len(baseURL)-len("/v1")]
	}
	if api == "anthropic-messages" && strings.HasSuffix(strings.ToLower(baseURL), "/v1") {
		return baseURL[:len(baseURL)-len("/v1")]
	}
	return baseURL
}

// byokGatewayBase keeps the provider's /v1, which the registered upstream drops.
func byokGatewayBase(base string) string {
	gateway := util.BYOKGatewayEndpoint()
	if sameProxyBase(base, normalizedHeadroomUpstream(base, "openai-completions")) {
		return gateway
	}
	return gateway + "/v1"
}

// isBYOKGatewayBase reports the tokless BYOK gateway, with or without /v1.
func isBYOKGatewayBase(base string) bool {
	gateway := util.BYOKGatewayEndpoint()
	return sameProxyBase(base, gateway) || sameProxyBase(base, gateway+"/v1")
}

func proxyEndpointForAPI(api string) string {
	if api == "anthropic-messages" {
		return util.HeadroomProxyURL()
	}
	if api == "openai-completions" || api == "openai-responses" {
		return util.HeadroomProxyOpenAIURL()
	}
	return ""
}

// registerBYOKRoute records native-provider routing metadata before wiring the
// provider. Credentials remain in the provider's native configuration.
func registerBYOKRoute(agent, id, api, upstream string) (string, BYOKRoute, bool) {
	protocol := util.BYOKRouteProtocol(api)
	if protocol == "" || strings.TrimSpace(upstream) == "" {
		return "", BYOKRoute{}, false
	}
	namespacedID := agent + ":" + id
	route, previous, err := util.UpsertBYOKRoute(namespacedID, protocol, upstream)
	if err != nil {
		return "", BYOKRoute{}, false
	}
	return util.BYOKRouteHeader(route), previous, true
}

// rollbackBYOKRoute restores prior state without clobbering a route recreated by another writer.
func rollbackBYOKRoute(agent, id string, previous BYOKRoute) error {
	namespacedID := agent + ":" + id
	current, exists := util.ReadBYOKRoute(namespacedID)
	if previous.ID == "" {
		if !exists {
			return nil
		}
		return util.DeleteBYOKRoute(namespacedID)
	}
	if !exists {
		return nil
	}
	if current.Token != previous.Token {
		return nil
	}
	if current.Protocol == previous.Protocol && current.Upstream == previous.Upstream {
		return nil
	}
	_, _, err := util.UpsertBYOKRoute(namespacedID, previous.Protocol, previous.Upstream)
	return err
}

func rollbackBYOKRouteLogged(agent, id string, previous BYOKRoute) bool {
	if err := rollbackBYOKRoute(agent, id, previous); err != nil {
		util.L.Err(fmt.Sprintf("%s BYOK route rollback failed: %v", agent, err))
		return false
	}
	return true
}

// deleteBYOKRoute removes a namespaced BYOK route from the registry.
func deleteBYOKRoute(agent, id string) error {
	namespacedID := agent + ":" + id
	return util.DeleteBYOKRoute(namespacedID)
}

func restoreDeletedBYOKRoutes(routes []BYOKRoute) {
	if len(routes) == 0 {
		return
	}
	if err := util.RestoreBYOKRoutes(routes); err != nil {
		util.L.Err("BYOK route restore failed: " + err.Error())
	}
}
