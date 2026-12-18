package tools

import (
	"strings"
	"testing"
)

func TestRTKLocationFor(t *testing.T) {
	for _, id := range []string{"amp", "zcode", "dsh", "claude", "opencode", "opencode2", "codex", "cursor", "antigravity", "copilot", "droid", "pi", "omp", "kilo", "cline", "grok"} {
		path, label := RTKLocationFor(id)
		if path == "" || label == "" {
			t.Errorf("RTKLocationFor(%q) = (%q, %q), want location", id, path, label)
		}
	}
	if path, label := RTKLocationFor("kimi"); path != "" || label != "" {
		t.Fatalf("RTKLocationFor(kimi) = (%q, %q), want empty location", path, label)
	}
}

// The JS spawn timeout must outlast tokless's own rtk bounds (3s probe + 5s
// rewrite) so tokless, not the host, kills a hung rtk.
func TestRtkPluginsBoundRewrite(t *testing.T) {
	for name, src := range map[string]string{"opencode": openCodeRtkPlugin, "opencode2": openCodeRtkV2Plugin, "amp": ampRtkPlugin, "pi": piRtkExtension, "omp": ompRtkExtension} {
		if !strings.Contains(src, "timeout: 10000") {
			t.Errorf("%s rtk plugin lacks the 10s spawn timeout", name)
		}
	}
}
