package credits

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DefaultTTL is how long a cached balance stays fresh.
const DefaultTTL = 60 * time.Second

// Entry is one account's cached balance. It never contains a token.
type Entry struct {
	Snapshot *Snapshot `json:"snapshot"`
	// Status is the outcome of the fetch that produced this entry.
	Status Status `json:"status"`
}

// Cache is the on-disk balance cache at <home>/cache/credits.json.
type Cache struct {
	Path string
}

// NewCache returns a cache rooted at home.
func NewCache(home string) *Cache {
	return &Cache{Path: filepath.Join(home, "cache", "credits.json")}
}

type cacheFile struct {
	Accounts map[string]Entry `json:"accounts"`
}

// Load reads the cache, returning an empty set when the file is absent or
// unreadable. A corrupt cache is not an error: it is simply rebuilt.
func (c *Cache) Load() map[string]Entry {
	data, err := os.ReadFile(c.Path)
	if err != nil {
		return map[string]Entry{}
	}
	var file cacheFile
	if err := json.Unmarshal(data, &file); err != nil || file.Accounts == nil {
		return map[string]Entry{}
	}
	return file.Accounts
}

// Get returns the cached entry for key and whether it is still fresh.
func (c *Cache) Get(key string, ttl time.Duration) (Entry, bool, bool) {
	entry, ok := c.Load()[key]
	if !ok {
		return Entry{}, false, false
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	fresh := entry.Snapshot != nil && time.Since(entry.Snapshot.FetchedAt) < ttl
	return entry, true, fresh
}

// putLocks serialises read-modify-write per cache file: `list` fetches
// balances in parallel and unsynchronised Puts would drop each other's entries.
var putLocks sync.Map // path -> *sync.Mutex

// Put stores entry for key, preserving the rest of the cache.
func (c *Cache) Put(key string, entry Entry) error {
	mu, _ := putLocks.LoadOrStore(c.Path, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	accounts := c.Load()
	accounts[key] = entry
	return c.save(accounts)
}

func (c *Cache) save(accounts map[string]Entry) error {
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cacheFile{Accounts: accounts}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(c.Path), ".tmp-credits-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		if !errors.Is(err, fs.ErrPermission) {
			return err
		}
	}
	return os.Rename(name, c.Path)
}
