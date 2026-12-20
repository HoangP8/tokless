package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/util"
)

// codegraphKeepEnv points HOME at a temp dir and stubs the upstream installer.
func codegraphKeepEnv(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	util.SetHomeOverride(home)
	t.Cleanup(func() { util.SetHomeOverride("") })
	origFB, origInstall := util.BunFallback, codegraphUpstreamInstall
	t.Cleanup(func() { util.BunFallback, codegraphUpstreamInstall = origFB, origInstall })
	util.BunFallback = func() string { return "" }
	return home
}

// codegraphKeepClaude writes before to Claude settings, lets wipe rewrite them as codegraph's installer does, and returns the result.
func codegraphKeepClaude(t *testing.T, before, wipe string) string {
	home := codegraphKeepEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	codegraphUpstreamInstall = func(core.RunOpts, string) bool {
		return os.WriteFile(settings, []byte(wipe), 0o600) == nil
	}
	_, _ = codegraphWire("claude")(core.RunOpts{})
	got, _ := os.ReadFile(settings)
	return string(got)
}

// codegraph's installer rewrites commented Claude settings as plain JSON from scratch.
// The user's keys, comments and tokless hooks must survive it.
func TestCodegraphUpstreamWipeKeepsUserClaudeSettings(t *testing.T) {
	before := "{\n  // mine\n  \"theme\": \"dark\", // keep\n  \"permissions\": {\"allow\": [\"Bash(ls)\"]}\n}\n"
	wipe := `{"theme":"light","hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"codegraph prompt-hook"}]}]}}`
	got := codegraphKeepClaude(t, before, wipe)
	for _, want := range []string{"// mine", `"theme": "dark"`, `"Bash(ls)"`, "codegraph prompt-hook"} {
		if !strings.Contains(got, want) {
			t.Fatalf("settings lost %q:\n%s", want, got)
		}
	}
}

// The installer also wipes a file that has only a trailing comma. Its user keys must survive that wipe.
func TestCodegraphWipeKeepsTrailingCommaSettings(t *testing.T) {
	before := "{\n  \"theme\": \"dark\",\n  \"permissions\": {\"allow\": [\"Bash(ls)\"]},\n}\n"
	wipe := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"codegraph prompt-hook"}]}]}}`
	got := codegraphKeepClaude(t, before, wipe)
	for _, want := range []string{`"theme": "dark"`, `"Bash(ls)"`, "codegraph prompt-hook"} {
		if !strings.Contains(got, want) {
			t.Fatalf("settings lost %q:\n%s", want, got)
		}
	}
}

// The user's Bash group holds an edited rtk hook. The installer adds its own hook
// to a Bash group. The result must keep one Bash group and one rtk hook.
func TestCodegraphWipeNoDuplicateBashGroup(t *testing.T) {
	before := "{\n  // mine\n  \"theme\": \"dark\",\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"matcher\": \"Bash\",\n        \"hooks\": [\n          {\"type\": \"command\", \"command\": \"/opt/tokless rtk-hook claude\", \"timeout\": 10}\n        ]\n      }\n    ]\n  }\n}\n"
	wipe := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"codegraph hook pre"}]}]}}`
	got := codegraphKeepClaude(t, before, wipe)
	if n := strings.Count(got, `"matcher": "Bash"`); n != 1 {
		t.Fatalf("Bash group count %d, want 1:\n%s", n, got)
	}
	if n := strings.Count(got, "rtk-hook claude"); n != 1 {
		t.Fatalf("rtk hook count %d, want 1:\n%s", n, got)
	}
	if !strings.Contains(got, "codegraph hook pre") || !strings.Contains(got, "// mine") {
		t.Fatalf("codegraph hook or user comment missing:\n%s", got)
	}
}

