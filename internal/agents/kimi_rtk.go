package agents

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/HoangP8/tokless/internal/util"
)

const kimiRtkMatcher = "^Bash$"

// Seconds; must outlast the 5s rtk bound.
const kimiRtkTimeout = 10

func kimiRtkCommand() string { return toklessCommand("rtk-hook", "kimi") }

// Marks permission rules owned by tokless.
const kimiRtkRuleMark = "tokless: "

func kimiGlobGroup(expr, op string) string { return op + "(" + expr + ")" }

const kimiGlobEnd = "(?![ -~])"

// kimiRtkAsk matches read-only commands Kimi still asks about. Kimi reads a leading
// group, or one after "+", as a glob.
func kimiRtkAsk(end string) string {
	return "[ -~\n]+[ -~]([.][eE][nN][vV]|[iI][dD]_([rR][sS][aA]|[eE][dD]25519|[eE][cC][dD][sS][aA])" +
		`|[cC][rR][eE][dD][eE][nN][tT][iI][aA][lL][sS]|[ /'\"][.][gG][iI][tT]([/ ;'\"]|` + "\n|" + end + `)` +
		`|[ '\"]--(ou|ext|show-s|hostname-bin|pre[ ='\"-]|hidden|no-ig|unre|search-z)|(%|%[-+ ])G|signature` +
		`|[ '\"]-(delete|exec|ok|fprint|fls)|tree(|[ -~]+)[ '\"]-([oR]|[a-zA-Z0-9]+[oR])` +
		`|k (rg|grep)(|[ -~]+)[ '\"]-([uz.]|[a-zA-Z0-9]+[uz.]))`
}

// kimiRtkReadOnly matches chains of read-only rtk commands.
func kimiRtkReadOnly(repeat func(expr, op string) string, end string) string {
	quoted := `('[ -&(-~]+'|\"` + repeat(`[ !#%-\[\]-_a-~]|\\[ -~]`, "+") + `(|[$])\")`
	const start, rest = `[a-zA-Z0-9_./:=@,%^+-]`, `[a-zA-Z0-9_./:=@,%^+~-]`
	words := repeat(` (`+start+`|`+start+rest+`+|`+quoted+`|--[a-z-]+=(|format:|tformat:)`+quoted+`)`, "*")
	command := `(rtk (git (|--no-pager )(status|diff|log|show|stash (list|show)|worktree list)|docker (ps|images)` +
		`|ls|read|grep|rg|find|tree|wc|diff|stat|du|df)` + words +
		`|rtk git branch` + repeat(` (-[arv]+|--all|--remotes|--list|--show-current|--verbose|--merged|--no-merged)`, "*") +
		`|(echo|head|tail|grep|wc|git rev-parse|git ls-files)` + words + `|git remote -v|pwd)`
	return repeat(command+"(| 2>&1| 2>/dev/null)( && |; |\n| [|] | [|][|] |"+end+")", "+")
}

// kimiRtkRules let read-only rtk commands run without a prompt. Kimi ignores a
// leading "./", so local programs with the same names need an ask rule.
func kimiRtkRules() []*util.TomlBlock {
	rule := func(decision, pattern, reason string) *util.TomlBlock {
		block := util.NewTomlBlock("[permission.rules]")
		block.Set("decision", decision)
		block.Set("pattern", "Bash("+pattern+")")
		block.Set("reason", kimiRtkRuleMark+reason)
		return block
	}
	return []*util.TomlBlock{
		rule("ask", "[.]/(rtk|git|echo|head|tail|grep|wc|pwd)(|[ ;\n]*([ -~\n]))", "local programs named like allowed ones"),
		rule("allow", "(?!"+kimiRtkAsk(kimiGlobEnd)+")"+kimiRtkReadOnly(kimiGlobGroup, kimiGlobEnd), "read-only rtk commands"),
	}
}

func kimiAsksAbout(command string) bool {
	return regexp.MustCompile("^(?:" + kimiRtkAsk("$") + ")").MatchString(command)
}

// KimiRtkRuleAllows reports whether kimiRtkRules approve command.
func KimiRtkRuleAllows(command string) bool {
	group := func(expr, op string) string { return "(?:" + expr + ")" + op }
	return !kimiAsksAbout(command) && regexp.MustCompile("^"+kimiRtkReadOnly(group, "$")+"$").MatchString(command)
}

// KimiGuardsPath reports whether command reaches a secret file or git internals
// that its text does not show.
func KimiGuardsPath(command, dir string) bool {
	real, err := filepath.EvalSymlinks(dir)
	if dir == "" || err != nil {
		return false
	}
	has := func(name string) bool { _, err := os.Stat(filepath.Join(real, name)); return err == nil }
	if strings.Contains(filepath.ToSlash(real)+"/", "/.git/") || (has("HEAD") && (has("objects") || has("refs"))) {
		return true
	}
	for _, word := range strings.Fields(command) {
		path := strings.Trim(word, `"';`)
		if !filepath.IsAbs(path) {
			path = filepath.Join(real, path)
		}
		target, err := filepath.EvalSymlinks(path)
		if err == nil && target != filepath.Clean(path) && kimiAsksAbout("rtk read "+filepath.ToSlash(target)) {
			return true
		}
	}
	return false
}

