package util

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func seedTwoEntryCache(t *testing.T) {
	t.Helper()
	SetHomeOverride(t.TempDir())
	t.Cleanup(func() { SetHomeOverride("") })
	t.Setenv("TOKLESS_TEST", "")
	orig := latestFetcher
	t.Cleanup(func() { latestFetcher = orig })
	latestFetcher = func(id string) *string {
		switch id {
		case "aa":
			return strp("1.0.0")
		case "bb":
			return strp("2.0.0")
		}
		return nil
	}
	got := cachedLatestFor(true, []string{"aa", "bb"})
	if got["aa"] == nil || got["bb"] == nil {
		t.Fatalf("seed failed: %v", got)
	}
}

func readCacheFile(t *testing.T) cacheShape {
	t.Helper()
	b, err := os.ReadFile(cachePath())
	if err != nil {
		t.Fatal(err)
	}
	var shape cacheShape
	if err := json.Unmarshal(b, &shape); err != nil {
		t.Fatal(err)
	}
	return shape
}

func writeCacheFile(t *testing.T, shape cacheShape) {
	t.Helper()
	b, _ := json.Marshal(shape)
	if err := os.WriteFile(cachePath(), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// One entry expiring must not drag a still-fresh entry into a refetch,
// and the fresh entry's timestamp must survive the other entry's
// successful refresh unchanged (no TTL laundering).
func TestVersionsCachePerEntryTTL(t *testing.T) {
	seedTwoEntryCache(t)
	shape := readCacheFile(t)
	old := time.Now().Add(-2 * cacheTTL).UnixMilli()
	shape.EntryTs["aa"] = old
	bbTs := shape.EntryTs["bb"]
	writeCacheFile(t, shape)

	orig := latestFetcher
	t.Cleanup(func() { latestFetcher = orig })
	latestFetcher = func(id string) *string {
		if id == "bb" {
			t.Fatal("fresh entry bb was refetched")
		}
		if id == "aa" {
			return strp("1.1.0")
		}
		return nil
	}
	got := cachedLatestFor(false, []string{"aa", "bb"})
	if got["aa"] == nil || *got["aa"] != "1.1.0" {
		t.Fatalf("expired aa = %v, want refetched 1.1.0", got["aa"])
	}
	if got["bb"] == nil || *got["bb"] != "2.0.0" {
		t.Fatalf("fresh bb = %v, want cached 2.0.0", got["bb"])
	}
	after := readCacheFile(t)
	if after.EntryTs["bb"] != bbTs {
		t.Fatalf("bb timestamp laundered: %d -> %d", bbTs, after.EntryTs["bb"])
	}
	if after.EntryTs["aa"] <= old {
		t.Fatalf("aa timestamp not refreshed: %d", after.EntryTs["aa"])
	}
}

// A forced refresh where every fetch fails must not re-stamp entries:
// the stale entry stays expired so the next read retries.
func TestVersionsCacheAllFailForcedRefreshKeepsOldTimestamp(t *testing.T) {
	seedTwoEntryCache(t)
	shape := readCacheFile(t)
	old := time.Now().Add(-2 * cacheTTL).UnixMilli()
	shape.EntryTs["aa"] = old
	writeCacheFile(t, shape)

	orig := latestFetcher
	t.Cleanup(func() { latestFetcher = orig })
	latestFetcher = func(id string) *string { return nil }
	got := cachedLatestFor(true, []string{"aa"})
	if got["aa"] == nil || *got["aa"] != "1.0.0" {
		t.Fatalf("stale fallback lost: %v", got["aa"])
	}
	after := readCacheFile(t)
	if after.EntryTs["aa"] != old {
		t.Fatalf("all-fail forced refresh re-stamped aa: %d -> %d", old, after.EntryTs["aa"])
	}
}
