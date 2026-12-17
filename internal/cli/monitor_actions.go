package cli

import (
	"errors"
	"os"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
	"github.com/mahdyarief/freebuff-auth-go/internal/monitor/orca"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func observeMonitor(o monitorCommandOptions) (map[string]any, int, error) {
	mgr, err := registry.FromEnv()
	if err != nil {
		return nil, 2, err
	}
	root := mgr.Root
	owner := os.Getenv("ORCA_AGENT_SESSION_ID")
	if (o.reserve || o.recoverInput) && owner == "" {
		return nil, 2, errors.New("an Orca coordinator session is required")
	}
	snap, code, err := monitorSnapshot(o.cwd, o.terminals, o.adapter)
	if err == nil && o.adapter == "local" && o.compact {
		for _, r := range snap["results"].([]map[string]any) {
			compactMonitor(r)
		}
	}
	if err != nil || o.adapter != "orca" {
		return snap, code, err
	}
	rows := snap["results"].([]map[string]any)
	if o.verify != "" {
		if len(rows) != 1 {
			return nil, 2, errors.New("missing terminal")
		}
		r := rows[0]
		sent, err := orca.Verify(root, r, o.verify, o.recoverInput, o.confirmFolded, o.focusOnce, monitorSessions)
		if err != nil {
			return nil, 2, err
		}
		if sent {
			post, code, err := afterEnter(o, observeMonitor, time.Sleep)
			if post != nil && r["focus_restore"] != nil {
				post["focus_restore"] = r["focus_restore"]
			}
			return post, code, err
		}
		code = 1
		if r["progress"] == "unknown" || r["status"] == "unknown" {
			code = 2
		} else if r["progress"] == "working" || r["progress"] == "dispatch_succeeded" {
			code = 0
		}
	}
	now := time.Now().UTC()
	for _, r := range rows {
		if r["status"] != "ready" {
			continue
		}
		h, _ := r["terminal"].(string)
		lease, err := monitor.ReadLease(root, h)
		if err != nil {
			return nil, 2, err
		}
		if lease.Until.After(now) {
			r["status"], r["reason"], r["reuse_eligible"] = "reserved", "lease_active", false
			r["reserved_until"] = lease.Until
			if code == 0 && o.verify == "" {
				code = 1
			}
		}
	}
	ranked := monitor.Ranked(rows)
	if o.reserve {
		code = 1
		for _, r := range ranked {
			handle := r["terminal"].(string)
			l, ok, err := monitor.Reserve(root, handle, orca.Identity(r), owner, now)
			if err != nil {
				return nil, 2, err
			}
			r["reserved_until"] = l.Until
			if !ok {
				r["status"], r["reason"], r["reuse_eligible"] = "reserved", "lease_active", false
				continue
			}
			snap["selected"] = handle
			r["reserved_by_caller"] = true
			code = 0
			break
		}
	} else if len(ranked) > 0 && o.verify == "" {
		snap["recommended"] = ranked[0]["terminal"]
	}
	counts := map[string]int{}
	for _, r := range rows {
		status := r["status"].(string)
		counts[status]++
		if o.reserve && r["reserved_by_caller"] != true {
			r["reuse_eligible"] = false
		}
		if o.reserve && code != 0 && status == "unknown" {
			code = 2
		}
		r["action"] = monitor.Action(r)
		if o.verify != "" {
			if r["progress"] == "completed_unreported" {
				r["action"] = "verify_result"
			} else if r["progress"] != "unconfirmed" {
				r["action"] = r["progress"]
			}
			r["reuse_eligible"] = false
		}
		if o.compact {
			compactMonitor(r)
		}
	}
	snap["summary"] = counts
	return snap, code, nil
}

// Follow-up observations never send input, even on slow terminals.
func afterEnter(o monitorCommandOptions, observe func(monitorCommandOptions) (map[string]any, int, error), sleep func(time.Duration)) (map[string]any, int, error) {
	o.recoverInput = false
	o.confirmFolded = ""
	o.focusOnce = false
	for attempt := 1; ; attempt++ {
		sleep(time.Second)
		post, exit, err := observe(o)
		if err != nil {
			return nil, 2, err
		}
		post["recovery"] = "enter_sent"
		rows, _ := post["results"].([]map[string]any)
		post["submission"] = "unconfirmed"
		if len(rows) == 1 {
			switch rows[0]["progress"] {
			case "working", "dispatch_succeeded", "completed_unreported":
				post["submission"] = "observed"
			}
		}
		if attempt >= 3 || exit != 1 || len(rows) != 1 {
			return post, exit, nil
		}
		r := rows[0]
		if r["progress"] != "unconfirmed" || (r["status"] != "dispatch_pending" && r["status"] != "busy" && r["status"] != "folded_draft" && r["status"] != "draft_or_dialog") {
			return post, exit, nil
		}
	}
}

func compactMonitor(r map[string]any) {
	for k := range r {
		switch k {
		case "lease_released", "input_cursor", "focus_restore", "pid", "terminal", "state", "status", "reason", "remaining", "model", "reuse_eligible", "action", "reserved_until", "reserved_by_caller", "dispatches", "progress", "recovery", "dispatch_scope_complete", "dispatch_state", "dispatch_stage", "screen", "credits", "context_used_pct":
		default:
			delete(r, k)
		}
	}
}
