package main

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/commands"
	"github.com/HoangP8/tokless/internal/core"
	headroompkg "github.com/HoangP8/tokless/internal/headroom"
	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

type parsedArgs struct {
	cmd   string
	args  []string
	flags map[string]string
	bools map[string]bool
	bad   []string // boolean flags given a non-boolean value
}

var (
	registerAgents    = agents.Register
	registerTools     = tools.Register
	ensureProcessPath = util.EnsureProcessPath
)

// ensureSessionBoot is the hook-path readiness gate. Swapped in tests.
var ensureSessionBoot = headroompkg.EnsureProxyUp

// isSessionBootArg reports whether argv names an agent-session entry point
// (run-mcp, rtk-hook variants, codex-perm, codegraph-index hooks, cursor
// project-rules) that may carry agent traffic through the headroom proxy.
func isSessionBootArg(args []string) bool {
	// Doctor probes run hooks with empty stdin; a probe must never boot the proxy.
	if os.Getenv("TOKLESS_DOCTOR_PROBE") == "1" {
		return false
	}
	switch {
	case len(args) >= 2 && args[0] == "run-mcp",
		len(args) >= 2 && args[0] == "rtk-hook",
		len(args) >= 2 && args[0] == "grok-hook",
		len(args) >= 3 && args[0] == "rtk" && args[1] == "hook",
		len(args) >= 2 && args[0] == "codex-perm",
		len(args) >= 2 && (args[0] == "agy-hook" || args[0] == "cursor-hook" || args[0] == "copilot-hook"):
		return true
	}
	return false
}

// boolFlags never take a value, so a following word stays a positional.
var boolFlags = map[string]bool{
	"dry-run": true, "dryrun": true, "fix": true, "help": true, "no-autostart": true,
	"offline": true, "uninstall": true, "verbose": true, "version": true, "yes": true,
	"add": true, "no-project": true, "no-self-update": true,
}

// valueFlags are the long flags that take a value at the top level.
var valueFlags = map[string]bool{"agents": true, "tools": true, "agent": true}

// unknownFlags returns the flag names the top-level parser does not
// recognise, so a typo errors out instead of silently running a full init.
// "h"/"v" are the short -h/-v bools and "auto" is the internal index flag.
func unknownFlags(p parsedArgs) []string {
	var unknown []string
	for name := range p.flags {
		if !valueFlags[name] {
			unknown = append(unknown, "--"+name)
		}
	}
	for name := range p.bools {
		if !boolFlags[name] && name != "h" && name != "v" && name != "auto" {
			if len(name) == 1 {
				unknown = append(unknown, "-"+name)
			} else {
				unknown = append(unknown, "--"+name)
			}
		}
	}
	sort.Strings(unknown)
	return unknown
}

// parseArgs mirrors the TS parser: --k=v, --k v, --k, -x short bool.
func parseArgs(argv []string) parsedArgs {
	p := parsedArgs{flags: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if strings.HasPrefix(a, "--") {
			if eq := strings.IndexByte(a, '='); eq != -1 {
				// --add=true must not land in flags, where bool readers never look.
				name, val := a[2:eq], a[eq+1:]
				if !boolFlags[name] {
					p.flags[name] = val
				} else if b, err := strconv.ParseBool(val); err == nil {
					p.bools[name] = b
				} else {
					// --dry-run=yes must not silently run for real.
					p.bad = append(p.bad, a)
				}
			} else if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") && !boolFlags[a[2:]] {
				p.flags[a[2:]] = argv[i+1]
				i++
			} else {
				if a[2:] == "agents" || a[2:] == "tools" || a[2:] == "agent" {
					p.flags[a[2:]] = ""
				} else {
					p.bools[a[2:]] = true
				}
			}
		} else if strings.HasPrefix(a, "-") && len(a) == 2 {
			p.bools[a[1:]] = true
		} else {
			if p.cmd == "" {
				p.cmd = a
			}
			p.args = append(p.args, a)
		}
	}
	return p
}