// kimiRtkEntries lists tokless's hooks and rules in config.toml.
func kimiRtkEntries(raw string) (hooks, rules []util.TomlArrayTable, ok bool) {
	tables, ok := util.TomlArrayTables(raw, "hooks")
	for _, t := range tables {
		command, _ := t.Fields["command"].(string)
		if t.Fields["event"] == "PreToolUse" && toklessManagedCommand(command, "rtk-hook", "kimi") {
			hooks = append(hooks, t)
		}
	}
	tables, _ = util.TomlArrayTables(raw, "permission.rules")
	for _, t := range tables {
		if reason, _ := t.Fields["reason"].(string); strings.HasPrefix(reason, kimiRtkRuleMark) {
			rules = append(rules, t)
		}
	}
	return hooks, rules, ok
}

func removeKimiRtkEntries(raw string, entries []util.TomlArrayTable) string {
	slices.SortFunc(entries, func(a, b util.TomlArrayTable) int { return b.Start - a.Start })
	for _, entry := range entries {
		head, tail := raw[:entry.Start], raw[entry.End:]
		for _, blank := range []string{"\r\n\r\n", "\n\n"} {
			if strings.HasSuffix(head, blank) {
				head = head[:len(head)-len(blank)/2]
				break
			}
		}
		raw = head + tail
	}
	return raw
}

// InstallKimiRtkHook adds the rtk hook and its allow rule.
func InstallKimiRtkHook() bool {
	command := kimiRtkCommand()
	if command == "" {
		return false
	}
	if HasKimiRtkHookCanonical() {
		return true
	}
	return editKimiRtkHooks(func(raw string) string {
		eol := "\n"
		if strings.Contains(raw, "\r\n") {
			eol = "\r\n"
		}
		if raw != "" {
			if !strings.HasSuffix(raw, "\n") {
				raw += eol
			}
			raw += eol
		}
		hook := util.NewTomlBlock("[hooks]")
		hook.Set("event", "PreToolUse")
		hook.Set("matcher", kimiRtkMatcher)
		hook.Set("command", command)
		hook.Set("timeout", kimiRtkTimeout)
		text := util.RenderBlock(hook)
		if _, ok := util.TomlArrayTables(raw, "permission.rules"); ok {
			for _, rule := range kimiRtkRules() {
				text += "\n" + util.RenderBlock(rule)
			}
		} else {
			util.L.Warn("kimi: permission.rules in config.toml is not written as [[permission.rules]], so commands keep running without rtk")
		}
		return raw + strings.ReplaceAll(text, "\n", eol)
	}) && HasKimiRtkHookCanonical()
}

// RemoveKimiRtkHook removes only tokless's hook and rule.
func RemoveKimiRtkHook() bool {
	raw, exists := util.ReadFileSafe(util.KimiPathsResolved().Config)
	if hooks, rules, ok := kimiRtkEntries(raw); !exists || (ok && len(hooks)+len(rules) == 0) {
		return true
	}
	return editKimiRtkHooks(func(raw string) string { return raw })
}

// The Headroom routes edit the same file, hence the lock.
func editKimiRtkHooks(finish func(raw string) string) bool {
	file := util.KimiPathsResolved().Config
	err := withProxyRouteStashLock(func() error {
		raw, _ := util.ReadFileSafe(file)
		hooks, rules, ok := kimiRtkEntries(raw)
		if !ok {
			return errors.New("cannot edit [[hooks]] in " + file + " safely")
		}
		return util.WriteFileAtomic(file, finish(removeKimiRtkEntries(raw, append(hooks, rules...))), 0o600)
	})
	if err != nil {
		util.L.Warn("kimi: rtk hook not changed: " + err.Error())
	}
	return err == nil
}

// HasKimiRtkHook reports whether any tokless rtk entry exists.
func HasKimiRtkHook() bool {
	raw, _ := util.ReadFileSafe(util.KimiPathsResolved().Config)
	hooks, rules, _ := kimiRtkEntries(raw)
	return len(hooks)+len(rules) > 0
}

// HasKimiRtkHookCanonical reports whether the entries are up to date.
func HasKimiRtkHookCanonical() bool {
	raw, _ := util.ReadFileSafe(util.KimiPathsResolved().Config)
	hooks, rules, _ := kimiRtkEntries(raw)
	if len(hooks) != 1 {
		return false
	}
	if _, editable := util.TomlArrayTables(raw, "permission.rules"); editable {
		if !slices.EqualFunc(rules, kimiRtkRules(), func(got util.TomlArrayTable, want *util.TomlBlock) bool {
			return got.Fields["decision"] == want.Fields["decision"] && got.Fields["pattern"] == want.Fields["pattern"]
		}) {
			return false
		}
	}
	f := hooks[0].Fields
	return f["command"] == kimiRtkCommand() && f["matcher"] == kimiRtkMatcher && f["timeout"] == float64(kimiRtkTimeout)
}

