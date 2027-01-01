package tools

import (
	"errors"
	"fmt"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	headroompkg "github.com/HoangP8/tokless/internal/headroom"
	"github.com/HoangP8/tokless/internal/util"
)

var setProxyRoutingEnabled = util.SetProxyRoutingEnabled
var acquireProxyLifecycleLock = headroompkg.AcquireProxyLifecycleLock

// headroomWired reports agents with an applicable config that tokless can wire.
func headroomWired(id string) bool {
	return agents.ProxyEndpointFor(id) != "" && agents.ProxyAgentApplicable(id)
}

// headroomWire configures the headroom HTTP proxy for a single agent and
// ensures the daemon is running so the wiring is immediately usable.
func headroomWire(agent string) core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		if !headroomWired(agent) {
			return true, nil
		}
		if util.ProxyRoutingPreferenceSet() && !util.ProxyRoutingEnabled() {
			return true, nil
		}
		releaseLifecycle, err := acquireProxyLifecycleLock()
		if err != nil {
			return false, fmt.Errorf("proxy lifecycle lock: %w", err)
		}
		defer releaseLifecycle()
		if util.ProxyRoutingPreferenceSet() && !util.ProxyRoutingEnabled() {
			return true, nil
		}
		if !isTest() && !util.HeadroomInstalled() {
			return false, fmt.Errorf("headroom is not installed at %s", util.HeadroomBin())
		}
		preferenceSet := util.ProxyRoutingPreferenceSet()
		preferenceEnabled := util.ProxyRoutingEnabled()
		runtimeBefore, runtimeWasSet := util.ReadProxyRuntime()
		restoreRuntime := func() error {
			if runtimeWasSet {
				return util.SaveHeadroomProxyRuntime(runtimeBefore)
			}
			return util.ClearHeadroomProxyRuntime()
		}
		wasRunning, autostartBefore := false, false
		if !isTest() {
			wasRunning = headroompkg.ProxyRunning()
			autostartBefore = headroompkg.ProxyAutostartConfigured()
			if err := headroompkg.StartProxy(); err != nil {
				return false, errors.Join(err, restoreRuntime())
			}
			if !autostartBefore {
				err := headroompkg.EnableProxyAutostart()
				if err != nil && !errors.Is(err, headroompkg.ErrProxyAutostartUnavailable) {
					if !wasRunning {
						if stopErr := headroompkg.StopProxy(); stopErr != nil {
							err = errors.Join(err, fmt.Errorf("proxy rollback: %w", stopErr))
						}
					}
					return false, errors.Join(err, restoreRuntime())
				}
			}
		}
		// StartProxy stops a supervised proxy to change its allowlist, so hand
		// the replacement back to autostart. Both are no-ops otherwise.
		refreshProxy := func() error {
			if err := headroompkg.StartProxy(); err != nil {
				return err
			}
			if err := headroompkg.EnableProxyAutostart(); err != nil && !errors.Is(err, headroompkg.ErrProxyAutostartUnavailable) {
				return err
			}
			return nil
		}
		wasWired := agents.ProxyAgentPresent(agent)
		rollback := func() error {
			var rollbackErrs []error
			if !wasWired && agents.ProxyAgentPresent(agent) && !agents.RemoveProxyAgent(agent) && agents.ProxyAgentPresent(agent) {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("%s proxy wiring rollback failed", agent))
			}
			if !isTest() {
				if !wasRunning {
					stop := headroompkg.StopProxy
					if autostartBefore {
						stop = headroompkg.StopProxyPreservingAutostart
					}
					if err := stop(); err != nil {
						rollbackErrs = append(rollbackErrs, fmt.Errorf("proxy rollback: %w", err))
					}
				} else if !autostartBefore {
					if err := headroompkg.DisableProxyAutostart(); err != nil {
						rollbackErrs = append(rollbackErrs, fmt.Errorf("autostart rollback: %w", err))
					}
					if err := headroompkg.StartProxy(); err != nil {
						rollbackErrs = append(rollbackErrs, fmt.Errorf("proxy restart rollback: %w", err))
					}
				} else if err := refreshProxy(); err != nil {
					rollbackErrs = append(rollbackErrs, fmt.Errorf("proxy restart rollback: %w", err))
				}
			}
			if !preferenceSet {
				if err := util.ClearProxyRoutingPreference(); err != nil {
					rollbackErrs = append(rollbackErrs, fmt.Errorf("proxy preference rollback: %w", err))
				}
			} else if err := util.SetProxyRoutingEnabled(preferenceEnabled); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("proxy preference rollback: %w", err))
			}
			if err := restoreRuntime(); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("proxy runtime rollback: %w", err))
			}
			return errors.Join(rollbackErrs...)
		}
		if !agents.ConfigureProxyAgent(agent) {
			if agents.ProxyNothingToWire(agent) {
				util.L.Sub(agent + ": headroom skipped (" + agents.ProxyNotWiredReason(agent) + ")")
				if err := rollback(); err != nil {
					return false, err
				}
				return true, nil
			}
			reason := agents.ProxyNotWiredReason(agent)
			if reason == "" {
				reason = "differing existing config value, or write failed"
			}
			return false, errors.Join(
				fmt.Errorf("%s proxy wiring not applied (%s)", agent, reason),
				rollback(),
			)
		}
		if !isTest() {
			// Wiring can register a new upstream, which Headroom only accepts
			// after a restart.
			if err := refreshProxy(); err != nil {
				return false, errors.Join(err, rollback())
			}
		}
		if !util.ProxyRoutingPreferenceSet() {
			if err := setProxyRoutingEnabled(true); err != nil {
				return false, errors.Join(fmt.Errorf("headroom proxy preference: %w", err), rollback())
			}
		}
		if !headroomVerify(agent) {
			return false, errors.Join(fmt.Errorf("%s proxy wiring verification failed", agent), rollback())
		}
		return true, nil
	}
}

