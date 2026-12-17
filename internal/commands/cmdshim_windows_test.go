package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareCmdShimSpacedPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sp ace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "shim.cmd")
	if err := os.WriteFile(shim, []byte("@echo ARGS:%*\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdPath, err := exec.LookPath("cmd")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.Command(cmdPath, "/c", shim, "a b")
	prepareCmdShim(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shim spawn: %v (%s)", err, out)
	}
	if !strings.Contains(string(out), `ARGS:"a b"`) {
		t.Fatalf("unexpected output %q", out)
	}
}
