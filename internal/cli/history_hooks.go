package cli

import (
	"fmt"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// historyPreRun prepares the profile before Freebuff starts: in sync mode it
// pulls the shared chats in, and when fresh traces are enabled it strips the
// trace id of chats owned by another account so the SDK starts a new trace.
func historyPreRun(mgr *registry.Manager, acc *registry.Account) error {
	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return err
	}
	if cfg.Mode() == config.HistoryOff {
		return nil
	}

	layout := history.Layout{Home: mgr.Root}
	profile := history.Profile{Key: acc.Key, Dir: acc.ConfigDir}

	if cfg.FreshTraceEnabled() {
		if _, err := layout.FreshTraceFor(acc.Key); err != nil {
			return fmt.Errorf("preparing fresh trace: %w", err)
		}
	}
	if err := layout.SyncIn(profile); err != nil {
		return fmt.Errorf("syncing shared history in: %w", err)
	}
	return nil
}

// historyPostRun merges the session's prompt history back into the shared store
// and records which chats this account touched.
func historyPostRun(mgr *registry.Manager, acc *registry.Account, since time.Time) error {
	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return err
	}
	if cfg.Mode() == config.HistoryOff {
		return nil
	}

	layout := history.Layout{Home: mgr.Root}
	profile := history.Profile{Key: acc.Key, Dir: acc.ConfigDir}

	if err := layout.SyncOut(profile); err != nil {
		return fmt.Errorf("syncing shared history out: %w", err)
	}
	if _, err := layout.RecordOwners(acc.Key, since); err != nil {
		return fmt.Errorf("recording chat owners: %w", err)
	}
	return nil
}

// historyAdoptProfile adds a newly registered account to an enabled shared
// store so it immediately sees existing chats (design D2).
func historyAdoptProfile(mgr *registry.Manager, acc registry.Account) error {
	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return err
	}
	if cfg.Mode() == config.HistoryOff {
		return nil
	}
	return history.Layout{Home: mgr.Root}.Adopt(history.Profile{Key: acc.Key, Dir: acc.ConfigDir})
}
