package runs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotDoesNotPrune(t *testing.T) {
	store := NewStoreAt(t.TempDir())
	if err := store.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(store.dir(), "0.json")
	if err := os.WriteFile(stale, []byte(`{"pid":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.Snapshot(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatal(err)
	}
}
