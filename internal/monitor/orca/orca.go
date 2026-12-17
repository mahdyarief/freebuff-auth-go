package orca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

var validHandle = regexp.MustCompile(`^term_[a-zA-Z0-9_-]+$`)

type query func(any, ...string) error

func orcaQuery(ctx context.Context) query {
	bin := os.Getenv("ORCA_CLI_COMMAND")
	if bin == "" {
		bin = "orca"
	}
	return func(dst any, args ...string) error {
		// Never contact a real terminal service during sandboxed builds/tests.
		if root := os.Getenv("FREEBUFF_AUTH_SANDBOX"); root != "" {
			rel, err := filepath.Rel(monitor.Canonical(root), monitor.Canonical(bin))
			if !filepath.IsAbs(bin) || err != nil || !filepath.IsLocal(rel) {
				return errors.New("Orca in sandbox requires an isolated fixture")
			}
		}
		child, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(child, bin, append(args, "--json")...)
		// A bound chat limits worker-list to its own run. Request the
		// full inventory only for this child, including paginated reads.
		// The ledger still requires explicit confirmation of scope "all".
		if len(args) >= 2 && args[0] == "orchestration" && args[1] == "worker-list" {
			cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
				return strings.HasPrefix(entry, "ORCA_AGENT_SESSION_ID=")
			})
		}
		cmd.WaitDelay = time.Second
		raw, err := cmd.Output()
		var reply struct {
			OK     bool
			Result json.RawMessage
		}
		if err != nil || json.Unmarshal(raw, &reply) != nil || !reply.OK || json.Unmarshal(reply.Result, dst) != nil {
			return fmt.Errorf("Orca %s %s unavailable", args[0], args[1])
		}
		return nil
	}
}

type terminal struct {
	Handle, IncarnationID, PtyID, WorktreeID, ExecutionHostID string
	Connected, Writable, Orphaned                             bool
}

func inventory(q query) (map[string]terminal, error) {
	var data struct {
		Terminals []terminal
		Truncated bool
	}
	if err := q(&data, "terminal", "list"); err != nil {
		return nil, err
	}
	if data.Truncated {
		return nil, errors.New("incomplete Orca terminal inventory")
	}
	out := map[string]terminal{}
	for _, t := range data.Terminals {
		if validHandle.MatchString(t.Handle) {
			out[t.Handle] = t
		}
	}
	return out, nil
}

func (t terminal) problem() string {
	switch {
	case t.Handle == "":
		return "terminal_not_found"
	case t.ExecutionHostID != "local":
		return "nonlocal_terminal"
	case !t.Connected:
		return "disconnected"
	case t.Orphaned:
		return "orphaned"
	case !t.Writable:
		return "read_only"
	case t.IncarnationID == "" || t.PtyID == "":
		return "missing_terminal_identity"
	}
	return ""
}
func (t terminal) info() map[string]any {
	return map[string]any{"connected": t.Connected, "writable": t.Writable, "orphaned": t.Orphaned, "workspace": t.WorktreeID, "incarnation_id": t.IncarnationID, "host": t.ExecutionHostID}
}

type worker struct {
	Terminal      string `json:"terminal"`
	State         string `json:"state"`
	TerminalState string `json:"terminalState"`
	DispatchID    string `json:"dispatchId"`
	TaskID        string `json:"taskId"`
	Liveness      string `json:"liveness"`
}
type ledger struct {
	ids     map[string][]string
	details map[string][]worker
	partial bool
}

