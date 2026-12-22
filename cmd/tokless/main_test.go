package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/commands"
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

func TestDoctorProbeSkipsSessionBoot(t *testing.T) {
	t.Setenv("TOKLESS_DOCTOR_PROBE", "1")
	if isSessionBootArg([]string{"rtk-hook", "claude"}) {
		t.Error("doctor hook probe must not boot the proxy")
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

// runHelpCase runs run() with argv in an empty HOME and cwd, with the
// setup/boot seams replaced by counters, and reports the exit code, the
// combined output, how often each seam fired, and any files created.
func runHelpCase(t *testing.T, argv []string) (int, string, map[string]int, []string) {
	t.Helper()
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("TOKLESS_TEST", "1")

	calls := map[string]int{}
	oldRegisterAgents, oldRegisterTools := registerAgents, registerTools
	oldEnsurePath, oldBoot := ensureProcessPath, ensureSessionBoot
	registerAgents = func() { calls["registerAgents"]++ }
	registerTools = func() { calls["registerTools"]++ }
	ensureProcessPath = func() []string { calls["ensureProcessPath"]++; return nil }
	ensureSessionBoot = func() error { calls["ensureSessionBoot"]++; return nil }
	defer func() {
		registerAgents, registerTools = oldRegisterAgents, oldRegisterTools
		ensureProcessPath, ensureSessionBoot = oldEnsurePath, oldBoot
	}()

	oldArgs, oldStdin := os.Args, os.Stdin
	oldStdout, oldStderr := os.Stdout, os.Stderr
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	emptyIn, emptyInW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	emptyInW.Close()
	os.Args = append([]string{"tokless"}, argv...)
	os.Stdin, os.Stdout, os.Stderr = emptyIn, w, w
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	code := run()
	os.Chdir(oldWd)
	os.Args, os.Stdin, os.Stdout, os.Stderr = oldArgs, oldStdin, oldStdout, oldStderr
	w.Close()
	out, _ := io.ReadAll(r)
	r.Close()
	emptyIn.Close()

	var files []string
	for _, root := range []string{home, work} {
		filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err == nil && path != root {
				files = append(files, path)
			}
			return nil
		})
	}
	return code, string(out), calls, files
}

// -h/--help must be inert for every subcommand: print help, exit 0, and
// never reach registration, PATH setup, session boot (proxy start), or
// the command itself, so nothing is written and nothing goes to network.
func TestHelpIsSideEffectFree(t *testing.T) {
	commands := [][]string{
		{}, {"init"}, {"update"}, {"doctor"}, {"info"}, {"index"},
		{"disable"}, {"uninstall"}, {"self-update"}, {"version"}, {"help"},
		{"proxy"}, {"proxy", "up"}, {"proxy", "down"}, {"proxy", "status"},
		{"proxy", "autostart"}, {"proxy", "autostart", "on"},
		{"rtk-hook", "codex"}, {"run-mcp"}, {"grok-hook", "session-start"},
		{"codex-perm", "codex"}, {"cursor-hook", "project-rules"},
		{"projectmem-hook", "claude"}, {"rtk-rewrite"},
		{"__proxy-ensure"}, {"__proxy-stop"}, {"__proxy-run"}, {"__proxy-watch"},
		{"__byok-gateway-serve"}, {"__grok-proxy-owned"},
	}
	for _, cmd := range commands {
		for _, flag := range []string{"-h", "--help"} {
			argv := append(append([]string{}, cmd...), flag)
			code, out, calls, files := runHelpCase(t, argv)
			if code != 0 {
				t.Errorf("run(%v) = %d, want 0 (output %q)", argv, code, out)
			}
			if !strings.Contains(out, "Usage:") {
				t.Errorf("run(%v) output %q, want help text", argv, out)
			}
			for seam, n := range calls {
				if n != 0 {
					t.Errorf("run(%v) called %s %d times, want help before any setup/boot", argv, seam, n)
				}
			}
			if len(files) != 0 {
				t.Errorf("run(%v) created %v, want no files", argv, files)
			}
		}
	}
	// Help also wins over a version request and over an invalid boolean
	// value elsewhere on the line: asking for help must never run init.
	for _, argv := range [][]string{
		{"-v", "-h"}, {"--version", "--help"},
		{"-h", "--dry-run=yes"}, {"proxy", "-h", "--dry-run=yes"},
		{"help", "proxy"}, {"proxy", "help"},
	} {
		code, out, calls, files := runHelpCase(t, argv)
		if code != 0 || !strings.Contains(out, "Usage:") || len(calls) != 0 || len(files) != 0 {
			t.Errorf("run(%v) = %d calls %v files %v output %q, want inert help", argv, code, calls, files, out)
		}
	}
}

