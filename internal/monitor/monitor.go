// Package monitor projects local session metadata and optional terminal observations.
// It never sends terminal input or changes a dispatch.
package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Session struct {
	LogPath                                           string `json:"-"`
	FreebuffPID                                       int    `json:"-"`
	PID                                               int
	CWD, Started, Last, State, Reason, Model, Expires string
	Gateway                                           bool
	CreditKnown                                       bool
	Credits                                           float64
}

type Source func() ([]Session, error)

// Adapter enriches a local snapshot without coupling the core to a terminal provider.
type Adapter func([]Session, string, []string, Source) ([]map[string]any, error)

func Canonical(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func (s Session) Row() map[string]any {
	row := map[string]any{"pid": s.PID, "cwd": s.CWD, "state": s.State, "status": s.State, "started_at": s.Started}
	if s.CreditKnown {
		row["credits"] = s.Credits
	}
	if s.Last != "" {
		row["last_activity_at"] = s.Last
	}
	if s.Reason != "" {
		row["state_reason"] = s.Reason
	}
	if s.Model != "" {
		row["model"] = s.Model
	}
	if s.Expires != "" {
		row["expires_at"] = s.Expires
		if end, err := time.Parse(time.RFC3339, s.Expires); err == nil {
			left := time.Until(end)
			if left <= 0 {
				row["status"] = "expired"
				left = 0
			}
			row["remaining"] = left.Truncate(time.Second).String()
		}
	}
	if s.Gateway {
		row["owner"] = "gateway"
	}
	return row
}

func Snapshot(cwd string, handles []string, adapter Adapter, read Source) (map[string]any, int, error) {
	begin := time.Now()
	if cwd != "" {
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			return nil, 2, fmt.Errorf("invalid monitor project directory")
		}
		cwd = Canonical(cwd)
	}
	rows, err := read()
	if err != nil {
		return nil, 2, err
	}
	results := make([]map[string]any, 0, len(rows))
	if adapter != nil {
		results, err = adapter(rows, cwd, handles, read)
		if err != nil {
			return nil, 2, err
		}
	} else {
		for _, s := range rows {
			if cwd == "" || Canonical(s.CWD) == cwd {
				results = append(results, s.Row())
			}
		}
	}
	// A provider must account for every explicitly requested terminal.
	// Never let an empty or partial provider reply pass a reuse check.
	wanted := map[string]bool{}
	for _, h := range handles {
		wanted[h] = true
	}
	if len(wanted) > 0 && adapter == nil {
		return nil, 2, fmt.Errorf("terminal adapter required")
	}
	counts := map[string]int{}
	code := 0
	for _, r := range results {
		status, ok := r["status"].(string)
		if !ok || status == "" {
			return nil, 2, fmt.Errorf("missing session status")
		}
		if len(handles) > 0 {
			h, _ := r["terminal"].(string)
			if !wanted[h] {
				return nil, 2, fmt.Errorf("unexpected terminal")
			}
			delete(wanted, h)
		}
		counts[status]++
		if adapter != nil {
			r["reuse_eligible"] = status == "ready" && cwd != "" && len(handles) > 0
			if r["reason"] == nil {
				r["reason"] = status
			}
			if status == "unknown" {
				code = 2
			} else if status != "ready" && code == 0 {
				code = 1
			}
		}
	}
	if len(wanted) != 0 {
		return nil, 2, fmt.Errorf("incomplete terminal response")
	}
	return map[string]any{"timestamp": time.Now().UTC().Format(time.RFC3339), "elapsed_ms": time.Since(begin).Milliseconds(), "total": len(results), "summary": counts, "results": results}, code, nil
}