// KimiRtkHookCommands lists the hook commands for doctor.
func KimiRtkHookCommands() []string {
	raw, _ := util.ReadFileSafe(util.KimiPathsResolved().Config)
	hooks, _, _ := kimiRtkEntries(raw)
	var out []string
	for _, t := range hooks {
		out = append(out, t.Fields["command"].(string))
	}
	return out
}

// KimiRemoteSession reports whether commands run on another machine, which may lack rtk.
func KimiRemoteSession(sessionID string) bool {
	if sessionID == "" || sessionID != filepath.Base(sessionID) {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(util.KimiPathsResolved().Dir, "sessions", "*", sessionID, "state.json"))
	for _, file := range files {
		var state struct {
			EnvironmentID string `json:"environmentId"`
		}
		raw, _ := util.ReadFileSafe(file)
		if json.Unmarshal([]byte(raw), &state) == nil && state.EnvironmentID != "" && state.EnvironmentID != "local" {
			return true
		}
	}
	return false
}

// Organization policy directory.
var kimiManagedDir = map[string]string{
	"darwin":  "/Library/Application Support/Kimi/Code",
	"windows": `C:\Program Files\Kimi\Code`,
	"linux":   "/etc/kimi/code",
}[runtime.GOOS]

// KimiRestrictsCommand reports whether a deny or ask rule may match command. Kimi
// checks rules after the hook, so a rewrite could slip past them.
func KimiRestrictsCommand(command, cwd string) bool {
	return kimiRulesMayMatch(command, cwd, false)
}

// KimiAllowsCommand reports whether a user's allow rule may match command.
func KimiAllowsCommand(command, cwd string) bool {
	return kimiRulesMayMatch(command, cwd, true)
}

func kimiRulesMayMatch(command, cwd string, allow bool) bool {
	lists := []string{"rules", "deny", "ask"}
	if allow {
		lists = []string{"rules", "allow"}
	}
	files := []string{util.KimiPathsResolved().Config, filepath.Join(kimiManagedDir, "config.toml")}
	fragments, _ := filepath.Glob(filepath.Join(kimiManagedDir, "config.d", "*.toml"))
	files = append(files, fragments...)
	if cwd != "" {
		files = append(files, filepath.Join(kimiProjectRoot(cwd), ".kimi-code", "local.toml"))
	}
	for _, file := range files {
		raw, exists := util.ReadFileSafe(file)
		if !exists {
			continue
		}
		for _, list := range lists {
			rules, ok := util.TomlArrayTables(raw, "permission."+list)
			if !ok {
				return true
			}
			for _, rule := range rules {
				if text := raw[rule.Start:rule.End]; strings.Contains(text, `"""`) || strings.Contains(text, "'''") {
					return true // the scanner cannot read multi-line strings
				}
				reason, _ := rule.Fields["reason"].(string)
				if list == "rules" && ((rule.Fields["decision"] == "allow") != allow || strings.HasPrefix(reason, kimiRtkRuleMark)) {
					continue
				}
				pattern, _ := rule.Fields["pattern"].(string)
				if tool, split := rule.Fields["tool"].(string); split {
					if match, has := rule.Fields["match"].(string); has {
						pattern = match
					}
					pattern = tool + "(" + pattern + ")"
				}
				if kimiRuleMayMatch(pattern, command) {
					return true
				}
			}
		}
	}
	return false
}

func kimiProjectRoot(cwd string) string {
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return cwd
		}
	}
}

// kimiRuleMayMatch over-approximates Kimi's glob match.
func kimiRuleMayMatch(pattern, command string) bool {
	tool, arg, hasArg := strings.Cut(strings.TrimSpace(pattern), "(")
	arg = strings.TrimSuffix(arg, ")")
	if !hasArg || arg == "" || (tool != "Bash" && !strings.ContainsAny(tool, "*?[{(!")) {
		return false
	}
	if strings.HasPrefix(arg, "!") {
		return true
	}
	if first, others, found := strings.Cut(arg, "|"); found {
		return kimiRuleMayMatch(tool+"("+first+")", command) || kimiRuleMayMatch(tool+"("+others+")", command)
	}
	if i := strings.IndexAny(arg, `[{(\`); i >= 0 {
		arg = strings.TrimRight(arg[:i], "*?+@!")
	}
	arg, rest := strings.TrimPrefix(arg, "./"), strings.TrimPrefix(command, "./")
	for i, part := range strings.FieldsFunc(arg, func(r rune) bool { return r == '*' || r == '?' || r == '/' }) {
		at := strings.Index(rest, part)
		if at < 0 || (i == 0 && at > 0 && strings.HasPrefix(arg, part)) {
			return false
		}
		rest = rest[at+len(part):]
	}
	return true
}
