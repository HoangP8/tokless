package util

import "testing"

func TestIsToklessCommand(t *testing.T) {
	for _, cmd := range []string{
		"tokless rtk-hook claude",
		"/tmp/x/my dir(2)/tokless rtk-hook claude",
		`"/home/u/John Doe/tokless-linux-x64" rtk-hook claude`,
		"/home/u/My Tools/tokless rtk-hook claude",
		`C:\Program Files\tokless\tokless.exe rtk-hook claude`,
	} {
		if !IsToklessCommand(cmd, "rtk-hook", "claude") {
			t.Errorf("IsToklessCommand(%q) = false, want true", cmd)
		}
	}
	for _, cmd := range []string{
		"/opt/acme/bin/tokless-wrapper rtk-hook claude",
		"/usr/bin/env tokless rtk-hook claude",
		"/usr/bin/env /usr/local/bin/tokless rtk-hook claude",
		"nice -n 5 /x/tokless rtk-hook claude",
		"/opt/wrap.sh /x/tokless rtk-hook claude",
		"timeout 5 ./tokless rtk-hook claude",
		`C:\Windows\env.exe C:\tokless.exe rtk-hook claude`,
		"tokless rtk-hook claude --extra",
		"tokless rtk-hook",
		"",
	} {
		if IsToklessCommand(cmd, "rtk-hook", "claude") {
			t.Errorf("IsToklessCommand(%q) = true, want false", cmd)
		}
	}
}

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