// headroomUnwire removes the headroom proxy config tokless wrote for an agent.
// Manual agents have no written config and are reported as not wired.
func headroomUnwire(agent string) core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		if !headroomWired(agent) {
			return false, nil
		}
		if !agents.ProxyAgentPresent(agent) {
			return false, nil
		}
		releaseLifecycle, err := acquireProxyLifecycleLock()
		if err != nil {
			return false, fmt.Errorf("proxy lifecycle lock: %w", err)
		}
		defer releaseLifecycle()
		if !headroomWired(agent) || !agents.ProxyAgentPresent(agent) {
			return false, nil
		}
		if !agents.RemoveProxyAgent(agent) {
			return false, fmt.Errorf("%s proxy unwire failed — removal did not take effect", agent)
		}
		if agents.ProxyAgentPresent(agent) {
			return false, fmt.Errorf("%s proxy unwire incomplete — managed wiring remains", agent)
		}
		return true, nil
	}
}

func headroomVerify(agent string) bool {
	if !isTest() {
		switch agents.ProxyReadinessFor(agent) {
		case agents.ProxyReady, agents.ProxyReadyNoProvider, agents.ProxyReadyManual, agents.ProxyReadyByokExcluded, agents.ProxyReadyRoutingDisabled, agents.ProxyReadyNotApplicable:
			return true
		default:
			return false
		}
	}
	// Test homes have no real headroom bin, so verify wiring only.
	if util.ProxyRoutingPreferenceSet() && !util.ProxyRoutingEnabled() {
		return true
	}
	if !headroomWired(agent) || agents.ProxyNothingToWire(agent) {
		return true
	}
	if agent == "opencode" {
		return agents.OpenCodeProxySatisfied()
	}
	return agents.ProxyAgentWired(agent)
}

var headroom = &core.ToolManifest{
	ID: "headroom", Label: "Headroom", Description: "On-demand token compression proxy for large, self-contained text.",
	Homepage: "https://github.com/headroomlabs-ai/headroom", InstallHint: "Tokless-managed uv tool: headroom-ai[proxy] (Python 3.13).",
	Channel: core.ChannelUV, Install: headroompkg.EnsureInstalled, Usable: headroompkg.Usable,
	WireFor: map[string]core.AgentFn{}, UnwireFor: map[string]core.AgentFn{}, VerifyFor: map[string]core.VerifyFn{},
	WiredAnyFor: map[string]core.VerifyFn{},
}

// WireHeadroomTools wires proxy config after agents register.
func WireHeadroomTools() {
	for _, agent := range core.AgentIDs() {
		headroom.WireFor[agent] = headroomWire(agent)
		headroom.UnwireFor[agent] = headroomUnwire(agent)

		headroom.VerifyFor[agent] = func(agent string) core.VerifyFn {
			return func() *bool { return core.BoolPtr(headroomVerify(agent)) }
		}(agent)
	}
	// Presence includes entries left on an older Python minor, so update resync rewrites them,
	// and partial wiring (Copilot surfaces, Kimi and ZCode providers) so removal still sees it.
	for _, agent := range []string{"opencode", "opencode2", "kilo", "copilot", "kimi", "zcode"} {
		headroom.WiredAnyFor[agent] = func(agent string) core.VerifyFn {
			return func() *bool { return core.BoolPtr(agents.ProxyAgentPresent(agent)) }
		}(agent)
	}
}
