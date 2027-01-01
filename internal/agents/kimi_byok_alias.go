package agents

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/HoangP8/tokless/internal/util"
)

// Kimi's model refresh resets a provider base_url but keeps model alias fields.
func kimiAliasWired(raw, id string) bool {
	if id == "moonshot-ai" || id == "moonshot-cn" {
		return true
	}
	p, found := kimiFindProvider(raw, id)
	return found && kimiBlockField(raw[p.start:p.end], "registry") != ""
}

var reKimiModelHeader = regexp.MustCompile(`(?m)^[ \t]*\[\s*models\s*\.\s*(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_-]+))\s*\](?:[ \t]*#.*)?$`)

var reKimiBaseURLLine = regexp.MustCompile(`(?m)^[ \t]*(?:base_url|"base_url"|'base_url')[ \t]*=[ \t]*(?:"(?:[^"\\]|\\.)*"|'[^']*')[ \t]*(?:#[^\n]*)?(?:\n|$)`)

func kimiModelAliases(raw, id string) []kimiProviderBlock {
	var out []kimiProviderBlock
	for _, m := range kimiScanTables(raw, reKimiModelHeader) {
		block := raw[m.start:m.end]
		owner := kimiBlockField(block, "provider")
		if owner == "" {
			owner = kimiBlockField(block, "provider_id")
		}
		if owner == id {
			out = append(out, m)
		}
	}
	return out
}

// Eligible: OpenAI protocol and no user base_url.
func kimiEligibleAliases(raw, id string) []kimiProviderBlock {
	var out []kimiProviderBlock
	for _, m := range kimiModelAliases(raw, id) {
		block := raw[m.start:m.end]
		if p := kimiBlockField(block, "protocol"); p != "" && p != "openai" {
			continue
		}
		if base := kimiBlockField(block, "base_url"); base != "" && !kimiProxyBase(base) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func kimiAnyAliasProxied(raw, id string) bool {
	for _, m := range kimiModelAliases(raw, id) {
		if kimiProxyBase(kimiBlockField(raw[m.start:m.end], "base_url")) {
			return true
		}
	}
	return false
}

func kimiSetAliasBase(raw, id, base string) string {
	aliases := kimiEligibleAliases(raw, id)
	for i := len(aliases) - 1; i >= 0; i-- {
		m := aliases[i]
		block := raw[m.start:m.end]
		if loc := reKimiBaseURL.FindStringSubmatchIndex(block); loc != nil {
			block = block[:loc[0]] + block[loc[2]:loc[3]] + util.TomlQuoted(base) + block[loc[1]:]
		} else {
			line := "base_url = " + util.TomlQuoted(base) + "\n"
			if nl := strings.IndexByte(block, '\n'); nl >= 0 {
				block = block[:nl+1] + line + block[nl+1:]
			} else {
				block += "\n" + line
			}
		}
		raw = raw[:m.start] + block + raw[m.end:]
	}
	return raw
}

func kimiDropAliasBase(raw, id string) string {
	aliases := kimiModelAliases(raw, id)
	for i := len(aliases) - 1; i >= 0; i-- {
		m := aliases[i]
		block := raw[m.start:m.end]
		if !kimiProxyBase(kimiBlockField(block, "base_url")) {
			continue
		}
		raw = raw[:m.start] + reKimiBaseURLLine.ReplaceAllString(block, "") + raw[m.end:]
	}
	return raw
}

func kimiRouteHeaderOwned(raw, id string) bool {
	route, ok := util.ReadBYOKRoute("kimi:" + id)
	value, has := kimiProviderHeaderValue(raw, id)
	return ok && has && value == util.BYOKRouteHeader(route)
}

func kimiEntryPresent(raw, id string) bool {
	return kimiRouteHeaderOwned(raw, id) || kimiAnyAliasProxied(raw, id)
}

func kimiReleaseEntry(raw, id string, entry proxyRouteStashEntry) (next string, release bool) {
	next = kimiDropAliasBase(raw, id)
	p, found := kimiFindProvider(next, id)
	if !found {
		return next, true
	}
	proxied := kimiProxyBase(kimiBlockField(next[p.start:p.end], "base_url"))
	if !kimiRouteHeaderOwned(next, id) {
		return next, !proxied
	}
	route, _ := util.ReadBYOKRoute("kimi:" + id)
	restoreHeader := entry.HadHeader && !strings.HasPrefix(entry.Header, route.ID+".")
	updated, ok := kimiRemoveHeader(next, id, restoreHeader, entry.Header)
	if !ok {
		updated = next
	}
	if proxied {
		if updated, ok = kimiSetBaseURL(updated, id, entry.BaseURL); !ok {
			return next, false
		}
	}
	return updated, true
}

// Type "kimi" is routable only with a /v1 base_url path.
func kimiTypeSupported(kind, base string) bool {
	if !strings.EqualFold(strings.TrimSpace(kind), "kimi") {
		return kimiProviderProtocol(kind) != ""
	}
	u, err := url.Parse(strings.TrimSpace(base))
	return err == nil && strings.TrimSuffix(u.Path, "/") == "/v1"
}

func kimiStillSupported(block string, entry proxyRouteStashEntry) bool {
	declared := kimiBlockField(block, "api_key") != "" || kimiBlockField(block, "api_key_env") != ""
	return declared && kimiTypeSupported(kimiBlockField(block, "type"), entry.BaseURL)
}

// Reports whether a provider that discovery skipped must stay wired.
func kimiKeepUndiscovered(raw, id string, entry proxyRouteStashEntry) bool {
	p, found := kimiFindProvider(raw, id)
	if !found {
		return false
	}
	block := raw[p.start:p.end]
	if !kimiStillSupported(block, entry) {
		return false
	}
	proxied := kimiProxyBase(kimiBlockField(block, "base_url"))
	if kimiAliasWired(raw, id) {
		return len(kimiEligibleAliases(raw, id)) > 0 && (proxied || kimiAnyAliasProxied(raw, id))
	}
	return proxied
}

// KimiProxyPresent reports any leftover tokless wiring, even partial.
func KimiProxyPresent() bool {
	raw, ok := util.ReadFileSafe(util.KimiPathsResolved().Config)
	if !ok {
		return false
	}
	for id := range loadProxyRouteStash("kimi") {
		if kimiEntryPresent(raw, id) {
			return true
		}
	}
	return false
}

func kimiNotWiredReason() string {
	raw, _ := util.ReadFileSafe(util.KimiPathsResolved().Config)
	if kimiHasGatewayProvider(raw) {
		return "a provider base_url already points at the proxy. Restore the provider's real base_url, then run `tokless proxy up` again"
	}
	if len(DiscoverKimiBYOK()) > 0 {
		return ""
	}
	for _, p := range kimiScanProviders(raw) {
		block := raw[p.start:p.end]
		if env := kimiBlockField(block, "api_key_env"); env != "" && kimiBlockField(block, "api_key") == "" && kimiProviderKey(block) == "" {
			return "environment variable " + env + " is not set in this shell"
		}
		if kimiAliasWired(raw, p.id) && len(kimiEligibleAliases(raw, p.id)) == 0 {
			return "provider " + p.id + " has no model that tokless can route. Add one in Kimi, then run `tokless proxy up` again"
		}
	}
	return "no supported provider. It needs an API key and an OpenAI-compatible provider, or type \"kimi\" with a /v1 base_url"
}
