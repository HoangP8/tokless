package tools

import (
	"testing"

	"github.com/HoangP8/tokless/internal/util"
)

func TestBunOnlyUnixFollowsBunFallback(t *testing.T) {
	orig := util.BunFallback
	defer func() { util.BunFallback = orig }()
	util.BunFallback = func() string { return "" }
	if bunOnlyUnix() {
		t.Fatal("bunOnlyUnix true although Node resolves")
	}
	util.BunFallback = func() string { return "/fake/bun" }
	if got, want := bunOnlyUnix(), !util.IsWin; got != want {
		t.Fatalf("bunOnlyUnix = %v, want %v", got, want)
	}
}