// An upgrade changes codegraph's hook command. The old command must not stay next to the new one.
func TestCodegraphUpgradeReplacesOwnedHook(t *testing.T) {
	before := "{\n  // mine\n  \"theme\": \"dark\",\n  \"hooks\": {\n    \"UserPromptSubmit\": [\n      {\"hooks\": [{\"type\": \"command\", \"command\": \"codegraph prompt-hook\"}]}\n    ]\n  }\n}\n"
	wipe := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"codegraph prompt-hook-v2"}]}]}}`
	got := codegraphKeepClaude(t, before, wipe)
	if strings.Contains(got, `"codegraph prompt-hook"`) || strings.Contains(got, `"codegraph prompt-hook",`) {
		t.Fatalf("stale codegraph command kept:\n%s", got)
	}
	if n := strings.Count(got, "codegraph prompt-hook-v2"); n != 1 {
		t.Fatalf("new codegraph command count %d, want 1:\n%s", n, got)
	}
	if !strings.Contains(got, "// mine") || !strings.Contains(got, `"theme": "dark"`) {
		t.Fatalf("user keys or comment lost:\n%s", got)
	}
}

// No key is lost, so the installer's file wins: its changed value replaces the old one, and the comment stays.
func TestCodegraphUpstreamValueWinsWithoutWipe(t *testing.T) {
	before := "{\n  // mine\n  \"theme\": \"dark\", // keep\n  \"model\": \"a\"\n}\n"
	upstream := `{"theme":"light","model":"a"}`
	got := codegraphKeepClaude(t, before, upstream)
	if !strings.Contains(got, `"theme": "light"`) || !strings.Contains(got, "// mine") {
		t.Fatalf("upstream value or comment wrong:\n%s", got)
	}
}

// codegraph's OpenCode install drops the tokless-written mcp.codegraph entry.
// A rerun must give back the same bytes, with a later user entry still last.
func TestCodegraphRerunKeepsOpenCodeConfigBytes(t *testing.T) {
	codegraphKeepEnv(t)
	conf := util.OpenCodePathsResolved().Config
	if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
		t.Fatal(err)
	}
	before := "{\n  // keep me\n  \"mcp\": {\n    \"github\": { \"type\": \"local\", \"command\": [\"npx\", \"gh-mcp\"] }, // mine\n    \"docs\": { \"type\": \"remote\", \"url\": \"https://example.com/a//b\" }\n  }\n}\n"
	if err := os.WriteFile(conf, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	codegraphUpstreamInstall = func(core.RunOpts, string) bool {
		cur, _ := os.ReadFile(conf)
		cfg, err := util.ParseJsonc(string(cur))
		if err != nil {
			return false
		}
		mcp, _ := cfg.Get("mcp")
		mcp.(*util.OrderedMap).Delete("codegraph")
		return util.WriteJSONC(conf, string(cur), cfg) == nil
	}
	_, _ = codegraphWire("opencode")(core.RunOpts{})
	first, _ := os.ReadFile(conf)
	if !strings.Contains(string(first), "\"codegraph\": {") {
		t.Fatalf("first run did not wire codegraph:\n%s", first)
	}
	cfg, err := util.ParseJsonc(string(first))
	if err != nil {
		t.Fatal(err)
	}
	mcp, _ := cfg.Get("mcp")
	mcp.(*util.OrderedMap).Set("zz", map[string]any{"type": "local"})
	after, err := util.EditJSONC(string(first), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = codegraphWire("opencode")(core.RunOpts{})
	got, _ := os.ReadFile(conf)
	if string(got) != after {
		t.Fatalf("rerun changed bytes:\n%s\nwant:\n%s", got, after)
	}
}

// codegraph's installer rewrites a file that has only hooks. Its rewrite drops the user's
// rtk hook from a shared Bash group, so the merge must bring that hook back.
func TestCodegraphKeepSharedBashGroupKeepsRtkHook(t *testing.T) {
	before := "{\n  // mine\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"matcher\": \"Bash\",\n        \"hooks\": [\n          {\"type\": \"command\", \"command\": \"/opt/tokless rtk-hook claude\"},\n          {\"type\": \"command\", \"command\": \"codegraph hook old\"}\n        ]\n      }\n    ]\n  }\n}\n"
	wipe := `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"codegraph hook new"}]}]}}`
	got := codegraphKeepClaude(t, before, wipe)
	if !strings.Contains(got, "rtk-hook claude") || !strings.Contains(got, "codegraph hook new") {
		t.Fatalf("rtk hook or new codegraph hook missing:\n%s", got)
	}
	if strings.Contains(got, "codegraph hook old") || !strings.Contains(got, "// mine") {
		t.Fatalf("old codegraph hook kept or comment lost:\n%s", got)
	}
}

// Two codegraph groups added to an event the user already has must both survive the merge.
func TestCodegraphKeepTwoNewGroupsInOneEvent(t *testing.T) {
	before := "{\n  // mine\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"matcher\": \"Bash\", \"hooks\": [{\"type\": \"command\", \"command\": \"/opt/tokless rtk-hook claude\"}]}\n    ]\n  }\n}\n"
	wipe := `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"codegraph hook a"}]},{"matcher":"Grep","hooks":[{"type":"command","command":"codegraph hook b"}]}]}}`
	got := codegraphKeepClaude(t, before, wipe)
	for _, want := range []string{"codegraph hook a", "codegraph hook b", "rtk-hook claude", "// mine"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
}

// codegraphKeepUserConfig on a commented file: a wipe keeps the user's keys, and a
// command array the upgrade changed is replaced, with no old words left.
func TestCodegraphKeepWipeMergesUserConfig(t *testing.T) {
	before := "\uFEFF{\r\n  // user note\r\n  \"theme\": \"dark\", // keep\r\n  \"plugin\": [\"mine@1\"],\r\n  \"mcp\": {\r\n    \"mine\": {\"type\": \"local\"} // mine\r\n  }\r\n}\r\n"
	wipe := `{"theme":"light","plugin":["mine@1","codegraph@1"],"hooks":{"PreToolUse":[{"matcher":"Bash"}]},"mcp":{"codegraph":{"type":"local"}}}`
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(wipe), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := codegraphKeepUserConfig(path, before); err != nil {
		t.Fatalf("codegraphKeepUserConfig: %v", err)
	}
	want := "\uFEFF{\r\n  // user note\r\n  \"theme\": \"dark\", // keep\r\n  \"plugin\": [\"mine@1\", \"codegraph@1\"],\r\n  \"mcp\": {\r\n    \"mine\": {\"type\": \"local\"}, // mine\r\n    \"codegraph\": {\r\n      \"type\": \"local\"\r\n    }\r\n  },\r\n  \"hooks\": {\r\n    \"PreToolUse\": [\r\n      {\r\n        \"matcher\": \"Bash\"\r\n      }\r\n    ]\r\n  }\r\n}\r\n"
	got, _ := os.ReadFile(path)
	if string(got) != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
	// The next install wipes again: the merged file must come back unchanged.
	if err := os.WriteFile(path, []byte(wipe), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := codegraphKeepUserConfig(path, want); err != nil {
		t.Fatalf("second codegraphKeepUserConfig: %v", err)
	}
	if again, _ := os.ReadFile(path); string(again) != want {
		t.Fatalf("second merge drifted:\n%q", again)
	}
}

// codegraphOwnedHook matches codegraph under any extension, so a Windows .cmd or .exe shim is owned too.
func TestCodegraphOwnedHookAnyExtension(t *testing.T) {
	for _, c := range []struct {
		command string
		want    bool
	}{
		{"codegraph prompt-hook", true},
		{"codegraph.exe prompt-hook", true},
		{"codegraph.cmd prompt-hook", true},
		{"/opt/tokless rtk-hook claude", false},
	} {
		hook := util.NewOrderedMap()
		hook.Set("command", c.command)
		if got := codegraphOwnedHook(hook); got != c.want {
			t.Errorf("codegraphOwnedHook(%q) = %v, want %v", c.command, got, c.want)
		}
	}
}

// An upgrade that changes a command array replaces it. The old words must not stay.
func TestCodegraphKeepCommandArrayReplaced(t *testing.T) {
	before := "{\n  // mine\n  \"theme\": \"dark\",\n  \"mcp\": {\n    \"codegraph\": {\"type\": \"local\", \"command\": [\"codegraph\", \"serve\"]}\n  }\n}\n"
	wipe := `{"mcp":{"codegraph":{"type":"local","command":["codegraph","serve","--v2"]}}}`
	path := filepath.Join(t.TempDir(), "opencode.jsonc")
	if err := os.WriteFile(path, []byte(wipe), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := codegraphKeepUserConfig(path, before); err != nil {
		t.Fatalf("codegraphKeepUserConfig: %v", err)
	}
	got, _ := os.ReadFile(path)
	cfg, err := util.ParseJsonc(string(got))
	if err != nil {
		t.Fatal(err)
	}
	mcp, _ := cfg.Get("mcp")
	cg, _ := mcp.(*util.OrderedMap).Get("codegraph")
	cmd, _ := cg.(*util.OrderedMap).Get("command")
	if !util.JSONEqual(cmd, []any{"codegraph", "serve", "--v2"}) || !strings.Contains(string(got), "// mine") {
		t.Fatalf("command %v or comment wrong:\n%s", cmd, got)
	}
}
