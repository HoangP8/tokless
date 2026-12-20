package agents

import (
	"os"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// ProxyAgentSpec is static metadata plus wire-side function references for one agent's headroom proxy integration.
type ProxyAgentSpec struct {
	ID          string
	Protocol    ProxyProtocol
	WireKind    ProxyWireKind
	Configure   func() (changed bool, file string)
	Remove      func() bool
	Wired       func() bool
	ConfigFiles func() []string
}

var proxyAgentSpecs = map[string]ProxyAgentSpec{
	"claude":      {"claude", ProxyProtocolAnthropicNative, ProxyWireManagedRoute, ConfigureClaudeProxy, RemoveClaudeProxy, ClaudeProxyWired, func() []string { return []string{util.ClaudeCodePaths().Settings} }},
	"omp":         {"omp", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureOmpProxy, RemoveOmpProxy, OmpProxyWired, func() []string { return []string{ompModelsFile()} }},
	"codex":       {"codex", ProxyProtocolOpenAICompatible, ProxyWireManagedRoute, ConfigureCodexProxy, RemoveCodexProxy, CodexProxyWired, func() []string { return []string{util.CodexPathsResolved().Config} }},
	"opencode":    {"opencode", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureOpenCodeProxy, RemoveOpenCodeProxy, OpenCodeProxyWired, openCodeConfigFiles},
	"opencode2":   {"opencode2", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureOpenCodeProxyV2, RemoveOpenCodeProxyV2, OpenCodeProxyV2Wired, openCodeV2ConfigFiles},
	"kilo":        {"kilo", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureKiloProxy, RemoveKiloProxy, KiloProxyWired, kiloConfigFiles},
	"pi":          {"pi", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigurePiProxy, RemovePiProxy, PiProxyWired, func() []string { return []string{piModelsFile()} }},
	"droid":       {"droid", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureDroidProxy, RemoveDroidProxy, DroidProxyWired, func() []string { return []string{droidSettingsFile()} }},
	"copilot":     {"copilot", ProxyProtocolOpenAICompatible, ProxyWireManagedRoute, func() (bool, string) { return ConfigureCopilotAllProxy(), "" }, RemoveCopilotProxy, CopilotProxyWired, func() []string { return []string{copilotConfigPath()} }},
	"cline":       {"cline", ProxyProtocolOpenAICompatible, ProxyWireManagedRoute, ConfigureClineProxy, RemoveClineProxy, ClineProxyWired, func() []string { return []string{clineProvidersFile()} }},
	"kimi":        {"kimi", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureKimiProxy, RemoveKimiProxy, KimiProxyWired, func() []string { return []string{util.KimiPathsResolved().Config} }},
	"zcode":       {"zcode", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureZcodeProxy, RemoveZcodeProxy, ZcodeProxyWired, func() []string { return []string{zcodeProviderConfigPath()} }},
	"dsh":         {"dsh", ProxyProtocolOpenAICompatible, ProxyWireAdditiveProvider, ConfigureDshProxy, RemoveDshProxy, DshProxyWired, func() []string { return []string{dshPatchFile()} }},
	"amp":         {"amp", ProxyProtocolOpenAICompatible, ProxyWireManual, nil, nil, nil, nil},
	"cursor":      {"cursor", ProxyProtocolNone, ProxyWireManual, nil, nil, nil, nil},
	"antigravity": {"antigravity", ProxyProtocolGeminiNative, ProxyWireManagedRoute, ConfigureAntigravityProxy, RemoveAntigravityProxy, AntigravityProxyWired, func() []string { return []string{antigravityGlobalSettingsFile()} }},
}

func proxySpecFor(id string) (ProxyAgentSpec, bool) {
	spec, ok := proxyAgentSpecs[id]
	return spec, ok
}

// ProxyAgentApplicable reports whether the agent's config file exists for tokless to extend.
func ProxyAgentApplicable(id string) bool {
	if id == "grok" {
		if _, err := os.Stat(grokConfigFile()); err == nil {
			return true
		}
		if _, err := os.Stat(grokBinFile()); err == nil {
			return true
		}
		return false
	}
	if id == "copilot" {
		return CopilotProxyPresent() || util.Which("copilot") != ""
	}
	if ProxyAgentWired(id) {
		return true
	}
	agent := core.GetAgent(id)
	return agent != nil && agent.Detect != nil && agent.Detect().Installed
}

// ProxyAgentUsesHeadroom reports whether tokless should route the agent through the shared Headroom daemon.
func ProxyAgentUsesHeadroom(id string) bool {
	switch id {
	case "grok", "cursor", "amp":
		return false
	}
	return true
}

// ConfigureProxyAgent wires id to the headroom proxy and reports whether the result matches tokless's own.
func ConfigureProxyAgent(id string) bool {
	if id == "grok" {
		return false
	}
	spec, ok := proxySpecFor(id)
	if !ok || spec.Configure == nil {
		return false
	}
	_, _ = spec.Configure()
	if id == "copilot" {
		return CopilotProxyWired()
	}
	if id == "opencode" {
		return OpenCodeProxySatisfied()
	}
	return spec.Wired != nil && spec.Wired()
}

// RemoveProxyAgent unwires id only when its proxy config still matches what tokless set.
func RemoveProxyAgent(id string) bool {
	removed, _ := RemoveProxyAgentChecked(id)
	return removed
}

func RemoveProxyAgentChecked(id string) (bool, error) {
	if id == "grok" {
		return RemoveGrokProxyChecked()
	}
	spec, ok := proxySpecFor(id)
	if !ok || spec.Remove == nil {
		return false, nil
	}
	return spec.Remove(), nil
}

// ProxyAgentWired reports whether id's proxy config exactly matches tokless's.
func ProxyAgentWired(id string) bool {
	if id == "grok" {
		return GrokProxyWired()
	}
	spec, ok := proxySpecFor(id)
	if !ok || spec.Wired == nil {
		return false
	}
	return spec.Wired()
}

// ProxyAgentPresent reports whether id has a tokless-managed proxy entry,
// including one that still points at an older runtime path.
func ProxyAgentPresent(id string) bool {
	switch {
	case id == "opencode", id == "opencode2" && openCodeV2SharesV1Config():
		return openCodeProxyPresent()
	case id == "kilo":
		return kiloTransportPluginPresent()
	case id == "omp":
		return OmpProxyPresent()
	case id == "copilot":
		return CopilotProxyPresent()
	}
	return ProxyAgentWired(id)
}

// ProxyReadiness classifies why an agent is or is not proxy-ready.
type ProxyReadiness int

const (
	ProxyReady ProxyReadiness = iota
	ProxyReadyInstallMissing
	ProxyReadyAgentUnwired
	ProxyReadyRoutingDisabled
	ProxyReadyManual        // amp/cursor: intentionally not auto-wired
	ProxyReadyByokExcluded  // grok: routes through its own launcher, not the shared daemon
	ProxyReadyNotApplicable // unknown or unsupported agent ID
)

// ProxyReadinessFor reports whether id is ready for shared proxy routing.
func ProxyReadinessFor(id string) ProxyReadiness {
	if spec, ok := proxySpecFor(id); ok && spec.WireKind == ProxyWireManual {
		return ProxyReadyManual
	}
	if id == "grok" {
		return ProxyReadyByokExcluded
	}
	if _, ok := proxySpecFor(id); !ok {
		return ProxyReadyNotApplicable
	}
	if !ProxyAgentApplicable(id) {
		return ProxyReadyNotApplicable
	}
	if util.ProxyRoutingPreferenceSet() && !util.ProxyRoutingEnabled() {
		return ProxyReadyRoutingDisabled
	}
	if !ProxyAgentUsesHeadroom(id) {
		return ProxyReadyByokExcluded
	}
	if !util.HeadroomInstalled() {
		return ProxyReadyInstallMissing
	}
	if id == "opencode" {
		if !OpenCodeProxySatisfied() {
			return ProxyReadyAgentUnwired
		}
		return ProxyReady
	}
	if !ProxyAgentWired(id) {
		return ProxyReadyAgentUnwired
	}
	return ProxyReady
}
