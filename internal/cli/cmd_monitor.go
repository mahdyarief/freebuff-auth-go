package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

const monitorCommandUsage = "usage: freebuff-auth monitor [--cwd DIR] [--terminal NAME]... [--check] [--reserve | --verify ID [--recover [--confirm-folded ID [--focus-once]]]] [--compact] [--watch SECONDS] [--table]"

type monitorCommandOptions struct {
	reserve, recoverInput, compact, focusOnce bool
	verify, confirmFolded                     string
	cwd                                       string
	terminals                                 []string
	adapter                                   string
	check                                     bool
	watch                                     int
	table                                     bool
	json                                      bool
}

func parseMonitorCommandOptions(args []string) (monitorCommandOptions, error) {
	opts := monitorCommandOptions{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--reserve":
			opts.reserve = true
		case arg == "--compact":
			opts.compact = true
			opts.json = true
		case arg == "--focus-once":
			opts.focusOnce = true
		case arg == "--confirm-folded":
			if i+1 >= len(args) || opts.confirmFolded != "" || !strings.HasPrefix(args[i+1], "ctx_") {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			i++
			opts.confirmFolded = args[i]
		case arg == "--recover":
			opts.recoverInput = true
		case arg == "--verify" || strings.HasPrefix(arg, "--verify="):
			v, next, ok := flagValue(args, i, "--verify")
			if !ok || !strings.HasPrefix(v, "ctx_") || opts.verify != "" {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			opts.verify = v
			i = next
		case arg == "--json":
			opts.json = true
		case arg == "--table":
			opts.table = true
		case arg == "--check":
			opts.check = true
		case arg == "--cwd" || strings.HasPrefix(arg, "--cwd="):
			value, next, ok := flagValue(args, i, "--cwd")
			if !ok || strings.HasPrefix(value, "--") || strings.TrimSpace(value) == "" {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			i = next
			abs, err := filepath.Abs(strings.TrimSpace(value))
			if err != nil {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			opts.cwd = abs
		case arg == "--terminal" || strings.HasPrefix(arg, "--terminal="):
			value, next, ok := flagValue(args, i, "--terminal")
			if !ok || strings.HasPrefix(value, "--") || strings.TrimSpace(value) == "" {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			i = next
			opts.terminals = append(opts.terminals, strings.TrimSpace(value))
		case arg == "--watch" || strings.HasPrefix(arg, "--watch="):
			value, next, ok := flagValue(args, i, "--watch")
			if !ok {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			i = next
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 5 || int64(n) > int64((1<<63-1)/time.Second) {
				return opts, fmt.Errorf(monitorCommandUsage)
			}
			opts.watch = n
		default:
			return opts, fmt.Errorf(monitorCommandUsage)
		}
	}

	if opts.focusOnce && opts.confirmFolded == "" {
		return opts, fmt.Errorf(monitorCommandUsage)
	}
	if opts.confirmFolded != "" && (!opts.recoverInput || opts.confirmFolded != opts.verify) {
		return opts, fmt.Errorf(monitorCommandUsage)
	}
	if opts.recoverInput && opts.verify == "" || opts.reserve && opts.verify != "" || opts.verify != "" && len(opts.terminals) != 1 {
		return opts, fmt.Errorf(monitorCommandUsage)
	}
	if opts.reserve || opts.verify != "" {
		opts.check = true
		opts.json = true
	}
	if opts.check {
		if opts.cwd == "" || len(opts.terminals) == 0 {
			return opts, fmt.Errorf(monitorCommandUsage + ": --check requires --cwd and --terminal")
		}
	}
	if opts.watch > 0 && opts.check {
		return opts, fmt.Errorf(monitorCommandUsage + ": --watch and --check are mutually exclusive")
	}
	opts.adapter = "local"
	if len(opts.terminals) > 0 || os.Getenv("ORCA_TERMINAL_HANDLE") != "" || os.Getenv("ORCA_AGENT_SESSION_ID") != "" {
		opts.adapter = "orca"
	}
	return opts, nil
}

type monitorExit int

func (m monitorExit) Error() string { return "monitor check did not pass" }

func (a *App) cmdMonitor() error {
	opts, err := parseMonitorCommandOptions(a.args[1:])
	if err != nil {
		return err
	}
	if a.jsonMode {
		opts.json = true
	}

	if opts.table && opts.json {
		return fmt.Errorf("usage: choose --table or --json")
	}

	render := func(snap map[string]any) error {
		if opts.json {
			if MonitorAlias(os.Args[0]) {
				return json.NewEncoder(os.Stdout).Encode(snap)
			}
			return a.jsonOutput(true, snap)
		}
		out := ui.Out
		out.Printf("monitor  %v  total=%v  elapsed_ms=%v\n", snap["timestamp"], snap["total"], snap["elapsed_ms"])
		if summary, ok := snap["summary"]; ok {
			out.Printf("summary  %v\n", summary)
		}
		t := ui.Table{Columns: []ui.Column{
			{Header: "PID", Align: ui.Right},
			{Header: "STATE"},
			{Header: "STATUS"}, {Header: "REASON"},
			{Header: "MODEL"},
			{Header: "REMAINING"},
			{Header: "TERMINAL"},
			{Header: "CWD", Max: 44},
		}}
		if results, ok := snap["results"].([]map[string]any); ok {
			for _, r := range results {
				t.Rows = append(t.Rows, []string{
					monitorString(r["pid"]),
					monitorString(r["state"]),
					monitorString(r["status"]), monitorString(r["reason"]),
					monitorString(r["model"]),
					monitorString(r["remaining"]),
					monitorString(r["terminal"]),
					monitorString(r["cwd"]),
				})
			}
		}
		t.Print(out)
		return nil
	}

	ctx := context.Background()
	if opts.watch > 0 {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	for ctx.Err() == nil {
		snap, code, err := observeMonitor(opts)
		if err != nil {
			// Keep errors machine-readable and avoid exposing local registry paths.
			if opts.json {
				report := map[string]any{"status": "unknown", "reason": "inventory_unavailable", "adapter": opts.adapter, "results": []any{}}
				if opts.recoverInput {
					report["reason"] = "recovery_unverified_do_not_repeat"
				} else if opts.reserve {
					report["reason"] = "reservation_unverified"
				}
				if MonitorAlias(os.Args[0]) {
					err = json.NewEncoder(os.Stdout).Encode(report)
				} else {
					err = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": false, "error": report})
				}
				if err != nil {
					return err
				}
			} else {
				ui.Err.Fail("Monitor: %s", monitorString(err))
			}
			code = 2
		} else if err := render(snap); err != nil {
			return err
		}
		if opts.watch == 0 {
			if code == 2 || opts.check && code != 0 {
				return monitorExit(code)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Duration(opts.watch) * time.Second):
		}
	}
	return nil
}

func monitorString(v any) string {
	if v == nil {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, fmt.Sprint(v))
}
