package util

import "testing"

func TestIsToklessBinary(t *testing.T) {
	for _, name := range []string{
		"tokless", "tokless.exe", "tokless.cmd", "/usr/local/bin/tokless", `C:\bin\tokless.exe`,
		"tokless-linux-x64", "tokless-linux-arm64", "tokless-darwin-x64", "tokless-darwin-arm64",
		"tokless-windows-x64.exe", "tokless_linux_amd64", "/tmp/TOKLESS-linux-x64",
	} {
		if !IsToklessBinary(name) {
			t.Errorf("IsToklessBinary(%q) = false, want true", name)
		}
	}
	for _, name := range []string{
		"", "tokless-wrapper", "tokless-final", "my-tokless", "tokless-plan9-amd64", "tokless-linux-x64-old",
	} {
		if IsToklessBinary(name) {
			t.Errorf("IsToklessBinary(%q) = true, want false", name)
		}
	}
}
