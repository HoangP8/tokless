package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

const clineProviderName = "tokless-headroom"
const clineProviderType = "openai-compatible"
const clineLegacyProviderName = "openai-compatible"

const clineDefaultModel = "deepseek-v4-flash"

// clineDefaultBaseURL is what Cline uses for openai-compatible without a baseUrl.
const clineDefaultBaseURL = "https://api.openai.com/v1"

func clineProxyModel() string {
	if v := strings.TrimSpace(os.Getenv("TOKLESS_PROXY_MODEL")); v != "" {
		return v
	}
	return clineDefaultModel
}

func clineProvidersFile() string {
	return filepath.Join(util.ClinePathsResolved().DataDir, "settings", "providers.json")
}
func clineProviderStateFile() string {
	return filepath.Join(util.ToklessDataDir(), "cline-provider-prev")
}

// clineDesiredProvider is the managed openai-compatible provider entry.
func clineDesiredProvider() *util.OrderedMap {
	env := util.NewOrderedMap()
	env.Set("provider", clineProviderType)
	env.Set("apiKey", proxyWireKey())
	env.Set("model", clineProxyModel())
	env.Set("baseUrl", ProxyEndpointFor("cline"))
	m := util.NewOrderedMap()
	m.Set("settings", env)
	return m
}

