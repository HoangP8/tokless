package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWhichPathextFiltering(t *testing.T) {
	origIsWin := IsWin
	defer func() { IsWin = origIsWin }()
	IsWin = true
	dir := t.TempDir()
	for _, n := range []string{"tool.ps1", "tool.exe", "other.cmd"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATHEXT", ".PS1; .EXE; .CMD;.BAT")
	t.Setenv("PATH", `"`+dir+`";C:\nonexistent`)
	if got, want := Which("tool"), filepath.Join(dir, "tool.exe"); !strings.EqualFold(got, want) {
		t.Fatalf("Which(tool) = %q, want %q (.ps1 must be skipped, quoted PATH entry honoured)", got, want)
	}
	if got, want := Which("tool.exe"), filepath.Join(dir, "tool.exe"); !strings.EqualFold(got, want) {
		t.Fatalf("Which(tool.exe) = %q, want %q (no double extension)", got, want)
	}
	if got, want := Which("other"), filepath.Join(dir, "other.cmd"); !strings.EqualFold(got, want) {
		t.Fatalf("Which(other) = %q, want %q", got, want)
	}
	if got := FindBinary("tool.exe", []string{dir}); got != filepath.Join(dir, "tool.exe") {
		t.Fatalf("FindBinary(tool.exe) = %q", got)
	}
}
