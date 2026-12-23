package headroom

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestRestartOutdatedBYOKGatewayAfterUpdate(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TOKLESS_BYOK_PROXY_PORT", strconv.Itoa(freePort(t)))
	exe := filepath.Join(bin, "tokless")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	oldVersion := util.Version
	t.Cleanup(func() {
		_ = StopBYOKGateway()
		util.Version = oldVersion
		activeBYOKRoutes.Store(nil)
	})
	install := func(version string) {
		t.Helper()
		next := exe + ".new"
		build := exec.Command("go", "build", "-ldflags", "-X github.com/HoangP8/tokless/internal/util.Version="+version, "-o", next, "../../cmd/tokless")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", version, err, out)
		}
		// Windows cannot overwrite a running binary, so the updater moves it aside first.
		if runtime.GOOS == "windows" && util.Exists(exe) {
			if err := os.Rename(exe, exe+".old"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Rename(next, exe); err != nil {
			t.Fatal(err)
		}
		util.Version = version
	}
	running := func() byokGatewayOwnership {
		t.Helper()
		record, live := byokGatewayOwnerLive()
		if !live {
			t.Fatal("no live gateway owned by tokless")
		}
		return record
	}

	install("1.0.0")
	token, err := util.NewRoutingToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveBYOKRoutes([]BYOKRoute{{ID: "route", Token: token, Protocol: "openai-chat", Upstream: "http://127.0.0.1:1"}}); err != nil {
		t.Fatal(err)
	}
	if err := RestartOutdatedBYOKGateway(); err != nil || byokGatewayLive() {
		t.Fatalf("restart with no gateway running: %v, live = %v", err, byokGatewayLive())
	}
	if err := StartBYOKGateway(); err != nil {
		log, _ := os.ReadFile(byokGatewayLogPath())
		t.Fatalf("%v\n%s", err, log)
	}
	old := running()

	install("1.0.1")
	routes := activeBYOKRoutes.Load().items
	if err := SaveBYOKRoutes(nil); err != nil {
		t.Fatal(err)
	}
	if err := RestartOutdatedBYOKGateway(); err != nil || running().PID != old.PID {
		t.Fatalf("restart with no routes: %v", err)
	}
	if err := SaveBYOKRoutes([]BYOKRoute{routes["route"]}); err != nil {
		t.Fatal(err)
	}
	if err := RestartOutdatedBYOKGateway(); err != nil {
		t.Fatal(err)
	}
	updated := running()
	if updated.PID == old.PID || updated.Version != "1.0.1" {
		t.Fatalf("gateway after update = %+v, before = %+v", updated, old)
	}

	for _, version := range []string{"1.0.1", "1.0.0"} {
		util.Version = version
		if err := StartBYOKGateway(); err != nil {
			t.Fatal(err)
		}
		if got := running(); got.PID != updated.PID {
			t.Fatalf("tokless %s replaced gateway 1.0.1", version)
		}
	}
}
