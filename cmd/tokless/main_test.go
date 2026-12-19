package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestIsSessionBootArg(t *testing.T) {
	yes := [][]string{
		{"run-mcp", "claude", "codegraph"},
		{"rtk-hook", "codex"},
		{"rtk-hook", "copilot"},
		{"grok-hook", "session-start"},
		{"rtk", "hook", "cursor"},
		{"codex-perm", "codex"},
		{"agy-hook", "codegraph-index"},
		{"cursor-hook", "codegraph-index"},
		{"copilot-hook", "codegraph-index"},
		{"cursor-hook", "project-rules"},
	}
	for _, args := range yes {
		if !isSessionBootArg(args) {
			t.Errorf("isSessionBootArg(%v) = false, want true", args)
		}
	}

	no := [][]string{
		{"proxy", "up"},
		{"proxy", "down"},
		{"proxy", "status"},
		{"index"},
		{"doctor"},
		{"init"},
		{"update"},
		{"disable"},
		{"uninstall"},
		{"self-update"},
		{"version"},
		{"help"},
		{},
		{"rtk"},
		{"run-mcp"}, // dispatcher itself requires >=3 args; bare form is not a session boot
	}
	for _, args := range no {
		if isSessionBootArg(args) {
			t.Errorf("isSessionBootArg(%v) = true, want false", args)
		}
	}
}

func TestParseArgsCapturesPositionals(t *testing.T) {
	cases := []struct {
		argv []string
		cmd  string
		args []string
		no   bool
		flag string
	}{
		{[]string{"proxy", "autostart", "off"}, "proxy", []string{"proxy", "autostart", "off"}, false, ""},
		{[]string{"autostart", "on", "--dry-run"}, "autostart", []string{"autostart", "on"}, false, ""},
		{[]string{"--no-autostart", "init"}, "init", []string{"init"}, true, ""},
		{[]string{"init", "--no-autostart"}, "init", []string{"init"}, true, ""},
		{[]string{"--dry-run", "update"}, "update", []string{"update"}, false, "dry-run"},
		{[]string{"--dry-run", "init"}, "init", []string{"init"}, false, "dry-run"},
		{[]string{"--add", "init"}, "init", []string{"init"}, false, "add"},
		{[]string{"--no-project", "init"}, "init", []string{"init"}, false, "no-project"},
		{[]string{"--no-self-update", "update"}, "update", []string{"update"}, false, "no-self-update"},
		{[]string{"--add=true", "init"}, "init", []string{"init"}, false, "add"},
	}
	for _, tc := range cases {
		p := parseArgs(tc.argv)
		if p.cmd != tc.cmd || !reflect.DeepEqual(p.args, tc.args) || p.bools["no-autostart"] != tc.no || (tc.flag != "" && !p.bools[tc.flag]) {
			t.Errorf("parseArgs(%v) = cmd %q args %v no-autostart %v", tc.argv, p.cmd, p.args, p.bools["no-autostart"])
		}
	}
}

func TestParseArgsBoolFlagValue(t *testing.T) {
	if p := parseArgs([]string{"--add=false"}); p.bools["add"] || p.flags["add"] != "" {
		t.Errorf("--add=false parsed as bools %v flags %v", p.bools, p.flags)
	}
	// A non-boolean value must be rejected, never fall back to the default (a real, non-dry run).
	for _, a := range []string{"--dry-run=yes", "--add=on", "--no-project=1x"} {
		if p := parseArgs([]string{a, "init"}); len(p.bad) != 1 || p.bools[a[2:strings.IndexByte(a, '=')]] {
			t.Errorf("parseArgs(%s) bad %v bools %v", a, p.bad, p.bools)
		}
	}
	if got := runProxyCli([]string{"status", "--dry-run=yes"}); got != 2 {
		t.Errorf("runProxyCli with --dry-run=yes = %d, want 2", got)
	}
}

// -h must mean help everywhere --help does: without it the main dispatch
// fell through to the default command and ran init (install + wire).
func TestParseArgsShortHelpAndVersion(t *testing.T) {
	if p := parseArgs([]string{"-h"}); !p.bools["help"] || p.cmd != "" {
		t.Errorf("parseArgs(-h) = bools %v cmd %q, want help set and no command", p.bools, p.cmd)
	}
	if p := parseArgs([]string{"doctor", "-h"}); !p.bools["help"] {
		t.Errorf("parseArgs(doctor -h) = bools %v, want help set", p.bools)
	}
	if p := parseArgs([]string{"-v"}); !p.bools["version"] {
		t.Errorf("parseArgs(-v) = bools %v, want version set", p.bools)
	}
}

func TestRunProxyCliAutostartRejectsBadArgs(t *testing.T) {
	for _, argv := range [][]string{{"autostart"}, {"autostart", "maybe"}, {"autostart", "on", "off"}} {
		if got := runProxyCli(argv); got != 2 {
			t.Errorf("runProxyCli(%v) = %d, want 2", argv, got)
		}
	}
}