func helpText() string {
	cy := util.C.Cyan
	return util.C.Bold(util.C.Cyan("tokless")) + " — token-saving for AI coding agents\n\n" +
		util.C.Bold("Usage:") + "\n" +
		"  " + cy("tokless") + "              Install + wire everything (default; safe to re-run)\n" +
		"  " + cy("tokless update") + "       Update the tokless CLI, then show version diff and upgrade tools\n" +
		"  " + cy("tokless doctor") + "       Show health; use --fix to interactively start proxy or build project index\n" +
		"  " + cy("tokless info") + "         Show how tokless was installed, plus paths and config locations\n" +
		"  " + cy("tokless index") + "        Build per-project indexes (codegraph) in the current dir\n" +
		"  " + cy("tokless disable") + "      Remove wiring; use --uninstall to also remove installed tools\n" +
		"  " + cy("tokless proxy") + "        Manage the headroom HTTP proxy: up|down|status|autostart\n\n" +
		util.C.Bold("Flags:") + "\n" +
		"  --agents <list>     Limit to a subset: " + fitList(agentSubset, termWidth(), len("  --agents <list>     Limit to a subset: ")) + "\n" +
		"  --tools <list>      Limit to a subset: " + fitList(toolSubset, termWidth(), len("  --tools <list>      Limit to a subset: ")) + "\n" +
		"  --dry-run           Show what would change without writing anything\n" +
		"  --no-autostart      Do not start the headroom proxy at login (with init)\n" +
		"  --add               With --tools, add tools without unwiring unselected ones\n" +
		"  --no-project        Skip per-repository setup in the current directory (with init)\n" +
		"  --no-self-update    Run this tokless version without updating it first\n" +
		"  --uninstall         With disable, also remove tokless-installed binaries/packages\n" +
		"  --verbose           Show every step\n" +
		"  --help, -h          Show this help\n" +
		"  --version, -v       Show the tokless version\n\n" +
		util.C.Gray("Docs: https://github.com/HoangP8/tokless")
}

var agentSubset = []string{"claude", "opencode", "opencode2", "codex", "antigravity", "copilot", "droid", "grok", "pi", "omp", "kilo", "cline", "cursor", "amp", "kimi", "dsh", "zcode"}
var toolSubset = []string{"rtk", "caveman", "codegraph", "context-mode", "headroom", "ponytail", "projectmem", "principles"}

// termWidth returns the terminal width in columns.
func termWidth() int {
	if s := os.Getenv("COLUMNS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 40 {
			return n
		}
	}
	if w := ttyWidth(); w >= 40 {
		return w
	}
	return 80
}

func fitList(items []string, width, prefixW int) string {
	avail := width - prefixW
	if avail < 12 {
		avail = 12
	}
	var b strings.Builder
	cur := 0
	for i, it := range items {
		sep := ""
		if i > 0 {
			sep = ","
		}
		if cur+len(sep)+len(it) > avail-len(",…") {
			b.WriteString(",…")
			return b.String()
		}
		b.WriteString(sep + it)
		cur += len(sep) + len(it)
	}
	return b.String()
}

func parseList(raw string, ok bool, allowed []string) ([]string, error) {
	if !ok {
		return nil, nil
	}
	var items []string
	var invalid []string
	for _, s := range strings.Split(raw, ",") {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		items = append(items, s)
		found := false
		for _, a := range allowed {
			if a == s {
				found = true
				break
			}
		}
		if !found {
			invalid = append(invalid, s)
		}
	}
	if len(invalid) > 0 {
		return nil, fmt.Errorf("Invalid value(s): %s. Allowed: %s", strings.Join(invalid, ", "), strings.Join(allowed, ", "))
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("value must not be empty")
	}
	return items, nil
}

