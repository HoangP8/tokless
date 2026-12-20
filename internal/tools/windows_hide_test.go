package tools

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

// childProcessCall matches each Node child_process call a generated plugin makes.
// The leading class excludes member calls like pi.exec( (host API, no
// windowsHide option) while matching bare or destructured child_process fns.
var childProcessCall = regexp.MustCompile(`(^|[^\w.])(spawn|spawnSync|exec|execSync|execFile|execFileSync|fork)\(`)

// TestPluginSpawnsHideWindowsConsole guards issue #70: every console child must set windowsHide.
func TestPluginSpawnsHideWindowsConsole(t *testing.T) {
	prev := util.IsWin
	util.IsWin = true
	t.Cleanup(func() { util.IsWin = prev })
	templates := map[string]string{
		"omp rtk":              ompRtkExtension,
		"opencode rtk":         openCodeRtkPlugin,
		"opencode2 rtk":        openCodeRtkV2Plugin,
		"amp rtk":              ampRtkPlugin,
		"cline rtk":            clineRtkHookScript(`C:\tokless.exe`),
		"pi projectmem":        piProjectmemExtension,
		"kilo projectmem":      kiloProjectmemPlugin,
		"opencode2 projectmem": openCodeProjectmemV2Plugin,
	}
	for name, src := range templates {
		calls := 0
		for _, line := range strings.Split(src, "\n") {
			if !childProcessCall.MatchString(line) {
				continue
			}
			calls++
			if !strings.Contains(line, "windowsHide: true") {
				t.Errorf("%s: child_process call without windowsHide: %s", name, strings.TrimSpace(line))
			}
		}
		if calls == 0 {
			t.Errorf("%s: no child_process call found", name)
		}
	}
	// Kilo and Pi templates spawn through host APIs (Bun $ shell, pi.exec)
	// that take no windowsHide option; the host owns console allocation.
	// Guard them anyway: they must keep using the host API, and any future
	// raw child_process call must set windowsHide like the templates above.
	hostTemplates := map[string]struct {
		src    string
		marker string
	}{
		"kilo rtk":        {kiloRtkPluginSource(`C:\rtk.exe`), "${rtk} rtk-rewrite"},
		"pi rtk":          {fmt.Sprintf(piRtkExtension, `"C:\\tokless.exe"`), "pi.exec(TOKLESS_BIN"},
		"pi codegraph":    {piCodegraphIndexSource(`C:\tokless.exe`), "pi.exec(TOKLESS"},
		"kilo projectmem": {kiloProjectmemPlugin, "windowsHide: true"},
	}
	for name, tmpl := range hostTemplates {
		if !strings.Contains(tmpl.src, tmpl.marker) {
			t.Errorf("%s: host spawn marker %q missing; re-check windowsHide coverage", name, tmpl.marker)
		}
		for _, line := range strings.Split(tmpl.src, "\n") {
			if childProcessCall.MatchString(line) && !strings.Contains(line, "windowsHide: true") {
				t.Errorf("%s: child_process call without windowsHide: %s", name, strings.TrimSpace(line))
			}
		}
	}
}
