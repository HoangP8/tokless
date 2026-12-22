package util

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestManualRtkTarball(t *testing.T) {
	if os.Getenv("TOKLESS_MANUAL_RTK") != "1" {
		t.Skip("manual: TOKLESS_MANUAL_RTK=1")
	}
	bin := filepath.Join(t.TempDir(), "bin", "rtk")
	if err := InstallReleaseBinary("https://github.com/rtk-ai/rtk/releases/latest/download/", "rtk-x86_64-unknown-linux-musl.tar.gz", bin); err != nil {
		t.Fatalf("install: %v", err)
	}
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		t.Fatalf("rtk --version: %v", err)
	}
	t.Logf("rtk %s", out)
}
