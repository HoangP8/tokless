package util

import "testing"

func TestPersistedToklessCommand(t *testing.T) {
	origIsWin := IsWin
	defer func() { IsWin = origIsWin }()

	IsWin = true
	if got := PersistedToklessCommand("", "rtk-hook", "droid"); got != "" {
		t.Fatalf("empty executable produced %q", got)
	}
	if got, want := PersistedToklessCommand(`C:\Users\user\tokless.exe`, "rtk-hook", "droid"), "C:/Users/user/tokless.exe rtk-hook droid"; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
	if got := PersistedToklessCommand(`C:\Program Files\tokless\tokless.exe`, "rtk-hook", "droid"); got != `"C:/Program Files/tokless/tokless.exe" rtk-hook droid` {
		t.Fatalf("spaced command = %q", got)
	}

	IsWin = false
	if got, want := PersistedToklessCommand(`/opt/tokless`, "rtk-hook", "droid"), "/opt/tokless rtk-hook droid"; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestPersistedToklessCommandMetachars(t *testing.T) {
	origIsWin := IsWin
	defer func() { IsWin = origIsWin }()
	IsWin = true
	cases := map[string]string{
		`C:\Users\A&B\tokless.exe`:        `"C:/Users/A&B/tokless.exe" rtk-hook claude`,
		`C:\Users\a^b\tokless.exe`:        `"C:/Users/a^b/tokless.exe" rtk-hook claude`,
		`C:\Users\a(b)\tokless.exe`:       `"C:/Users/a(b)/tokless.exe" rtk-hook claude`,
		`C:\Users\%PATH%\tokless.exe`:     `"C:/Users/%PATH%/tokless.exe" rtk-hook claude`,
		"C:\\Users\\a$b\\tokless.exe":     `"C:/Users/a\$b/tokless.exe" rtk-hook claude`,
		"C:\\Users\\O'Brien\\tokless.exe": `"C:/Users/O'Brien/tokless.exe" rtk-hook claude`,
	}
	for exe, want := range cases {
		if got := PersistedToklessCommand(exe, "rtk-hook", "claude"); got != want {
			t.Fatalf("%s: got %q want %q", exe, got, want)
		}
	}
	// SplitCommand round-trip keeps managed-hook detection working,
	// including the \$ and \` escapes quotePersisted emits.
	for exe, want := range map[string]string{
		`C:\Users\A&B\tokless.exe`:    "C:/Users/A&B/tokless.exe",
		`C:\Users\a$b\tokless.exe`:    "C:/Users/a$b/tokless.exe",
		"C:\\Users\\a`b\\tokless.exe": "C:/Users/a`b/tokless.exe",
	} {
		fields := SplitCommand(PersistedToklessCommand(exe, "rtk-hook", "claude"))
		if len(fields) != 3 || fields[0] != want {
			t.Fatalf("round-trip %s: fields = %q, want first %q", exe, fields, want)
		}
	}
	IsWin = false
	if got, want := PersistedToklessCommand(`/home/a&b/tokless`, "rtk-hook", "claude"), `'/home/a&b/tokless' rtk-hook claude`; got != want {
		t.Fatalf("posix metachar: got %q want %q", got, want)
	}
	for _, exe := range []string{"/home/O'Brien/tokless", "/home/a (b)/tokless", "/home/100%/tokless", "/home/a^b c/tokless", `/home/a"$b/tokless`} {
		if fields := SplitCommand(PersistedToklessCommand(exe, "rtk-hook", "claude")); len(fields) != 3 || fields[0] != exe {
			t.Fatalf("posix round-trip %s: fields = %q", exe, fields)
		}
	}
}

func TestBatchEscape(t *testing.T) {
	if got, want := BatchEscape(`C:\a%b%%c\tokless.exe`), `C:\a%%b%%%%c\tokless.exe`; got != want {
		t.Fatalf("BatchEscape = %q, want %q", got, want)
	}
}
