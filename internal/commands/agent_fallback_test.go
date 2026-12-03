package commands

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/HoangP8/tokless/internal/agents"
	"github.com/HoangP8/tokless/internal/core"
	"github.com/HoangP8/tokless/internal/tools"
	"github.com/HoangP8/tokless/internal/util"
)

// fallbackHome isolates HOME and PATH, with one opencode binary per version.
func fallbackHome(t *testing.T, versions ...string) {
	t.Helper()
	agents.Register()
	tools.Register()
	withSelHome(t)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OPENCODE_CONFIG_DIR_V2", "")
	path := t.TempDir()
	for _, version := range versions {
		dir := t.TempDir()
		// With both installed, v2 is named opencode2 so PATH lookup finds each.
		bin, script := filepath.Join(dir, "opencode"), "#!/bin/sh\necho "+version+"\n"
		if version[0] == '2' && len(versions) > 1 {
			bin += "2"
		}
		if util.IsWin {
			bin, script = bin+".bat", "@echo off\r\necho "+version+"\r\n"
		}
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		path += string(os.PathListSeparator) + dir
	}
	t.Setenv("PATH", path)
}

func TestResolveAgentFallbacks(t *testing.T) {
	agents.Register()
	cases := []struct {
		name                       string
		requested, installed, want []string
		notices                    int
	}{
		{"v2 only", []string{"opencode"}, []string{"opencode2"}, []string{"opencode2"}, 1},
		{"v1 only", []string{"opencode"}, []string{"opencode"}, []string{"opencode"}, 0},
		{"both installed", []string{"opencode"}, []string{"opencode", "opencode2"}, []string{"opencode"}, 0},
		{"none installed", []string{"opencode"}, nil, []string{"opencode"}, 0},
		{"no reverse fallback", []string{"opencode2"}, []string{"opencode"}, []string{"opencode2"}, 0},
		{"both requested", []string{"opencode2", "opencode"}, []string{"opencode2"}, []string{"opencode2", "opencode"}, 0},
		{"duplicates", []string{"claude", "opencode", "opencode", "claude"}, []string{"claude", "opencode2"}, []string{"claude", "opencode2"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			notices := 0
			got := resolveAgentFallbacks(tc.requested, func(id string) bool { return contains(tc.installed, id) }, func(string) { notices++ })
			if !reflect.DeepEqual(got, tc.want) || notices != tc.notices {
				t.Fatalf("got %v with %d notices, want %v with %d", got, notices, tc.want, tc.notices)
			}
		})
	}
}

func TestAgentFallbackTargetsRegistered(t *testing.T) {
	agents.Register()
	for _, a := range core.ListAgents() {
		if a.FallbackAgentID != "" && (a.FallbackAgentID == a.ID || core.GetAgent(a.FallbackAgentID) == nil) {
			t.Errorf("%s has invalid fallback %q", a.ID, a.FallbackAgentID)
		}
	}
}

func TestInitFallsBackToOpenCodeV2(t *testing.T) {
	fallbackHome(t, "2.4.4")
	t.Setenv("TOKLESS_TEST", "1")
	t.Setenv("TOKLESS_INSTALLER_RUN", "1")
	opts := InitOptions{Agents: []string{"opencode"}, Tools: []string{"principles"}}
	wired := func() bool {
		r := core.GetTool("principles").VerifyFor["opencode2"]()
		return r != nil && *r
	}
	if code := RunInit(opts); code != 0 || !wired() {
		t.Fatalf("init: code %d, wired %v", code, wired())
	}
}

func TestPickAgentsFallsBackToOpenCodeV2(t *testing.T) {
	agents.Register()
	got := pickAgents(InitOptions{Agents: []string{"opencode"}}, []string{"opencode2"}, "Disabled")
	if !reflect.DeepEqual(got, []string{"opencode2"}) {
		t.Fatalf("got %v, want [opencode2]", got)
	}
}

func TestPickAgentsDedupes(t *testing.T) {
	agents.Register()
	got := pickAgents(InitOptions{Agents: []string{"claude", "claude"}}, []string{"claude", "codex"}, "Disabled")
	if !reflect.DeepEqual(got, []string{"claude"}) {
		t.Fatalf("got %v, want [claude]", got)
	}
}
