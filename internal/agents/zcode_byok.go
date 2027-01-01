package agents

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/HoangP8/tokless/internal/util"
)

// zcode stores its BYOK provider config in ~/.zcode/v2/provider_config.json
// (schemaVersion 1): config.providerConfigRules.providerRules is a list of
// {providerId, providerName, config:{...}} rows. Each row's config.api is
// {type, baseUrl, headers} and config.access carries the credential.
// Provider rows are rewritten onto the headroom OpenAI front exactly like
// command-code: baseUrl points at 8787/v1 and the real upstream travels
// in x-headroom-base-url / x-headroom-original-path, mirroring opencode.

// zcodeHeadroomBaseURLHeader and zcodeHeadroomOriginalPathHdr carry the
// real upstream so headroom compresses and forwards, mirroring opencode.
const (
	zcodeHeadroomBaseURLHeader   = "x-headroom-base-url"
	zcodeHeadroomOriginalPathHdr = "x-headroom-original-path"
)

// zcodeProviderConfigPath is the v2 provider config tokless rewrites.
func zcodeProviderConfigPath() string {
	return filepath.Join(util.Home(), ".zcode", "v2", "provider_config.json")
}

// zcodeProviderProtocol maps a zcode api.type to the BYOK route protocol.
// Only transports the headroom front understands are eligible.
func zcodeProviderProtocol(apiType string) string {
	switch strings.ToLower(strings.TrimSpace(apiType)) {
	case "", "openai-completions", "openai-chat-completions", "openai_chat_completions":
		return "openai-completions"
	case "openai-responses", "openai_responses":
		return "openai-responses"
	case "anthropic-messages", "anthropic_messages":
		return "anthropic-messages"
	}
	return ""
}

func zcodeStringField(m *util.OrderedMap, key string) string {
	v, ok := m.Get(key)
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// zcodeBaseURL reads the provider's base URL, accepting baseUrl and baseURL.
func zcodeBaseURL(m *util.OrderedMap) string {
	if s := zcodeStringField(m, "baseURL"); s != "" {
		return s
	}
	return zcodeStringField(m, "baseUrl")
}

// zcodeBaseKeys are the two accepted spellings of the provider base URL. A
// row may carry both; neither spelling is ever deleted, so a twin key the
// user (or another tool) wrote survives wire and unwire.
var zcodeBaseKeys = []string{"baseUrl", "baseURL"}

// zcodeWireBase points every base key that carries the original upstream (or
// already points at the proxy) at headroomBase, leaving empty or non-string
// twins untouched. ok is false when a twin carries some other upstream: the
// row is ambiguous, so the caller skips it rather than guess which spelling
// zcode reads and destroy the other.
func zcodeWireBase(api *util.OrderedMap, original, headroomBase string) (changed, ok bool) {
	wired := false
	for _, key := range zcodeBaseKeys {
		value := zcodeStringField(api, key)
		if value == "" {
			continue
		}
		if strings.TrimRight(value, "/") != strings.TrimRight(original, "/") && !zcodeProxyBase(value) {
			return false, false
		}
		wired = true
		if value != headroomBase {
			api.Set(key, headroomBase)
			changed = true
		}
	}
	if !wired {
		api.Set("baseUrl", headroomBase)
		changed = true
	}
	return changed, true
}

// zcodeCloneAPI shallow-copies an api object for validation probes.
func zcodeCloneAPI(api *util.OrderedMap) *util.OrderedMap {
	clone := util.NewOrderedMap()
	for _, key := range api.Keys() {
		if value, ok := api.Get(key); ok {
			clone.Set(key, value)
		}
	}
	return clone
}

// zcodeRestoreBase returns every base key still pointing at the proxy to the
// stashed original. A twin the user repointed elsewhere after wiring is
// foreign and is left alone.
func zcodeRestoreBase(api *util.OrderedMap, original string) {
	for _, key := range zcodeBaseKeys {
		if value := zcodeStringField(api, key); value != "" && zcodeProxyBase(value) {
			api.Set(key, original)
		}
	}
}

// zcodeHeadroomBase reports whether base points at the headroom front.
func zcodeHeadroomBase(base string) bool {
	return sameProxyBase(base, ProxyEndpointFor("zcode"))
}

// zcodeProxyBase matches either the headroom front (current) or the
// gateway (legacy) form.
func zcodeProxyBase(base string) bool {
	return zcodeHeadroomBase(base) || isBYOKGatewayBase(base)
}

// zcodeHeadroomUpstream splits a real provider base URL into the origin
// headroom forwards to (x-headroom-base-url) and the chat-completions
// path (x-headroom-original-path). ok is false when the URL cannot be
// parsed, in which case the provider must not be pointed at headroom.
func zcodeHeadroomUpstream(baseURL string) (origin, chatPath string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", false
	}
	origin = u.Scheme + "://" + u.Host
	p := strings.TrimSuffix(u.Path, "/")
	chatPath = p + "/chat/completions"
	return origin, chatPath, true
}

