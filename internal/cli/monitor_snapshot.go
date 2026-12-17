package cli

import (
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
	"github.com/mahdyarief/freebuff-auth-go/internal/monitor/orca"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// Keep account names, chat IDs and auth material out of every monitor projection.
func monitorSessions() ([]monitor.Session, error) {
	mgr, err := registry.FromEnv()
	if err != nil {
		return nil, err
	}
	records, err := runs.NewStoreAt(mgr.Root).Snapshot()
	if err != nil {
		return nil, err
	}
	state, err := registry.ReadState(mgr.RegistryPath())
	if err != nil {
		return nil, err
	}
	var local []runs.RunRecord
	for _, r := range records {
		if r.Owner != runs.OwnerGateway {
			local = append(local, r)
		}
	}
	balances := credits.NewCache(mgr.Root).Load()
	acts := sessionActivity(&state, local)
	out := make([]monitor.Session, 0, len(records))
	for _, r := range records {
		s := monitor.Session{PID: r.PID, CWD: r.CWD, Started: r.StartedAt, Model: r.Model, Expires: r.ExpiresAt}
		if e := balances[r.AccountKey]; e.Status == credits.StatusOK && e.Snapshot != nil && !e.Snapshot.QuotaExempt {
			if age := time.Since(e.Snapshot.FetchedAt); age >= 0 && age <= credits.DefaultTTL {
				s.Credits, s.CreditKnown = e.Snapshot.Total()
			}
		}
		if r.Owner == runs.OwnerGateway {
			s.Gateway = true
			s.State = r.State
		} else {
			a := acts[r.PID]
			s.State = string(a.State)
			s.Reason = a.Reason
			s.LogPath, s.FreebuffPID = a.LogPath, a.FreebuffPID
			if !a.LastActivityAt.IsZero() {
				s.Last = a.LastActivityAt.UTC().Format(time.RFC3339)
			}
		}
		if s.State == "" {
			s.State = "unknown"
		}
		out = append(out, s)
	}
	return out, nil
}

func monitorSnapshot(cwd string, terminals []string, provider string) (map[string]any, int, error) {
	var adapter monitor.Adapter
	if provider == "orca" {
		adapter = orca.Observe
	}
	snap, code, err := monitor.Snapshot(cwd, terminals, adapter, monitorSessions)
	if err == nil {
		snap["adapter"] = provider
	}
	return snap, code, err
}