func (l *ledger) dispatches(q query, latest bool) error {
	active := l.ids
	args := []string{"orchestration", "worker-list", "--limit", "100"}
	seen := map[string]bool{}
	for {
		var p struct {
			Workers    []worker
			Scope      struct{ Source string }
			NextCursor string
		}
		if err := q(&p, args...); err != nil {
			return err
		}
		if p.Scope.Source != "all" {
			l.partial = true
		}
		if p.Workers == nil {
			return errors.New("incomplete Orca dispatch inventory")
		}
		for _, w := range p.Workers {
			ids, ok := active[w.Terminal]
			if !ok {
				continue
			}
			switch w.State {
			case "succeeded", "failed", "stopped", "abandoned":
				if w.TerminalState != "release_pending" && w.TerminalState != "release_unknown" {
					continue
				}
			}
			if !slices.Contains(ids, w.DispatchID) {
				active[w.Terminal] = append(ids, w.DispatchID)
				l.details[w.Terminal] = append(l.details[w.Terminal], w)
			}
		}
		if latest || p.NextCursor == "" {
			return nil
		}
		if seen[p.NextCursor] || len(seen) >= 100 {
			return errors.New("incomplete Orca dispatch pages")
		}
		seen[p.NextCursor] = true
		args = append(args[:4], "--cursor", p.NextCursor)
	}
}

func readScreen(q query, h string) screen {
	var data struct {
		Terminal struct {
			Handle, Source, Status string
			Tail                   []string
		}
	}
	err := q(&data, "terminal", "read", "--terminal", h, "--screen")
	r := data.Terminal
	if err != nil || r.Handle != h || r.Source != "screen" || r.Status != "running" {
		return screen{State: "unknown", Draft: "unknown"}
	}
	return parseScreen(r.Tail)
}

type candidate struct {
	session          monitor.Session
	h, id            string
	initial, current screen
	mail             int
}

func (c candidate) status(now monitor.Session, id string, ids []string) string {
	switch {
	case c.id == "" || id == "" || c.mail < 0 || c.current.State == "unknown":
		return "unknown"
	case c.session != now || c.id != id || c.initial.State != c.current.State || c.initial.Model != c.current.Model:
		return "changed"
	case now.State == "working":
		return "busy"
	case now.Row()["status"] == "expired":
		return "expired"
	case now.State != "idle":
		return "unknown"
	case c.current.State != "idle":
		return c.current.State
	case c.mail > 0:
		return "check_mail"
	case len(ids) > 0:
		return "dispatch_pending"
	default:
		return "ready"
	}
}

func Observe(rows []monitor.Session, cwd string, requested []string, read monitor.Source) ([]map[string]any, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("Orca monitoring requires Linux")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return collect(rows, cwd, requested, read, orcaQuery(ctx), handle, identity)
}