// zcodeHeaders reads the provider api.headers object. ok is false when a
// headers slot exists but is not an object, or the managed header is not
// a string.
func zcodeHeaders(m *util.OrderedMap) (headers *util.OrderedMap, had bool, value string, ok bool) {
	v, exists := m.Get("headers")
	if !exists {
		return nil, false, "", true
	}
	hm, isMap := v.(*util.OrderedMap)
	if !isMap {
		return nil, false, "", false
	}
	rv, has := hm.Get(byokRouteHeaderKey)
	if !has {
		return hm, false, "", true
	}
	s, isStr := rv.(string)
	if !isStr {
		return nil, false, "", false
	}
	return hm, true, s, true
}

// zcodeProviderRule locates a providerRules entry by providerId.
type zcodeProviderRule struct {
	index int
	block *util.OrderedMap
}

func zcodeScanProviderRules(cfg *util.OrderedMap) []zcodeProviderRule {
	config, ok := mapChild(cfg, "config")
	if !ok {
		return nil
	}
	rules, ok := mapChild(config, "providerConfigRules")
	if !ok {
		return nil
	}
	list, has := rules.Get("providerRules")
	if !has {
		return nil
	}
	entries, isList := list.([]any)
	if !isList {
		return nil
	}
	var out []zcodeProviderRule
	for i, entry := range entries {
		m, ok := entry.(*util.OrderedMap)
		if !ok {
			continue
		}
		if zcodeStringField(m, "providerId") == "" {
			continue
		}
		out = append(out, zcodeProviderRule{index: i, block: m})
	}
	return out
}

func zcodeFindProviderRule(cfg *util.OrderedMap, id string) (zcodeProviderRule, bool) {
	for _, rule := range zcodeScanProviderRules(cfg) {
		if zcodeStringField(rule.block, "providerId") == id {
			return rule, true
		}
	}
	return zcodeProviderRule{}, false
}

// zcodeRuleAPI returns the provider's config.api object.
func zcodeRuleAPI(rule zcodeProviderRule) (*util.OrderedMap, bool) {
	config, ok := mapChild(rule.block, "config")
	if !ok {
		return nil, false
	}
	api, ok := mapChild(config, "api")
	if !ok {
		return nil, false
	}
	return api, true
}

// zcodeRuleCredential reads the provider credential from config.access.
func zcodeRuleCredential(rule zcodeProviderRule) string {
	config, ok := mapChild(rule.block, "config")
	if !ok {
		return ""
	}
	access, ok := mapChild(config, "access")
	if !ok {
		return ""
	}
	return zcodeStringField(access, "apiKey")
}

// zcodeLegacyProviderRules reads the pre-array form where
// providerConfigRules is a map keyed by provider id.
func zcodeLegacyProviderRules(cfg *util.OrderedMap) (*util.OrderedMap, bool) {
	config, ok := mapChild(cfg, "config")
	if !ok {
		return nil, false
	}
	rules, ok := mapChild(config, "providerConfigRules")
	if !ok {
		return nil, false
	}
	return rules, true
}