// clineFinalizeEntry gives a managed entry the shape Cline needs: it rejects the
// whole providers file when updatedAt is missing, and it resolves the active
// provider by settings.provider rather than by the entry name.
func clineFinalizeEntry(entry *util.OrderedMap) bool {
	settings, ok := clineSettingsOf(entry)
	if !ok {
		return false
	}
	changed := false
	if settingsValue(settings, "provider") != clineProviderName {
		settings.Set("provider", clineProviderName)
		changed = true
	}
	if _, ok := entry.Get("updatedAt"); !ok {
		entry.Set("updatedAt", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
		changed = true
	}
	return changed
}

// clineNewEntry builds the managed entry. The user's own openai-compatible
// provider is cloned and routed, so its key, model and upstream keep working.
// TOKLESS_PROXY_KEY selects Headroom's own upstream instead, so neither key goes
// to the other. ok is false when neither gives Cline a working provider.
func clineNewEntry(providers *util.OrderedMap) (entry *util.OrderedMap, ok bool, rollback func()) {
	entry, rollback = clineDesiredProvider(), func() {}
	v, exists := providers.Get(clineLegacyProviderName)
	settings, valid := clineSettingsOf(v)
	if strings.TrimSpace(os.Getenv("TOKLESS_PROXY_KEY")) != "" {
		clineFinalizeEntry(entry)
		return entry, true, rollback
	}
	if !exists {
		util.L.Err("cline: no openai-compatible provider to route through Headroom — add one in Cline or set TOKLESS_PROXY_KEY, then rerun")
		return nil, false, nil
	}
	if !valid {
		util.L.Err(clineUnroutable)
		return nil, false, nil
	}
	base, _ := settingsValue(settings, "baseUrl").(string)
	if sameProxyBase(base, ProxyEndpointFor("cline")) {
		clone, err := util.ParseJsonc(util.StringifyJSON(v))
		if err != nil {
			return nil, false, nil
		}
		entry = clone
	} else if entry, ok, rollback = clineRoutedProvider(v.(*util.OrderedMap), true); !ok {
		util.L.Err(clineUnroutable)
		return nil, false, nil
	}
	settings, _ = clineSettingsOf(entry)
	if headers, isMap := settingsValue(settings, "headers").(*util.OrderedMap); isMap && base != "" && !sameProxyBase(base, ProxyEndpointFor("cline")) &&
		normalizedHeadroomUpstream(base, "openai-completions") == strings.TrimRight(strings.TrimSpace(base), "/") {
		// Headroom appends /v1 unless told otherwise; this base has no /v1.
		headers.Set("x-headroom-original-path", "/chat/completions")
	}
	if model := strings.TrimSpace(os.Getenv("TOKLESS_PROXY_MODEL")); model != "" {
		settings.Set("model", model)
	}
	clineFinalizeEntry(entry)
	return entry, true, rollback
}

const clineUnroutable = "cline: the openai-compatible provider cannot be routed through Headroom (baseUrl needs https on port 443/8443, or a loopback address) — Cline left on its own provider"

func clineRoutedProvider(existing *util.OrderedMap, register bool) (*util.OrderedMap, bool, func()) {
	settingsValue, ok := existing.Get("settings")
	if !ok {
		return nil, false, nil
	}
	settings, ok := settingsValue.(*util.OrderedMap)
	if !ok {
		return nil, false, nil
	}
	base := clineDefaultBaseURL
	baseOK := true
	if baseValue, exists := settings.Get("baseUrl"); exists {
		base, baseOK = baseValue.(string)
	}
	if !baseOK || !isAbsoluteHTTP(base) || sameProxyBase(base, ProxyEndpointFor("cline")) {
		return nil, false, nil
	}
	cloned, err := util.ParseJsonc(util.StringifyJSON(existing))
	if err != nil {
		return nil, false, nil
	}
	routedValue, ok := cloned.Get("settings")
	if !ok {
		return nil, false, nil
	}
	routed, ok := routedValue.(*util.OrderedMap)
	if !ok {
		return nil, false, nil
	}
	headers := util.NewOrderedMap()
	if value, exists := routed.Get("headers"); exists {
		var headersOK bool
		headers, headersOK = value.(*util.OrderedMap)
		if !headersOK {
			return nil, false, nil
		}
	}
	upstream := normalizedHeadroomUpstream(base, "openai-completions")
	rollback := func() {}
	if register {
		// Headroom rejects upstreams that have no registered route.
		_, _, previous, ok := registerBYOKRoute("cline", clineProviderName, "openai-completions", upstream)
		if !ok {
			return nil, false, nil
		}
		rollback = func() { rollbackBYOKRouteLogged("cline", clineProviderName, previous) }
	}
	headers.Set(headroomBaseURLHeader, upstream)
	routed.Set("provider", clineProviderType)
	routed.Set("baseUrl", ProxyEndpointFor("cline"))
	routed.Set("headers", headers)
	return cloned, true, rollback
}

func clineProviderConfig(raw string) (*util.OrderedMap, *util.OrderedMap, error) {
	cfg, err := util.ParseJsonc(raw)
	if err != nil {
		return nil, nil, err
	}
	providers := util.NewOrderedMap()
	if v, ok := cfg.Get("providers"); ok {
		var good bool
		providers, good = v.(*util.OrderedMap)
		if !good {
			return nil, nil, os.ErrInvalid
		}
	} else {
		cfg.Set("providers", providers)
	}
	return cfg, providers, nil
}

func jsonValueEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func clineSettingsOf(v any) (*util.OrderedMap, bool) {
	m, ok := v.(*util.OrderedMap)
	if !ok {
		return nil, false
	}
	settingsAny, present := m.Get("settings")
	if !present {
		return nil, false
	}
	settings, ok := settingsAny.(*util.OrderedMap)
	return settings, ok
}

func clineDesiredValues(v any) bool {
	settings, ok := clineSettingsOf(v)
	if !ok {
		return false
	}
	if !clineManagedType(settings) {
		return false
	}
	for key, want := range map[string]any{
		"apiKey":  proxyWireKey(),
		"baseUrl": ProxyEndpointFor("cline"),
	} {
		have, present := settings.Get(key)
		if !present || !jsonValueEqual(have, want) {
			return false
		}
	}
	if model := settingsValue(settings, "model"); model != clineProxyModel() && model != clineDefaultModel {
		return false
	}
	if headers, present := settings.Get("headers"); present {
		h, ok := headers.(*util.OrderedMap)
		if !ok {
			return false
		}
		if _, exists := h.Get(headroomBaseURLHeader); exists {
			return false
		}
	}
	return true
}

func clineRoutedValues(v any) bool {
	settings, ok := clineSettingsOf(v)
	if !ok {
		return false
	}
	if !clineManagedType(settings) || settingsValue(settings, "baseUrl") != ProxyEndpointFor("cline") {
		return false
	}
	for _, key := range []string{"apiKey", "model"} {
		s, ok := settingsValue(settings, key).(string)
		if !ok || s == "" {
			return false
		}
	}
	headers, present := settings.Get("headers")
	if !present {
		return false
	}
	h, ok := headers.(*util.OrderedMap)
	if !ok {
		return false
	}
	value, exists := h.Get(headroomBaseURLHeader)
	if !exists {
		return false
	}
	upstream, ok := value.(string)
	if !ok || upstream == "" || !isAbsoluteHTTP(upstream) ||
		upstream != normalizedHeadroomUpstream(upstream, "openai-completions") {
		return false
	}
	for _, name := range []string{clineProviderName, clineLegacyProviderName} {
		if route, ok := util.ReadBYOKRoute("cline:" + name); ok && route.Upstream == upstream {
			return true
		}
	}
	return false
}

func clineManagedValues(v any) bool {
	return clineDesiredValues(v) || clineRoutedValues(v)
}

// clineManagedType accepts the current provider id and the one older versions wrote.
func clineManagedType(settings *util.OrderedMap) bool {
	v := settingsValue(settings, "provider")
	return v == clineProviderName || v == clineProviderType
}

// clineOwnsNamespacedEntry reports whether the namespaced entry is ours. The
// state file proves tokless created it, so the key and model may differ from
// the current environment or have been changed inside Cline.
func clineOwnsNamespacedEntry(v any) bool {
	if clineManagedValues(v) {
		return true
	}
	settings, ok := clineSettingsOf(v)
	return ok && util.Exists(clineProviderStateFile()) && clineManagedType(settings) &&
		settingsValue(settings, "baseUrl") == ProxyEndpointFor("cline")
}

func settingsValue(settings *util.OrderedMap, key string) any {
	v, _ := settings.Get(key)
	return v
}

// clineReservedSlot returns the managed reserved slot, preferring the
// namespaced one. A user-owned entry is never reported.
func clineReservedSlot(providers *util.OrderedMap) (string, any, bool) {
	if v, ok := providers.Get(clineProviderName); ok && clineOwnsNamespacedEntry(v) {
		return clineProviderName, v, true
	}
	if v, ok := providers.Get(clineLegacyProviderName); ok && clineManagedValues(v) {
		return clineLegacyProviderName, v, true
	}
	return "", nil, false
}

func ConfigureClineProxy() (bool, string) {
	var changed bool
	var file string
	if err := withProxyRouteStashLock(func() error {
		changed, file = configureClineProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("cline proxy lock failed: " + err.Error())
	}
	return changed, file
}

func configureClineProxyLocked() (bool, string) {
	file := clineProvidersFile()
	raw, exists := util.ReadFileSafe(file)
	if !exists && util.Exists(file) {
		return false, file
	}
	statePath := clineProviderStateFile()
	stateRaw, stateExists := util.ReadFileSafe(statePath)
	stateContent := ""
	cfg, providers, err := clineProviderConfig(raw)
	if err != nil {
		return false, file
	}
	if selected, ok := cfg.Get("lastUsedProvider"); ok {
		selectedName, isString := selected.(string)
		if !isString || (selectedName != clineProviderName && selectedName != clineLegacyProviderName) {
			return false, file
		}
	}
	slot, existing, managed := clineReservedSlot(providers)
	changed := false
	committed := false
	rollbackRoute := func() {}
	defer func() {
		if committed {
			return
		}
		rollbackRoute()
		if stateContent != "" {
			if current, ok := util.ReadFileSafe(statePath); ok && current == stateContent {
				_ = os.Remove(statePath)
			}
		}
	}()
	writeState := func(lastUsed any) bool {
		state := util.NewOrderedMap()
		state.Set("provider", nil)
		state.Set("lastUsedProvider", lastUsed)
		stateContent = util.StringifyJSON(state)
		return clineWriteFileGuarded(statePath, stateContent, stateRaw, stateExists) == nil
	}
	switch {
	case managed:
		existingMap, existingOK := existing.(*util.OrderedMap)
		if !existingOK || (slot == clineLegacyProviderName && !stateExists) || (stateExists && !clineStateCreatedEntry(stateRaw)) {
			return false, file
		}
		if slot == clineLegacyProviderName {
			if occupied, occupiedOK := providers.Get(clineProviderName); occupiedOK && !jsonValueEqual(occupied, existingMap) {
				return false, file
			}
			providers.Delete(clineLegacyProviderName)
			providers.Set(clineProviderName, existingMap)
			changed = true
		}
		if settings, ok := clineSettingsOf(existingMap); ok && settingsValue(settings, "provider") != clineProviderName &&
			(settingsValue(settings, "apiKey") == "tokless" || clineDesiredValues(existingMap)) {
			// Cline never used entries older versions wrote; build a working one.
			entry, ok, rollback := clineNewEntry(providers)
			if !ok {
				return removeClineProxyLocked(), file
			}
			rollbackRoute = rollback
			if !stateExists {
				var lastUsed any
				if _, ok := providers.Get(clineLegacyProviderName); ok {
					lastUsed = clineLegacyProviderName
				}
				if !writeState(lastUsed) {
					return false, file
				}
			}
			providers.Set(clineProviderName, entry)
			changed = true
		} else if clineFinalizeEntry(existingMap) {
			changed = true
		}
	default:
		if _, ok := providers.Get(clineProviderName); ok {
			return false, file
		}
		entry, ok, rollback := clineNewEntry(providers)
		if !ok {
			return false, file
		}
		rollbackRoute = rollback
		if lastUsed, _ := cfg.Get("lastUsedProvider"); !writeState(lastUsed) {
			return false, file
		}
		providers.Set(clineProviderName, entry)
		changed = true
	}
	if _, ok := cfg.Get("version"); !ok {
		cfg.Set("version", 1)
		changed = true
	}
	if v, ok := cfg.Get("lastUsedProvider"); !ok || v != clineProviderName {
		cfg.Set("lastUsedProvider", clineProviderName)
		changed = true
	}
	if !changed {
		return false, file
	}
	if err := clineWriteFileGuarded(file, util.StringifyJSON(cfg), raw, exists); err != nil {
		return false, file
	}
	committed = true
	if managed && slot == clineLegacyProviderName {
		if err := clineMigrateBYOKRoute(); err != nil {
			util.L.Err("cline BYOK route migration failed: " + err.Error())
		}
	}
	return true, file
}

// clineMigrateBYOKRoute moves a legacy BYOK route onto the namespaced slot.
func clineMigrateBYOKRoute() error {
	previous, exists := util.ReadBYOKRoute("cline:" + clineLegacyProviderName)
	if !exists {
		return nil
	}
	if _, _, err := util.UpsertBYOKRoute("cline:"+clineProviderName, previous.Protocol, previous.Upstream); err != nil {
		return err
	}
	return deleteBYOKRoute("cline", clineLegacyProviderName)
}

// clineStateCreatedEntry reports whether the state records an entry tokless
// created, rather than a user entry an older version rewrote in place.
func clineStateCreatedEntry(raw string) bool {
	state, err := util.ParseJsonc(raw)
	if err != nil {
		return false
	}
	original, _ := state.Get("provider")
	return original == nil
}

func clineStateOwnsCurrent(raw string, current any) bool {
	state, err := util.ParseJsonc(raw)
	if err != nil {
		return false
	}
	originalValue, exists := state.Get("provider")
	if !exists || originalValue == nil {
		return true
	}
	original, ok := originalValue.(*util.OrderedMap)
	if !ok {
		return false
	}
	routed, ok, _ := clineRoutedProvider(original, false)
	return ok && jsonValueEqual(routed, current)
}

func RemoveClineProxy() (removed bool) {
	if err := withProxyRouteStashLock(func() error {
		removed = removeClineProxyLocked()
		return nil
	}); err != nil {
		util.L.Err("cline proxy lock failed: " + err.Error())
	}
	return removed
}

func removeClineProxyLocked() bool {
	file := clineProvidersFile()
	raw, ok := util.ReadFileSafe(file)
	if !ok {
		return false
	}
	cfg, providers, err := clineProviderConfig(raw)
	if err != nil {
		return false
	}
	slot, existing, managed := clineReservedSlot(providers)
	if !managed {
		return false
	}
	if stateRaw, stateOK := util.ReadFileSafe(clineProviderStateFile()); stateOK {
		if !clineStateOwnsCurrent(stateRaw, existing) {
			return false
		}
		state, err := util.ParseJsonc(stateRaw)
		if err != nil {
			return false
		}
		if v, exists := state.Get("provider"); exists && v != nil {
			providers.Set(slot, v)
		} else {
			providers.Delete(slot)
		}
		// Keep a provider the user selected after wiring.
		if selected, _ := cfg.Get("lastUsedProvider"); selected == slot {
			if v, exists := state.Get("lastUsedProvider"); exists && v != nil {
				cfg.Set("lastUsedProvider", v)
			} else {
				cfg.Delete("lastUsedProvider")
			}
		}
	} else {
		// A routed legacy entry replaced the user's own; without state the
		// original is gone, so keep it.
		if slot == clineLegacyProviderName && !clineDesiredValues(existing) {
			return false
		}
		providers.Delete(slot)
		if selected, _ := cfg.Get("lastUsedProvider"); selected == slot {
			cfg.Delete("lastUsedProvider")
		}
	}
	var deletedRoutes []BYOKRoute
	for _, name := range []string{clineProviderName, clineLegacyProviderName} {
		if route, exists := util.ReadBYOKRoute("cline:" + name); exists {
			deletedRoutes = append(deletedRoutes, route)
			if err := deleteBYOKRoute("cline", name); err != nil {
				restoreDeletedBYOKRoutes(deletedRoutes)
				return false
			}
		}
	}
	if err := clineWriteFileGuarded(file, util.StringifyJSON(cfg), raw, true); err != nil {
		restoreDeletedBYOKRoutes(deletedRoutes)
		return false
	}
	if err := os.Remove(clineProviderStateFile()); err != nil && !os.IsNotExist(err) {
		_ = clineWriteFileGuarded(file, raw, util.StringifyJSON(cfg), true)
		restoreDeletedBYOKRoutes(deletedRoutes)
		return false
	}
	return true
}

func ClineProxyWired() bool {
	raw, ok := util.ReadFileSafe(clineProvidersFile())
	if !ok {
		return false
	}
	_, providers, err := clineProviderConfig(raw)
	if err != nil {
		return false
	}
	_, _, managed := clineReservedSlot(providers)
	return managed
}

func detectClineProxy(cap ProxyCapability) ProxyDetection {
	raw, err := readProxyConfig(clineProvidersFile())
	if err != nil {
		if os.IsNotExist(err) {
			return proxyDetection(cap.ID, "providers file absent", ProxyStateAbsent)
		}
		return proxyDetection(cap.ID, "providers unreadable", ProxyStateUnreadable)
	}
	_, providers, err := clineProviderConfig(raw)
	if err != nil {
		return proxyDetection(cap.ID, "providers unreadable", ProxyStateUnreadable)
	}
	v, ok := providers.Get(clineProviderName)
	if !ok {
		legacy, legacyOK := providers.Get(clineLegacyProviderName)
		switch {
		case legacyOK && clineManagedValues(legacy):
			return proxyDetection(cap.ID, "legacy managed provider", ProxyStateManaged)
		case legacyOK:
			return proxyDetection(cap.ID, "legacy reserved provider differs", ProxyStateUnconfigured)
		}
		return proxyDetection(cap.ID, "reserved provider absent", ProxyStateUnconfigured)
	}
	if clineOwnsNamespacedEntry(v) {
		return proxyDetection(cap.ID, "exact managed provider", ProxyStateManaged)
	}
	return proxyDetection(cap.ID, "reserved provider differs", ProxyStateConflict)
}