func collect(rows []monitor.Session, cwd string, requested []string, read monitor.Source, q query, lookup func(int) string, identify func(monitor.Session) string) ([]map[string]any, error) {
	out := []map[string]any{}
	groups := map[string][]monitor.Session{}
	handles := []string{}
	for _, h := range requested {
		if !validHandle.MatchString(h) {
			return nil, errors.New("invalid Orca terminal handle")
		}
		if !slices.Contains(handles, h) {
			handles = append(handles, h)
		}
	}
	for _, s := range rows {
		h := ""
		if !s.Gateway {
			h = lookup(s.PID)
		}
		if len(requested) > 0 {
			if !slices.Contains(requested, h) {
				continue
			}
		} else {
			if cwd != "" && monitor.Canonical(s.CWD) != cwd {
				continue
			}
			if h == "" {
				r := s.Row()
				r["status"] = "unknown"
				r["reason"] = "no_orca_handle"
				out = append(out, r)
				continue
			}
			if len(groups[h]) == 0 {
				handles = append(handles, h)
			}
		}
		groups[h] = append(groups[h], s)
	}
	if len(handles) == 0 {
		return out, nil
	}
	before, err := inventory(q)
	if err != nil {
		return nil, err
	}
	var candidates []*candidate
	active := map[string][]string{}
	l := ledger{ids: active, details: map[string][]worker{}}
	for _, h := range handles {
		group := groups[h]
		reason := ""
		switch {
		case before[h].problem() != "":
			reason = before[h].problem()
		case len(group) != 1:
			reason = "session_not_found"
			if len(group) > 1 {
				reason = "ambiguous_session"
			}
		case cwd != "" && monitor.Canonical(group[0].CWD) != cwd:
			reason = "project_directory_mismatch"
		}
		if reason != "" {
			r := map[string]any{"terminal": h, "status": "unknown", "reason": reason}
			if t, ok := before[h]; ok {
				r["terminal_info"] = t.info()
			}
			out = append(out, r)
			continue
		}
		active[h] = []string{}
		candidates = append(candidates, &candidate{session: group[0], h: h, id: identify(group[0])})
	}
	if len(candidates) == 0 {
		return out, nil
	}
	// Bound fanout and check for new dispatches since the first inventory page.
	done := make(chan error, 1)
	go func() { done <- l.dispatches(q, false) }()
	parallel(candidates, func(c *candidate) { c.initial = readScreen(q, c.h) })
	if err := <-done; err != nil {
		return nil, err
	}
	parallel(candidates, func(c *candidate) {
		var inbox struct{ Messages []json.RawMessage }
		c.mail = -1
		if q(&inbox, "orchestration", "inbox", "--terminal", c.h) == nil && inbox.Messages != nil {
			c.mail = len(inbox.Messages)
		}
		c.current = readScreen(q, c.h)
	})
	if err := l.dispatches(q, true); err != nil {
		return nil, err
	}
	after, err := inventory(q)
	if err != nil {
		return nil, err
	}
	latest, err := read()
	if err != nil {
		return nil, err
	}
	byHandle := map[string][]monitor.Session{}
	for _, s := range latest {
		if !s.Gateway {
			h := lookup(s.PID)
			byHandle[h] = append(byHandle[h], s)
		}
	}
	for _, c := range candidates {
		h := c.h
		matches := byHandle[h]
		if before[h] != after[h] || len(matches) != 1 {
			out = append(out, map[string]any{"terminal": h, "status": "unknown", "reason": "changed"})
			continue
		}
		now := matches[0]
		r := now.Row()
		id := identify(now)
		status := c.status(now, id, active[h])
		reason := status
		switch {
		case c.id == "" || id == "":
			reason = "unverified_process"
		case c.mail < 0:
			reason = "inbox_unavailable"
		case c.current.State == "unknown":
			reason = "screen_unavailable"
		case status == "unknown":
			reason = "activity_unknown"
		case status == "ready" && l.partial:
			status = "unknown"
			reason = "partial_dispatch_scope"
		case status == "ready":
			reason = "verified_idle"
		}
		if status == "ready" && now.CreditKnown && now.Credits <= 0 && !monitor.Unmetered(c.current.Model) {
			status, reason = "credits_exhausted", "credits_exhausted"
		}
		if status == "ready" && c.current.ContextUsed >= 100 {
			status, reason = "context_full", "context_full"
		}
		if c.current.ContextUsed >= 0 {
			r["context_used_pct"] = c.current.ContextUsed
			r["context_free_pct"] = 100 - c.current.ContextUsed
		}
		if n := remainingSeconds(c.current.Remaining); n >= 0 {
			r["remaining_seconds"] = n
		}
		if c.current.State == "folded_draft" {
			r["input_cursor"] = c.current.Cursor
		}
		r["child_active"] = hasChild(id)
		r["status"], r["reason"] = status, reason
		r["dispatch_scope_complete"] = !l.partial
		r["dispatch_details"] = append([]worker{}, l.details[h]...)
		r["terminal_info"] = after[h].info()
		r["draft"], r["queue_signal"], r["dialog_signal"] = c.current.Draft, c.current.Queued, c.current.Dialog
		r["terminal"], r["dispatches"], r["screen"], r["mail_count"] = h, active[h], c.current.State, c.mail
		r["model"], r["remaining"] = c.current.Model, c.current.Remaining
		out = append(out, r)
	}
	return out, nil
}

func parallel(cs []*candidate, f func(*candidate)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for _, c := range cs {
		slots <- struct{}{}
		wg.Add(1)
		go func() { defer wg.Done(); defer func() { <-slots }(); f(c) }()
	}
	wg.Wait()
}
