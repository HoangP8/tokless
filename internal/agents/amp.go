package agents

import (
	"strings"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

var amp = &core.AgentManifest{
	ID: "amp", Label: "Amp", Homepage: "https://ampcode.com", CLIBin: "amp",
	ConfigDir: func() string { return util.AmpPathsResolved().Dir },
	Detect: func() core.Detection {
		return detectAgent("amp", util.AmpPathsResolved().Dir, util.ExpectedBinDirs(), nil)
	},
}

func init() { core.RegisterAgent(amp) }

func ampRtkRules(commands []string) []string {
	rules := make([]string, 0, len(commands))
	for _, prefix := range commands {
		rules = append(rules, "rtk "+prefix+" *")
	}
	return rules
}

func updateAmpRtkPermissions(remove bool, commands []string, commandListAvailable bool) bool {
	f := util.AmpPathsResolved().Config
	raw, fileExists := util.ReadFileSafe(f)
	if remove && !fileExists {
		// Unwire is a no-op when there is no config; never create one.
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		if raw != "" {
			return false
		}
		cfg = util.NewOrderedMap()
	}
	const permissionsKey = "amp.permissions"
	value, exists := cfg.Get(permissionsKey)
	permissions, ok := value.([]any)
	if exists && !ok {
		return false
	}
	if remove && !exists {
		return false
	}

	// Amp permissions are priority-ordered (first match wins), so the rtk
	// allowlist must sit ahead of any user catch-all (e.g. an `ask` on `*`).
	// Rules with the exact tokless shape and an rtk subcommand pattern are
	// managed and dropped from the kept set; wire re-emits the current set at
	// the front. This also cleans up rules left behind after rtk drops or
	// renames a command. Every other rule is foreign and keeps its relative
	// order, including a broad `rtk *` or rules with extra keys. Wire with an
	// unavailable command list is a no-op; unwire still removes managed rules.
	if !remove && !commandListAvailable {
		return false
	}
	wantRules := []string(nil)
	if !remove {
		wantRules = ampRtkRules(commands)
	}
	kept := make([]any, 0, len(permissions))
	for _, item := range permissions {
		if cmd, ok := ampManagedRtkRuleCmd(item); ok && ampManagedRtkRuleIsManaged(cmd) {
			continue
		}
		kept = append(kept, item)
	}
	front := make([]any, 0, len(wantRules))
	for _, cmd := range wantRules {
		rule := util.NewOrderedMap()
		rule.Set("tool", "Bash")
		matches := util.NewOrderedMap()
		matches.Set("cmd", cmd)
		rule.Set("matches", matches)
		rule.Set("action", "allow")
		front = append(front, rule)
	}
	next := append(front, kept...)
	changed := !ampPermissionsEqual(permissions, next)
	if changed {
		cfg.Set(permissionsKey, next)
		if util.WriteJSONC(f, raw, cfg) != nil {
			return false
		}
	}
	return changed
}

// ampManagedRtkRuleIsManaged matches the rtk subcommand allow rules tokless
// writes, using the same subcommand grammar as rtk discovery. It deliberately
// excludes the broad user rule `rtk *`.
func ampManagedRtkRuleIsManaged(cmd string) bool {
	if !strings.HasPrefix(cmd, "rtk ") || !strings.HasSuffix(cmd, " *") {
		return false
	}
	return util.IsRtkCommandName(strings.TrimSuffix(strings.TrimPrefix(cmd, "rtk "), " *"))
}

// ampManagedRtkRuleCmd returns the cmd of a rule with exactly the shape
// tokless writes ({tool:Bash, matches:{cmd}, action:allow} and no other
// keys). Anything else is a foreign rule, even if its cmd looks managed.
func ampManagedRtkRuleCmd(item any) (string, bool) {
	m, ok := item.(*util.OrderedMap)
	if !ok || m.Len() != 3 {
		return "", false
	}
	tool, _ := m.Get("tool")
	action, _ := m.Get("action")
	matches, _ := m.Get("matches")
	mm := asOrdered(matches)
	if tool != "Bash" || action != "allow" || mm == nil || mm.Len() != 1 {
		return "", false
	}
	return anyString(mm, "cmd")
}

// ampPermissionsEqual compares two permission lists by their serialized form so
// a pure reordering (which changes first-match-wins semantics) counts as a change.
// An absent list (nil) equals an empty one, so a no-op never writes the key.
func ampPermissionsEqual(a, b []any) bool {
	wrap := func(list []any) string {
		if list == nil {
			list = []any{}
		}
		m := util.NewOrderedMap()
		m.Set("permissions", list)
		return util.StringifyJSON(m)
	}
	return wrap(a) == wrap(b)
}

func anyString(m *util.OrderedMap, key string) (string, bool) {
	if m == nil {
		return "", false
	}
	v, ok := m.Get(key)
	s, valid := v.(string)
	return s, ok && valid
}

var ampRtkCommandSource = util.RtkCommands

func ampRtkCommands() ([]string, bool) {
	commands, err := ampRtkCommandSource()
	return commands, err == nil
}
func configureAmpRtkPermissions(commands []string, available bool) (bool, string) {
	return updateAmpRtkPermissions(false, commands, available), util.AmpPathsResolved().Config
}
func ConfigureAmpRtkPermissions() (bool, string) {
	commands, ok := ampRtkCommands()
	return configureAmpRtkPermissions(commands, ok)
}
func RemoveAmpRtkPermissions() bool {
	commands, ok := ampRtkCommands()
	return updateAmpRtkPermissions(true, commands, ok)
}
func AmpRtkPermissionsWired() bool {
	commands, available := ampRtkCommands()
	return AmpRtkPermissionsWiredWith(commands, available)
}
func RemoveAmpRtkPermissionsWith(commands []string) bool {
	return updateAmpRtkPermissions(true, commands, true)
}
func AmpRtkPermissionsWiredWith(commands []string, available bool) bool {
	if !available || len(commands) == 0 {
		return false
	}
	raw, ok := util.ReadFileSafe(util.AmpPathsResolved().Config)
	if !ok {
		return false
	}
	cfg := util.TryParseJsonc(raw)
	if cfg == nil {
		return false
	}
	v, _ := cfg.Get("amp.permissions")
	rules, ok := v.([]any)
	if !ok {
		return false
	}
	// Wired means the managed rules present are exactly the current set in
	// order. Foreign rtk rules (a user `rtk *`, rules with extra keys) neither
	// satisfy nor break wiring; stale managed rules mean a rewire is needed.
	want := ampRtkRules(commands)
	at := 0
	for _, item := range rules {
		cmd, ok := ampManagedRtkRuleCmd(item)
		if !ok || !ampManagedRtkRuleIsManaged(cmd) {
			continue
		}
		if at >= len(want) || cmd != want[at] {
			return false
		}
		at++
	}
	return at == len(want)
}
func asOrdered(v any) *util.OrderedMap { m, _ := v.(*util.OrderedMap); return m }
