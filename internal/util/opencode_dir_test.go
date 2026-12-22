package util

import (
	"path/filepath"
	"testing"
)

func TestOpencodeConfigDirIgnoresInheritedV2Dir(t *testing.T) {
	home := t.TempDir()
	SetHomeOverride(home)
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("OPENCODE_CONFIG_DIR_V2", "")

	v1, v2 := filepath.Join(home, ".config", "opencode"), filepath.Join(home, "x", "opencode2")
	t.Setenv("OPENCODE_CONFIG_DIR", v2)
	if got := opencodeConfigDir(); got != v1 {
		t.Errorf("v1 dir = %q, want %q", got, v1)
	}
	if got := opencodeConfigDirV2(); got != v2 {
		t.Errorf("v2 dir = %q, want %q", got, v2)
	}
	t.Setenv("OPENCODE_CONFIG_DIR", filepath.Join(home, "custom"))
	if got := opencodeConfigDir(); got != filepath.Join(home, "custom") {
		t.Errorf("custom v1 dir = %q", got)
	}
}
