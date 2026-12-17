package tools

import (
	"github.com/HoangP8/tokless/internal/agents"
	core "github.com/HoangP8/tokless/internal/core"
)

func cavemanWireFor(agent string) core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		WriteOwner(agent, "caveman")
		return HasOwner(agent, "caveman"), nil
	}
}

func cavemanWireCopilot() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		WriteOwner("copilot", "caveman")
		if HasOwner("copilot", "caveman") {
			agents.SyncCopilotIdeInstructions()
		}
		return HasOwner("copilot", "caveman"), nil
	}
}

func cavemanKiloWire() core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		kiloWriteOwner("caveman")
		return kiloHasOwner("caveman"), nil
	}
}

func cavemanKiloUnwire(opts core.RunOpts) (bool, error) {
	if opts.DryRun {
		return true, nil
	}
	kiloRemoveOwner("caveman")
	return true, nil
}

func cavemanKiloVerify() *bool {
	v := kiloHasOwner("caveman")
	return &v
}

func cavemanUnwireFor(agent string) core.AgentFn {
	return func(opts core.RunOpts) (bool, error) {
		if opts.DryRun {
			return true, nil
		}
		RemoveOwner(agent, "caveman")
		return true, nil
	}
}

func cavemanVerifyFor(agent string) core.VerifyFn {
	return func() *bool {
		v := HasOwner(agent, "caveman")
		return &v
	}
}

// cavemanWiredAnyFor is the loose presence gate (resync/unwire): a claimed
// caveman section counts even when its body is stale, so resync re-wires
// and refreshes it instead of skipping it as unwired.
func cavemanWiredAnyFor(agent string) core.VerifyFn {
	return func() *bool {
		v := HasOwnerSection(agent, "caveman")
		return &v
	}
}

func cavemanKiloWiredAny() *bool {
	v := kiloHasOwnerSection("caveman")
	return &v
}

var caveman = &core.ToolManifest{
	ID:              "caveman",
	Label:           "Caveman",
	Description:     "Compressed agent prompts through primitive English.",
	Homepage:        "https://github.com/JuliusBrussee/caveman",
	InstallHint:     "Instruction-only — no install needed.",
	Channel:         core.ChannelGitHub,
	NotTrackable:    true,
	InstructionOnly: true,
	NeedsNode:       false,
	NeedsGit:        false,
	WireFor: map[string]core.AgentFn{
		"claude":      cavemanWireFor("claude"),
		"opencode":    cavemanWireFor("opencode"),
		"opencode2":   cavemanWireFor("opencode2"),
		"codex":       cavemanWireFor("codex"),
		"antigravity": cavemanWireFor("antigravity"),
		"copilot":     cavemanWireCopilot(),
		"droid":       cavemanWireFor("droid"),
		"grok":        cavemanWireFor("grok"),
		"pi":          cavemanWireFor("pi"),
		"omp":         cavemanWireFor("omp"),
		"kilo":        cavemanKiloWire(),
		"cline":       cavemanWireFor("cline"),
		"amp":         cavemanWireFor("amp"),
		"kimi":        cavemanWireFor("kimi"),
		"cmd":         cavemanWireFor("cmd"),
		"dsh":         cavemanWireFor("dsh"),
		"zcode":       cavemanWireFor("zcode"),
	},
	UnwireFor: map[string]core.AgentFn{
		"claude":      cavemanUnwireFor("claude"),
		"opencode":    cavemanUnwireFor("opencode"),
		"opencode2":   cavemanUnwireFor("opencode2"),
		"codex":       cavemanUnwireFor("codex"),
		"antigravity": cavemanUnwireFor("antigravity"),
		"copilot":     cavemanUnwireFor("copilot"),
		"droid":       cavemanUnwireFor("droid"),
		"grok":        cavemanUnwireFor("grok"),
		"pi":          cavemanUnwireFor("pi"),
		"omp":         cavemanUnwireFor("omp"),
		"kilo":        cavemanKiloUnwire,
		"cline":       cavemanUnwireFor("cline"),
	},
	VerifyFor: map[string]core.VerifyFn{
		"claude":      cavemanVerifyFor("claude"),
		"opencode":    cavemanVerifyFor("opencode"),
		"opencode2":   cavemanVerifyFor("opencode2"),
		"codex":       cavemanVerifyFor("codex"),
		"antigravity": cavemanVerifyFor("antigravity"),
		"copilot":     cavemanVerifyFor("copilot"),
		"droid":       cavemanVerifyFor("droid"),
		"grok":        cavemanVerifyFor("grok"),
		"pi":          cavemanVerifyFor("pi"),
		"omp":         cavemanVerifyFor("omp"),
		"kilo":        cavemanKiloVerify,
		"cline":       cavemanVerifyFor("cline"),
	},
	WiredAnyFor: map[string]core.VerifyFn{
		"claude":      cavemanWiredAnyFor("claude"),
		"opencode":    cavemanWiredAnyFor("opencode"),
		"opencode2":   cavemanWiredAnyFor("opencode2"),
		"codex":       cavemanWiredAnyFor("codex"),
		"antigravity": cavemanWiredAnyFor("antigravity"),
		"copilot":     cavemanWiredAnyFor("copilot"),
		"droid":       cavemanWiredAnyFor("droid"),
		"grok":        cavemanWiredAnyFor("grok"),
		"pi":          cavemanWiredAnyFor("pi"),
		"omp":         cavemanWiredAnyFor("omp"),
		"kilo":        cavemanKiloWiredAny,
		"cline":       cavemanWiredAnyFor("cline"),
	},
	Install: func(opts core.RunOpts) (bool, error) {
		return true, nil
	},
}