// Passthrough arguments are not tokless help requests, and an explicit
// --help=false is not one either; a bare -h still is, even next to it.
func TestHelpForArgsPassthrough(t *testing.T) {
	no := [][]string{
		{"__copilot", "-h"}, {"__copilot", "--help"},
		{"rtk-rewrite", "--", "git", "log", "-h"}, {"rtk-rewrite", "git", "log", "-h"},
		{"run-mcp", "--agent", "claude", "some-server", "-h"},
		{"run-mcp", "--context-mode", "some-server", "--help"},
		{"run-mcp", "--workspace", "-h", "some-server"},
		{"--help=false"}, {"doctor", "--help=false"},
		{"proxy", "up", "--help=false"}, {"--agents=-h"},
		{"doctor"}, {"proxy", "up"}, {},
	}
	for _, argv := range no {
		if _, ok := helpForArgs(argv); ok {
			t.Errorf("helpForArgs(%v) = help, want passthrough/no help", argv)
		}
	}
	yes := [][]string{
		{"rtk-rewrite", "-h"}, {"run-mcp", "--agent", "claude", "-h"},
		{"__proxy-stop", "-h"}, {"__proxy-ensure", "--help"},
		{"-h", "--help=false"}, {"--help=true"}, {"--agents", "-h"},
	}
	for _, argv := range yes {
		if _, ok := helpForArgs(argv); !ok {
			t.Errorf("helpForArgs(%v) = no help, want help", argv)
		}
	}
	if text, ok := helpForArgs([]string{"proxy", "up", "-h"}); !ok || !strings.Contains(text, "tokless proxy") {
		t.Errorf("helpForArgs(proxy up -h) = %q, %v, want proxy help", text, ok)
	}
}

func TestRunProxyCliAutostartRejectsBadArgs(t *testing.T) {
	for _, argv := range [][]string{{"autostart"}, {"autostart", "maybe"}, {"autostart", "on", "off"}} {
		if got := runProxyCli(argv); got != 2 {
			t.Errorf("runProxyCli(%v) = %d, want 2", argv, got)
		}
	}
}

func TestUnknownFlags(t *testing.T) {
	for argv, want := range map[string]string{
		"--agentz claude":                     "--agentz",
		"init --bogus":                        "--bogus",
		"-x":                                  "-x",
		"--agents claude --tools rtk init":    "",
		"init --dry-run --add --no-project":   "",
		"-v":                                  "",
		"index --auto droid":                  "",
		"index --auto --agent claude":         "",
		"doctor --offline --fix --verbose -h": "",
	} {
		if got := strings.Join(unknownFlags(parseArgs(strings.Fields(argv))), " "); got != want {
			t.Errorf("unknownFlags(%s) = %q, want %q", argv, got, want)
		}
	}
	if code := runProxyCli([]string{"status", "--agnets", "claude"}); code != 2 {
		t.Errorf("proxy unknown flag exit = %d, want 2", code)
	}
}

func TestProxyHelpListsOnlyProxyAgents(t *testing.T) {
	if want := strings.Join(commands.ProxyAgentIDs(), ",") + " (default"; !strings.Contains(proxyHelpText(), want) {
		t.Errorf("proxy help does not list exactly the proxy agents")
	}
}