// DiscoverZcodeBYOK finds zcode providers with a real upstream that are
// not already on the proxy/gateway. Providers already rewritten are
// recovered from the stash so a re-run stays idempotent.
func DiscoverZcodeBYOK() []openCodeBYOK {
	path := zcodeProviderConfigPath()
	raw, ok := util.ReadFileSafe(path)
	if !ok || util.HasJSONCComments(raw) {
		return nil
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return nil
	}
	proxyBase := strings.TrimRight(ProxyEndpointFor("zcode"), "/")
	gatewayBase := strings.TrimRight(util.BYOKGatewayEndpoint(), "/")
	stashed := loadProxyRouteStash("zcode")
	var out []openCodeBYOK
	for _, rule := range zcodeScanProviderRules(cfg) {
		id := zcodeStringField(rule.block, "providerId")
		api, ok := zcodeRuleAPI(rule)
		if !ok {
			continue
		}
		proto := zcodeProviderProtocol(zcodeStringField(api, "type"))
		if proto == "" {
			continue
		}
		base := zcodeBaseURL(api)
		if isAbsoluteHTTP(base) && isValidBYOKUpstream(base) &&
			!sameProxyBase(base, proxyBase) && !sameProxyBase(base, gatewayBase) && !sameProxyBase(base, gatewayBase+"/v1") {
			// keep the on-disk original
		} else if s, ok := stashed[id]; ok && s.BaseURL != "" {
			base = s.BaseURL
		} else if routeID := zcodeRouteIDFor(api); routeID != "" {
			// Legacy gateway rewrite without a stash: recover the
			// real upstream tokless registered for this provider.
			if route, exists := util.ReadBYOKRoute(routeID); exists &&
				isAbsoluteHTTP(route.Upstream) && isValidBYOKUpstream(route.Upstream) {
				base = routeUpstreamToBaseURL(route.Upstream, proto)
			} else {
				base = ""
			}
		} else {
			base = ""
		}
		if base == "" {
			continue
		}
		out = append(out, openCodeBYOK{
			ID:       id,
			File:     path,
			BaseURL:  base,
			APIKey:   zcodeRuleCredential(rule),
			Protocol: proto,
		})
	}
	return out
}

// zcodeHasGatewayProvider reports whether an eligible provider already
// points at the headroom front or gateway without a verified stash.
func zcodeHasGatewayProvider(raw string) bool {
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	stashed := loadProxyRouteStash("zcode")
	for _, rule := range zcodeScanProviderRules(cfg) {
		id := zcodeStringField(rule.block, "providerId")
		api, ok := zcodeRuleAPI(rule)
		if !ok {
			continue
		}
		if zcodeProviderProtocol(zcodeStringField(api, "type")) == "" {
			continue
		}
		if !zcodeProxyBase(zcodeBaseURL(api)) {
			continue
		}
		if _, ok := stashed[id]; ok {
			continue
		}
		return true
	}
	return false
}

// zcodeRouteIDFor recovers the BYOK route id a gateway-pointing
// provider is bound to. The route id predates any providerId
// rename, so match on the route token carried in the provider's
// X-Tokless-Route header rather than on providerId.
func zcodeRouteIDFor(api *util.OrderedMap) string {
	headers, _, _, hdrOK := zcodeHeaders(api)
	if !hdrOK || headers == nil {
		return ""
	}
	value, _ := headers.Get(byokRouteHeaderKey)
	header, _ := value.(string)
	if header == "" {
		return ""
	}
	prefix, token, found := strings.Cut(header, ".")
	if !found || token == "" {
		return ""
	}
	if !strings.HasPrefix(prefix, "zcode:") {
		return ""
	}
	route, exists := util.ReadBYOKRoute(prefix)
	if !exists || route.Token != token {
		return ""
	}
	return prefix
}