// proxyHelpText prints usage for `tokless proxy <subcommand>`.
func proxyHelpText() string {
	cy := util.C.Cyan
	return util.C.Bold(util.C.Cyan("tokless proxy")) + " — headroom HTTP-proxy daemon (cache mode)\n\n" +
		util.C.Bold("Usage:") + "\n" +
		"  " + cy("tokless proxy up") + "                Start local Headroom and route agents through it\n" +
		"  " + cy("tokless proxy down") + "              Restore Tokless-owned routing and stop Headroom\n" +
		"  " + cy("tokless proxy status") + "            Show daemon + per-agent wiring state\n" +
		"  " + cy("tokless proxy autostart on|off") + "  Start Headroom at login (default: on)\n\n" +
		util.C.Bold("Safety:") + "\n" +
		"  Native agent settings are changed; shell startup files are not.\n" +
		"  Existing OAuth/BYOK settings are preserved where supported.\n" +
		"  If you edit a managed setting, down refuses to overwrite it.\n\n" +
		"  down --agents <list> leaves shared Headroom running for other agents.\n" +
		util.C.Bold("Flags:") + "\n" +
		"  --agents <list>    Limit to: " + strings.Join(commands.ProxyAgentIDs(), ",") + " (default: all; --agent alias)\n" +
		"  --dry-run          Show what would be wired without changing anything\n" +
		"  --help             Show this help\n"
}

// runProxyCli dispatches proxy commands.
func runProxyCli(argv []string) int {
	p := parseArgs(argv)
	if len(p.bad) > 0 {
		util.L.Err("Invalid boolean value(s): " + strings.Join(p.bad, ", ") + ". Use true or false.")
		return 2
	}
	if p.bools["verbose"] {
		util.SetVerbose(true)
	}
	if p.cmd == "help" {
		fmt.Println(proxyHelpText())
		return 0
	}
	agentRaw, agentOK := p.flags["agents"]
	if !agentOK {
		agentRaw, agentOK = p.flags["agent"]
	}
	agentList, err := parseList(agentRaw, agentOK, commands.ProxyAgentIDs())
	if err != nil {
		util.L.Err(err.Error())
		return 2
	}
	opts := commands.InitOptions{
		Agents:  agentList,
		DryRun:  p.bools["dry-run"] || p.bools["dryrun"],
		Verbose: p.bools["verbose"],
	}
	switch p.cmd {
	case "up":
		return commands.RunProxyUp(opts)
	case "down":
		return commands.RunProxyDown(opts)
	case "status":
		return commands.RunProxyStatus(opts)
	case "autostart":
		if len(p.args) != 2 || (p.args[1] != "on" && p.args[1] != "off") {
			util.L.Err("Usage: tokless proxy autostart on|off")
			return 2
		}
		return commands.RunProxyAutostart(p.args[1] == "on", opts)
	case "":
		fmt.Println(proxyHelpText())
		return 0
	}
	util.L.Err("Unknown proxy subcommand: " + p.cmd)
	fmt.Println(proxyHelpText())
	return 1
}

func main() {
	code := run()
	util.RestoreConsoleCP()
	os.Exit(code)
}

func isHelpToken(a string) bool {
	if a == "-h" || a == "--help" {
		return true
	}
	if strings.HasPrefix(a, "--help=") {
		b, err := strconv.ParseBool(a[len("--help="):])
		return err == nil && b
	}
	return false
}

// helpForArgs reports whether argv asks tokless itself for help, and the
// text to print. It runs before registration, PATH setup, session boot
// and every dispatch, so -h/--help never writes files, changes config,
// starts the proxy, or touches the network, for any subcommand --
// including the hook and internal entry points, which would otherwise
// boot the proxy (creating its state dir).
//
// Passthrough entry points keep their arguments: __copilot is a shim
// whose -h belongs to Copilot, rtk-rewrite help scanning stops at -- or
// at the first non-flag word, and run-mcp's target command may take its own
// -h, so only a help token in tokless's own flag region counts there.
func helpForArgs(args []string) (string, bool) {
	if len(args) > 0 {
		switch args[0] {
		case "__copilot":
			return "", false
		case "help":
			if len(args) > 1 && args[1] == "proxy" {
				return proxyHelpText(), true
			}
			return helpText(), true
		case "proxy":
			if len(args) > 1 && args[1] == "help" {
				return proxyHelpText(), true
			}
			for _, a := range args[1:] {
				if isHelpToken(a) {
					return proxyHelpText(), true
				}
			}
			return "", false
		case "rtk-rewrite":
			for _, a := range args[1:] {
				if a == "--" || !strings.HasPrefix(a, "-") {
					break
				}
				if isHelpToken(a) {
					return helpText(), true
				}
			}
			return "", false
		case "run-mcp":
			rest := args[1:]
			for len(rest) > 0 {
				switch rest[0] {
				case "--agent", "--workspace", "--tool", util.CtxAgentFlag:
					if len(rest) < 2 {
						return "", false
					}
					rest = rest[2:]
				case "--context-mode":
					rest = rest[1:]
				default:
					if isHelpToken(rest[0]) {
						return helpText(), true
					}
					return "", false
				}
			}
			return "", false
		}
	}
	for _, a := range args {
		if isHelpToken(a) {
			return helpText(), true
		}
	}
	return "", false
}

