package commands

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestCachedProbeDedupesConcurrent(t *testing.T) {
	var probes sync.Map
	var calls atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := cachedProbe(&probes, "k", func() string {
				calls.Add(1)
				return "detail"
			}); got != "detail" {
				t.Errorf("got %q", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("probe executed %d times, want 1", calls.Load())
	}
}
