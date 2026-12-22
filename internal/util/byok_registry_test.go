package util

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpsertBYOKRouteFailsClosedOnUnreadableRegistry(t *testing.T) {
	if IsWin || os.Geteuid() == 0 {
		t.Skip("file modes do not block reads here")
	}
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	if err := SaveBYOKRoutes([]BYOKRoute{
		{ID: "route-a", Token: "token-a", Protocol: "openai-chat", Upstream: "https://api.example.com"},
		{ID: "route-b", Token: "token-b", Protocol: "openai-chat", Upstream: "https://api.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	path := byokRoutesPath()
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := UpsertBYOKRoute("route-c", "openai-chat", "https://api.example.com"); err == nil {
		t.Error("UpsertBYOKRoute on unreadable registry = nil error, want fail-closed")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if routes, err := ReadBYOKRoutes(); err != nil || len(routes) != 2 {
		t.Fatalf("routes after failed upsert = %v, %v, want both kept", routes, err)
	}
}

func TestBYOKRegistryLockExcludesSecondAcquisition(t *testing.T) {
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	prev := byokRegistryLockTimeout
	byokRegistryLockTimeout = 300 * time.Millisecond
	t.Cleanup(func() { byokRegistryLockTimeout = prev })

	acquired := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- withBYOKRegistryLock(func() error {
			close(acquired)
			<-release
			return nil
		})
	}()
	<-acquired
	// A long-held lock must not look stale.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(HeadroomPathsResolved().Root, "byok.routes.lock"), old, old); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := withBYOKRegistryLock(func() error { return nil })
	if err == nil {
		t.Fatal("second withBYOKRegistryLock = nil error while held, want lock timeout")
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("second acquisition failed after %v, want it to wait for the timeout", elapsed)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := withBYOKRegistryLock(func() error { return nil }); err != nil {
		t.Fatalf("acquisition after release: %v", err)
	}
}