func run() int {
	if text, ok := helpForArgs(os.Args[1:]); ok {
		fmt.Println(text)
		return 0
	}
	registerAgents()
	registerTools()
	ensureProcessPath()
	if len(os.Args) >= 2 && os.Args[1] == "__proxy-ensure" {
		if !util.ProxyRoutingEnabled() {
			return 1
		}
		if err := headroompkg.StartProxy(); err != nil {
			util.L.Err(err.Error())
			return 1
		}
		return 0
	}
	if len(os.Args) >= 2 && os.Args[1] == "__byok-gateway-serve" {
		if err := headroompkg.RunBYOKGatewayServe(); err != nil && err != http.ErrServerClosed {
			util.L.Err(err.Error())
			return 1
		}
		return 0
	}
	if len(os.Args) >= 2 && os.Args[1] == "__grok-proxy-owned" {
		if headroompkg.GrokOAuthProxyOwned() {
			return 0
		}
		return 1
	}
	if len(os.Args) >= 2 && os.Args[1] == "__proxy-run" {
		if err := headroompkg.RunProxyForeground(); err != nil {
			util.L.Err(err.Error())
			return 1
		}
		return 0
	}
	if len(os.Args) >= 2 && os.Args[1] == "__proxy-watch" {
		if err := headroompkg.RunProxyWatchdog(); err != nil {
			util.L.Err(err.Error())
			return 1
		}
		return 0
	}
	if len(os.Args) >= 2 && os.Args[1] == "__proxy-stop" {
		if err := headroompkg.StopProxy(); err != nil {
			util.L.Err(err.Error())
			return 1
		}
		return 0
	}
	if len(os.Args) >= 2 && os.Args[1] == "__copilot" {
		return agents.RunCopilotCLI(os.Args[2:])
	}
	if isSessionBootArg(os.Args[1:]) {
		util.SetLogStderr(true)
		if len(os.Args) >= 4 && os.Args[1] == "copilot-hook" && os.Args[2] == "codegraph-index" && os.Args[3] == "--vscode" {
			headroompkg.EnsureCopilotProxyUp()
		} else {
			ensureSessionBoot()
		}
	}
	if len(os.Args) >= 3 && os.Args[1] == "run-mcp" {
		return commands.RunMcp(os.Args[2:])
	}
	if len(os.Args) >= 3 && os.Args[1] == "rtk-rewrite" {
		return commands.RunRtkRewrite()
	}
	if len(os.Args) >= 3 && os.Args[1] == "rtk-hook" {
		switch os.Args[2] {
		case "agy":
			return commands.RunRtkHook()
		case "codex", "claude", "omp", "zcode":
			return commands.RunRtkHookCodex()
		case "dsh":
			return commands.RunRtkHookDsh()
		case "copilot":
			return commands.RunRtkHookCopilot()
		case "droid":
			return commands.RunRtkHookDroid()
		case "cline":
			return commands.RunRtkHookCline()
		case "grok":
			return commands.RunRtkHookGrok()
		case "cursor":
			return commands.RunRtkHookCursor()
		}
	}
	if len(os.Args) >= 3 && os.Args[1] == "projectmem-hook" {
		return commands.RunProjectmemHook(os.Args[2])
	}
	if len(os.Args) >= 3 && os.Args[1] == "grok-hook" && os.Args[2] == "session-start" {
		return commands.RunGrokSessionStartHook()
	}
	if len(os.Args) >= 4 && os.Args[1] == "rtk" && os.Args[2] == "hook" && os.Args[3] == "cursor" {
		return commands.RunRtkHookCursor()
	}
	if len(os.Args) >= 3 && os.Args[1] == "codex-perm" && os.Args[2] == "codex" {
		return commands.RunCodexPermHook()
	}
	if len(os.Args) >= 3 && os.Args[1] == "agy-hook" && os.Args[2] == "codegraph-index" {
		return commands.RunCodegraphIndexHook()
	}
	if len(os.Args) >= 3 && os.Args[1] == "cursor-hook" && os.Args[2] == "codegraph-index" {
		return commands.RunCodegraphIndexHook()
	}
	if len(os.Args) >= 3 && os.Args[1] == "cursor-hook" && os.Args[2] == "project-rules" {
		return commands.RunCursorProjectRulesHook()
	}
	if len(os.Args) >= 3 && os.Args[1] == "copilot-hook" && os.Args[2] == "codegraph-index" {
		return commands.RunCodegraphIndexHook()
	}
	if len(os.Args) >= 2 && os.Args[1] == "proxy" {
		return runProxyCli(os.Args[2:])
	}

	p := parseArgs(os.Args[1:])
	if len(p.bad) > 0 {
		util.L.Err("Invalid boolean value(s): " + strings.Join(p.bad, ", ") + ". Use true or false.")
		return 2
	}
	if unknown := unknownFlags(p); len(unknown) > 0 {
		util.L.Err("Unknown flag(s): " + strings.Join(unknown, ", ") + ". Run 'tokless --help' for usage.")
		return 2
	}
	if p.bools["verbose"] {
		util.SetVerbose(true)
	}

	if p.bools["version"] || p.bools["v"] || p.cmd == "version" {
		fmt.Println(util.ToklessVersion())
		return 0
	}
	if p.bools["help"] || p.bools["h"] || p.cmd == "help" {
		fmt.Println(helpText())
		return 0
	}

	agentRaw, agentOK := p.flags["agents"]
	toolRaw, toolOK := p.flags["tools"]
	agentList, err := parseList(agentRaw, agentOK, core.AgentIDs())
	if err != nil {
		util.L.Err(err.Error())
		return 2
	}
	toolList, err := parseList(toolRaw, toolOK, core.ToolIDs())
	if err != nil {
		util.L.Err(err.Error())
		return 2
	}

	command := p.cmd
	if command == "" {
		command = "init"
	}
	if command == "init" {
		if _, ok := p.flags["agent"]; ok {
			util.L.Err("--agent is not an init flag; use --agents <list> to limit init to specific agents.")
			return 2
		}
	}
	opts := commands.InitOptions{
		Agents:  agentList,
		Tools:   toolList,
		Agent:   strings.ToLower(strings.TrimSpace(p.flags["agent"])),
		Yes:     p.bools["yes"],
		DryRun:  p.bools["dry-run"] || p.bools["dryrun"],
		Verbose: p.bools["verbose"],

		NoAutostart:  p.bools["no-autostart"],
		Add:          p.bools["add"],
		NoProject:    p.bools["no-project"],
		NoSelfUpdate: p.bools["no-self-update"],
	}

	var code int
	switch command {
	case "init":
		code = commands.RunInit(opts)
	case "update":
		code = commands.RunUpdate(opts)
	case "doctor":
		code = commands.RunDoctor(p.bools["offline"], p.bools["fix"])
	case "info":
		code = commands.RunInfo()
	case "index":
		code = commands.RunIndex(opts, p.bools["auto"])
	case "disable":
		opts.Uninstall = p.bools["uninstall"]
		code = commands.RunDisable(opts)
	case "uninstall":
		opts.Uninstall = true
		code = commands.RunDisable(opts)
	case "self-update":
		code = commands.RunSelfUpdate()
	default:
		fmt.Println(helpText())
		util.L.Err("Unknown command: " + command)
		code = 1
	}
	return code
}
