package credits

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// list fetches balances in parallel; every Put must survive.
func TestCache_ConcurrentPutsKeepEveryEntry(t *testing.T) {
	c := NewCache(t.TempDir())
	const n = 12
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v := float64(i)
			entry := Entry{Snapshot: &Snapshot{Available: true, Balance: &v, FetchedAt: time.Now()}, Status: StatusOK}
			if err := c.Put(fmt.Sprintf("key-%d", i), entry); err != nil {
				t.Errorf("put %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if got := len(c.Load()); got != n {
		t.Fatalf("expected %d cached entries, got %d (lost updates)", n, got)
	}
}