// zcodeGatewayRecoverable reports whether every gateway-pointing
// provider maps to a BYOK route that still records the real
// upstream. proxy up can then re-point the provider at the headroom
// front and rebuild the stash from the route's upstream.
func zcodeGatewayRecoverable(raw string) bool {
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	stashed := loadProxyRouteStash("zcode")
	for _, rule := range zcodeScanProviderRules(cfg) {
		id := zcodeStringField(rule.block, "providerId")
		api, ok := zcodeRuleAPI(rule)
		if !ok {
			continue
		}
		if zcodeProviderProtocol(zcodeStringField(api, "type")) == "" {
			continue
		}
		if !zcodeProxyBase(zcodeBaseURL(api)) {
			continue
		}
		if _, ok := stashed[id]; ok {
			continue
		}
		routeID := zcodeRouteIDFor(api)
		if routeID == "" {
			return false
		}
		route, exists := util.ReadBYOKRoute(routeID)
		if !exists || strings.TrimSpace(route.Upstream) == "" || !isValidBYOKUpstream(route.Upstream) {
			return false
		}
	}
	return true
}

// ConfigureZcodeProxy rewrites zcode providers onto the headroom front,
// registering routes and stashing originals for removal.
func ConfigureZcodeProxy() (changed bool, file string) {
	file = zcodeProviderConfigPath()
	if err := withProxyRouteStashLock(func() error {
		changed, file = configureZcodeProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("zcode proxy lock failed: " + err.Error())
	}
	return changed, file
}

func configureZcodeProxyLocked() (changed bool, file string) {
	file = zcodeProviderConfigPath()
	if !proxyRouteStashValid("zcode") {
		return false, file
	}
	raw, ok := util.ReadFileSafe(file)
	if !ok || util.HasJSONCComments(raw) {
		return false, file
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false, file
	}
	discovered := DiscoverZcodeBYOK()
	stash := loadProxyRouteStashLocked("zcode")
	stashRaw, stashExists := util.ReadFileSafe(proxyRouteStashPath("zcode"))
	var routeChanges []byokRouteRollback
	rolledBack := false
	rollback := func() {
		if rolledBack {
			return
		}
		rolledBack = true
		for i := len(routeChanges) - 1; i >= 0; i-- {
			rollbackBYOKRouteLogged("zcode", routeChanges[i].id, routeChanges[i].previous)
		}
		restoreProxyRouteStashLogged("zcode", stashRaw, stashExists)
	}

	headroomBase := ProxyEndpointFor("zcode")
	changedAny := false
	found := map[string]bool{}
	for _, provider := range discovered {
		found[provider.ID] = true
	}
	var released []string
	for id, entry := range stash {
		if found[id] {
			continue
		}
		if _, release := zcodeReleaseEntry(cfg, id, entry); release {
			delete(stash, id)
			released = append(released, id)
			changedAny = true
		}
	}
	for _, provider := range discovered {
		rule, found := zcodeFindProviderRule(cfg, provider.ID)
		if !found {
			continue
		}
		api, ok := zcodeRuleAPI(rule)
		if !ok {
			continue
		}
		origin, chatPath, upstreamOK := zcodeHeadroomUpstream(provider.BaseURL)
		if !upstreamOK {
			util.L.Warn("zcode: skipping provider with unparseable baseUrl: " + provider.ID)
			continue
		}
		headers, hadHeader, headerValue, hdrOK := zcodeHeaders(api)
		if !hdrOK {
			rollback()
			return false, file
		}
		prior, wasStashed := stash[provider.ID]
		if !wasStashed && headers != nil {
			// Headroom-front headers tokless did not write are foreign;
			// overwriting them would lose the user's values on unwire,
			// which always drops these keys. Skip the provider instead.
			foreign := false
			if v, exists := headers.Get(zcodeHeadroomBaseURLHeader); exists && v != origin {
				foreign = true
			}
			if v, exists := headers.Get(zcodeHeadroomOriginalPathHdr); exists && v != chatPath {
				foreign = true
			}
			if foreign {
				util.L.Warn("zcode: skipping provider with foreign headroom headers: " + provider.ID)
				continue
			}
		}
		// Validate the base twins before registering a route, so an
		// ambiguous row is skipped without side effects. The probe runs on
		// a throwaway copy; zcodeWireBase itself is applied below.
		if _, ok := zcodeWireBase(zcodeCloneAPI(api), provider.BaseURL, headroomBase); !ok {
			util.L.Warn("zcode: skipping provider with conflicting baseUrl/baseURL: " + provider.ID)
			continue
		}
		upstream := normalizedHeadroomUpstream(provider.BaseURL, provider.Protocol)
		routeHeader, previous, routeOK := registerBYOKRoute("zcode", provider.ID, provider.Protocol, upstream)
		if !routeOK {
			rollback()
			return false, file
		}
		routeChanges = append(routeChanges, byokRouteRollback{id: provider.ID, previous: previous})

		if wasStashed && zcodeProxyBase(zcodeBaseURL(api)) {
			// Rewire of a wired row: the header currently in the config
			// is the one tokless wrote, not the user's original.
			// Preserve the stashed original so unwire restores it, not
			// our header. (A row pointing at a real upstream again is a
			// fresh wire; its current header is the user's.)
			hadHeader, headerValue = prior.HadHeader, prior.Header
		} else if hadHeader && (headerValue == routeHeader ||
			(previous.ID != "" && headerValue == util.BYOKRouteHeader(previous))) {
			// Legacy wire without a stash: the header present is ours,
			// so there is no user header to restore on unwire.
			hadHeader, headerValue = false, ""
		}
		if changed, _ := zcodeWireBase(api, provider.BaseURL, headroomBase); changed {
			changedAny = true
		}
		if headers == nil {
			headers = util.NewOrderedMap()
			api.Set("headers", headers)
		}
		if v, exists := headers.Get(byokRouteHeaderKey); !exists || v != routeHeader {
			headers.Set(byokRouteHeaderKey, routeHeader)
			changedAny = true
		}
		// Headroom needs the real upstream to forward the compressed
		// request, mirroring the opencode headroom front.
		if v, exists := headers.Get(zcodeHeadroomBaseURLHeader); !exists || v != origin {
			headers.Set(zcodeHeadroomBaseURLHeader, origin)
			changedAny = true
		}
		if v, exists := headers.Get(zcodeHeadroomOriginalPathHdr); !exists || v != chatPath {
			headers.Set(zcodeHeadroomOriginalPathHdr, chatPath)
			changedAny = true
		}
		stash[provider.ID] = proxyRouteStashEntry{
			File:      file,
			Provider:  provider.ID,
			BaseURL:   provider.BaseURL,
			Upstream:  upstream,
			HadHeader: hadHeader,
			Header:    headerValue,
		}
	}
	if !changedAny {
		rollback()
		return false, file
	}
	if err := saveProxyRouteStash("zcode", stash); err != nil {
		rollback()
		return false, file
	}
	if next := util.StringifyJSON(cfg); next != raw {
		if err := util.WriteFileAtomic(file, next, 0o600); err != nil {
			rollback()
			return false, file
		}
	}
	for _, id := range released {
		if err := deleteBYOKRoute("zcode", id); err != nil {
			util.L.Warn("zcode: stale route not removed: " + err.Error())
		}
	}
	return true, file
}

// RemoveZcodeProxy restores stashed originals and deletes zcode: routes
// only when the config still matches what tokless wrote.
func RemoveZcodeProxy() bool {
	removed := false
	if err := withProxyRouteStashLock(func() error {
		removed = removeZcodeProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("zcode proxy lock failed: " + err.Error())
	}
	return removed
}

func removeZcodeProxyLocked() bool {
	if !proxyRouteStashValid("zcode") {
		return false
	}
	file := zcodeProviderConfigPath()
	raw, ok := util.ReadFileSafe(file)
	if !ok || util.HasJSONCComments(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	stash := loadProxyRouteStashLocked("zcode")
	if len(stash) == 0 {
		return false
	}
	remaining := map[string]proxyRouteStashEntry{}
	var deletedRoutes []BYOKRoute
	var deletedIDs []string
	editedAny := false
	for id, entry := range stash {
		route, routeExists := util.ReadBYOKRoute("zcode:" + id)
		edited, release := zcodeReleaseEntry(cfg, id, entry)
		editedAny = editedAny || edited
		if !release {
			remaining[id] = entry
			continue
		}
		if routeExists {
			deletedRoutes = append(deletedRoutes, route)
		}
		deletedIDs = append(deletedIDs, id)
	}
	if len(deletedIDs) == 0 {
		return false
	}
	if editedAny {
		if err := util.WriteFileAtomic(file, util.StringifyJSON(cfg), 0o600); err != nil {
			return false
		}
	}
	for _, id := range deletedIDs {
		if err := deleteBYOKRoute("zcode", id); err != nil {
			_ = util.WriteFile(file, raw)
			return false
		}
	}
	if err := saveProxyRouteStash("zcode", remaining); err != nil {
		_ = util.WriteFile(file, raw)
		restoreDeletedBYOKRoutes(deletedRoutes)
		return false
	}
	return true
}

func zcodeOwnedHeaders(cfg *util.OrderedMap, id string) (api, headers *util.OrderedMap, route BYOKRoute, ok bool) {
	rule, found := zcodeFindProviderRule(cfg, id)
	if !found {
		return nil, nil, route, false
	}
	api, ok = zcodeRuleAPI(rule)
	if !ok {
		return nil, nil, route, false
	}
	route, exists := util.ReadBYOKRoute("zcode:" + id)
	headers, _, value, hdrOK := zcodeHeaders(api)
	return api, headers, route, exists && hdrOK && headers != nil && value == util.BYOKRouteHeader(route)
}

func zcodeReleaseEntry(cfg *util.OrderedMap, id string, entry proxyRouteStashEntry) (edited, release bool) {
	api, headers, route, owned := zcodeOwnedHeaders(cfg, id)
	if !owned {
		rule, found := zcodeFindProviderRule(cfg, id)
		if !found {
			return false, true
		}
		current, ok := zcodeRuleAPI(rule)
		return false, !ok || !zcodeProxyBase(zcodeBaseURL(current))
	}
	if zcodeProxyBase(zcodeBaseURL(api)) {
		zcodeRestoreBase(api, entry.BaseURL)
	}
	if entry.HadHeader && !strings.HasPrefix(entry.Header, route.ID+".") {
		headers.Set(byokRouteHeaderKey, entry.Header)
	} else {
		headers.Delete(byokRouteHeaderKey)
	}
	headers.Delete(zcodeHeadroomBaseURLHeader)
	headers.Delete(zcodeHeadroomOriginalPathHdr)
	if headers.Len() == 0 {
		api.Delete("headers")
	}
	return true, true
}

// ZcodeProxyPresent reports any leftover tokless wiring, even partial.
func ZcodeProxyPresent() bool {
	raw, ok := util.ReadFileSafe(zcodeProviderConfigPath())
	if !ok || util.HasJSONCComments(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	for id := range loadProxyRouteStash("zcode") {
		if _, _, _, owned := zcodeOwnedHeaders(cfg, id); owned {
			return true
		}
	}
	return false
}

// ZcodeProxyWired reports whether every stashed provider still points
// at the headroom front with the correct X-Tokless-Route header and
// the headroom-forward headers.
func ZcodeProxyWired() bool {
	stash := loadProxyRouteStash("zcode")
	if len(stash) == 0 {
		return false
	}
	raw, ok := util.ReadFileSafe(zcodeProviderConfigPath())
	if !ok || util.HasJSONCComments(raw) {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	for id := range stash {
		rule, found := zcodeFindProviderRule(cfg, id)
		if !found {
			return false
		}
		api, ok := zcodeRuleAPI(rule)
		if !ok {
			return false
		}
		if !zcodeHeadroomBase(zcodeBaseURL(api)) {
			return false
		}
		route, routeExists := util.ReadBYOKRoute("zcode:" + id)
		headers, _, value, hdrOK := zcodeHeaders(api)
		if !routeExists || !hdrOK || headers == nil || value != util.BYOKRouteHeader(route) {
			return false
		}
		origin, chatPath, upstreamOK := zcodeHeadroomUpstream(stash[id].BaseURL)
		if !upstreamOK {
			return false
		}
		if v, exists := headers.Get(zcodeHeadroomBaseURLHeader); !exists || v != origin {
			return false
		}
		if v, exists := headers.Get(zcodeHeadroomOriginalPathHdr); !exists || v != chatPath {
			return false
		}
	}
	return true
}
