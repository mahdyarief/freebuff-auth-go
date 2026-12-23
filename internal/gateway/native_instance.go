package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// nativeInstanceFile maps an account key to the cli: instance its session is
// bound to. The free relay allows one instance-bound session per account, so
// the instance must survive between processes to resume that session instead
// of starting a second one (which the server refuses as purchase_in_use).
const nativeInstanceFile = "native-instances.json"

// nativeInstanceFor returns the persisted instance for key, creating and
// saving one on first use. Any read or write failure falls back to this
// process's instance; persistence is best effort, not a correctness gate.
func nativeInstanceFor(home, key string) string {
	fallback := "cli:" + nativeClientID()
	if home == "" || key == "" {
		return fallback
	}
	path := filepath.Join(home, nativeInstanceFile)
	lock, err := registry.Lock(path + ".lock")
	if err != nil {
		return fallback
	}
	defer lock.Release()

	instances := map[string]string{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &instances)
	}
	if inst := instances[key]; nativeValidInstance(inst) {
		return inst
	}
	inst := newNativeInstance()
	if inst == "" {
		return fallback
	}
	instances[key] = inst
	raw, err := json.Marshal(instances)
	if err != nil {
		return inst
	}
	if err := fsx.AtomicWrite(path, raw); err != nil {
		return inst
	}
	return inst
}

// newNativeInstance mints a fresh cli: instance for one account.
func newNativeInstance() string {
	id := newNativeUUIDv4()
	if id == "" {
		return ""
	}
	return "cli:" + id
}

func nativeValidInstance(inst string) bool {
	if !strings.HasPrefix(inst, "cli:") || len(inst) <= len("cli:") || len(inst) > 64 {
		return false
	}
	for _, r := range inst {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}
	return true
}
