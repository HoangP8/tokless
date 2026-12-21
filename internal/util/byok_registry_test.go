package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Upsert must fail closed when the registry exists but cannot be read:
// treating the read error as an empty registry and persisting would
// overwrite every existing route with the single upserted one.
func TestUpsertBYOKRouteFailsClosedOnUnreadableRegistry(t *testing.T) {
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	if err := SaveBYOKRoutes([]BYOKRoute{
		{ID: "route-a", Token: "token-a", Protocol: "openai-chat", Upstream: "https://api.example.com"},
		{ID: "route-b", Token: "token-b", Protocol: "openai-chat", Upstream: "https://api.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	// Replace the registry with a directory: ReadFile fails with a
	// non-NotExist error even when tests run as root (chmod would not).
	path := byokRoutesPath()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := UpsertBYOKRoute("route-c", "openai-chat", "https://api.example.com"); err == nil {
		t.Fatal("UpsertBYOKRoute on unreadable registry = nil error, want fail-closed")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("registry path after failed upsert: info=%v err=%v, want untouched directory", info, err)
	}
}

// A missing registry is the one read error upsert may treat as empty.
func TestUpsertBYOKRouteMissingRegistryCreates(t *testing.T) {
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	route, _, err := UpsertBYOKRoute("route-a", "openai-chat", "https://api.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if route.ID != "route-a" {
		t.Fatalf("upserted route = %q, want route-a", route.ID)
	}
	routes, err := ReadBYOKRoutes()
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 1 || routes[0].ID != "route-a" {
		t.Fatalf("registry = %+v, want only route-a", routes)
	}
}

// The registry lock is an OS file lock: a second holder must wait and
// then fail closed on timeout, never steal the lock file.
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

// A stale token file left by the old lock implementation (old mtime,
// dead PID) must not be removed or treated as stealable: the OS lock on
// it is free, acquisition proceeds, and the file is left in place.
func TestBYOKRegistryLockIgnoresStaleTokenFile(t *testing.T) {
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	root := HeadroomPathsResolved().Root
	if err := EnsureDir(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "byok.routes.lock")
	if err := os.WriteFile(path, []byte("999999:stale-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	ran := false
	if err := withBYOKRegistryLock(func() error { ran = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Fatal("locked function did not run")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("lock file after release: %v, want left in place", err)
	}
	if !strings.Contains(string(raw), "stale-token") {
		t.Fatalf("lock file content = %q, want stale token untouched", raw)
	}
}
