package monitor

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// Lease coordinates cooperating local callers. A crash costs at most the TTL.
type Lease struct {
	Owner          string
	Identity       string
	Created, Until time.Time
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func leasePath(root, handle string) string {
	return filepath.Join(root, "monitor", "lease-"+digest(handle)+".json")
}
func ReadLease(root, handle string) (Lease, error) {
	var l Lease
	b, err := os.ReadFile(leasePath(root, handle))
	if os.IsNotExist(err) {
		return l, nil
	}
	if err != nil || json.Unmarshal(b, &l) != nil || l.Owner == "" || l.Identity == "" || l.Until.IsZero() {
		return Lease{}, errors.New("invalid monitor lease")
	}
	return l, nil
}

func Reserve(root, handle, identity, owner string, now time.Time) (Lease, bool, error) {
	if handle == "" || owner == "" || identity == "" {
		return Lease{}, false, errors.New("missing reservation identity")
	}
	path := leasePath(root, handle)
	if err := fsx.PrivateDir(filepath.Dir(path)); err != nil {
		return Lease{}, false, err
	}
	lock, err := registry.Lock(path + ".lock")
	if err != nil {
		return Lease{}, false, err
	}
	defer lock.Release()
	old, err := ReadLease(root, handle)
	if err != nil || old.Until.After(now) {
		return old, false, err
	}
	l := Lease{Owner: digest(owner), Identity: identity, Created: now, Until: now.Add(5 * time.Minute)}
	b, err := json.Marshal(l)
	if err == nil {
		err = fsx.AtomicWrite(path, b)
	}
	return l, err == nil, err
}

func (l Lease) Allows(owner, identity string, now time.Time) bool {
	return owner != "" && l.Owner == digest(owner) && l.Identity == identity && !now.Before(l.Created) && now.Before(l.Until)
}

// ReleaseLease compares the exact reservation under the same lock as Reserve.
// A late verification must never remove a successor, even for the same owner.
func ReleaseLease(root, handle, owner, identity string, expected Lease) (bool, error) {
	if handle == "" || !expected.Allows(owner, identity, time.Now()) {
		return false, nil
	}
	path := leasePath(root, handle)
	lock, err := registry.Lock(path + ".lock")
	if err != nil {
		return false, err
	}
	defer lock.Release()
	current, err := ReadLease(root, handle)
	if err != nil || current != expected || !current.Allows(owner, identity, time.Now()) {
		return false, err
	}
	err = os.Remove(path)
	return err == nil, err
}

// ClaimAttempt persists before sending. An ambiguous send must never be repeated.
func ClaimAttempt(root, dispatch string) error {
	if dispatch == "" {
		return errors.New("empty dispatch")
	}
	dir := filepath.Join(root, "monitor", "attempts")
	if err := fsx.PrivateDir(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, digest(dispatch)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return f.Close()
}

func number(r map[string]any, key string) float64 {
	switch v := r[key].(type) {
	case int:
		return float64(v)
	case float64:
		return v
	}
	return -1
}

// A zero account balance is informational for unmetered models. Explicit
// service refusals and session expiry are checked independently.
func Unmetered(model string) bool { return model == "Glyph Cluster" }

func meteredBalance(r map[string]any) float64 {
	model, _ := r["model"].(string)
	if Unmetered(model) {
		return -1
	}
	return number(r, "credits")
}

// Prefer known, positive capacity, then time remaining and free context.
func Ranked(rows []map[string]any) []map[string]any {
	var eligible []map[string]any
	for _, r := range rows {
		if r["reuse_eligible"] == true && r["status"] == "ready" && meteredBalance(r) != 0 && number(r, "context_used_pct") < 100 {
			eligible = append(eligible, r)
		}
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		a, b := eligible[i], eligible[j]
		if (meteredBalance(a) > 0) != (meteredBalance(b) > 0) {
			return meteredBalance(a) > 0
		}
		for _, k := range []string{"remaining_seconds", "context_free_pct"} {
			x, y := number(a, k), number(b, k)
			if x != y {
				return x > y
			}
		}
		return meteredBalance(a) > meteredBalance(b)
	})
	return eligible
}

func Action(r map[string]any) string {
	if r["dialog_signal"] == true {
		return "stop_and_review"
	}
	if r["screen"] == "expired" || r["status"] == "expired" {
		return "checkpoint"
	}
	if r["screen"] == "credits_exhausted" || meteredBalance(r) == 0 {
		return "check_credits"
	}
	if r["queue_signal"] == true {
		return "wait"
	}
	switch r["status"] {
	case "ready":
		if r["reuse_eligible"] == true {
			return "verify_owner"
		}
		return "check_project"
	case "reserved", "busy", "changed", "queue_signal":
		return "wait"
	case "dispatch_pending":
		return "verify_dispatch"
	case "draft_or_dialog", "folded_draft":
		return "inspect_draft"
	case "retry_prompt":
		return "inspect_retry"
	default:
		return "inspect"
	}
}

// Progress is a diagnostic hint. A quiet clock alone never authorizes input.
func Progress(r map[string]any, since, now time.Time) string {
	last, err := time.Parse(time.RFC3339Nano, fmt.Sprint(r["last_activity_at"]))
	if err != nil || since.IsZero() || since.After(now) || last.After(now) {
		return "unknown"
	}
	fresh := last.After(since)
	if !fresh {
		last = since
	}
	if fresh && r["state"] == "idle" && r["state_reason"] == "turn-finished" {
		return "turn_finished"
	}
	if now.Sub(last) < 2*time.Minute && fresh && r["state"] == "working" && r["screen"] == "busy" {
		return "working"
	}
	if r["child_active"] == true {
		return "process_active"
	}
	if now.Sub(last) >= 5*time.Minute {
		return "possible_stall"
	}
	if now.Sub(last) >= 2*time.Minute {
		return "inspect_process"
	}
	return "unconfirmed"
}
