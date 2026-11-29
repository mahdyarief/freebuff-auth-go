package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/backup"
	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

// check is one doctor finding.
type check struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail,omitempty"`
	Warning bool   `json:"warning,omitempty"`
}

func (a *App) cmdDoctor(mgr *registry.Manager) error {
	noNetwork, fix, prune := false, false, false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--no-network":
			noNetwork = true
		case "--fix":
			fix = true
		case "--prune":
			prune = true
		default:
			return fmt.Errorf("usage: freebuff-auth doctor [--no-network] [--fix] [--prune]")
		}
	}
	if prune && !fix {
		return fmt.Errorf("--prune needs --fix: freebuff-auth doctor --fix --prune")
	}
	var fixed []string

	state, err := mgr.List()
	if err != nil {
		return err
	}

	checks := []check{}

	// Freebuff binary.
	if path, err := freebuff.ResolveBinary(); err != nil {
		checks = append(checks, check{Name: "freebuff-binary", Detail: err.Error()})
	} else {
		checks = append(checks, check{Name: "freebuff-binary", OK: true, Detail: path})
	}

	// Registry readability.
	checks = append(checks, check{Name: "registry", OK: true, Detail: fmt.Sprintf("%d account(s)", len(state.Accounts))})

	// The OS store Freebuff keeps tokens in must work end to end: logins
	// and relogins depend on it.
	if err := registry.ProbeTokenStore(mgr.Root); err != nil {
		checks = append(checks, check{Name: "token-store", Detail: "the OS credential store does not work: " + err.Error()})
	} else {
		checks = append(checks, check{Name: "token-store", OK: true, Detail: "save, read and delete work"})
	}

	// An interrupted relogin leaves the previous login aside.
	for _, acc := range state.Accounts {
		if _, err := os.Stat(registry.ReloginBackupPath(acc.ConfigDir)); err != nil {
			continue
		}
		n := AccountNumber(&state, acc.Key)
		if !fix {
			checks = append(checks, check{Name: "relogin", Warning: true,
				Detail: fmt.Sprintf("account #%d has an interrupted relogin; run doctor --fix", n)})
			continue
		}
		did, err := registry.RecoverRelogin(acc)
		switch {
		case err != nil:
			checks = append(checks, check{Name: "relogin", Detail: fmt.Sprintf("account #%d: %v", n, err)})
		case did == "restored":
			fixed = append(fixed, fmt.Sprintf("account #%d: put the previous login back after an interrupted relogin", n))
		case did == "dropped":
			fixed = append(fixed, fmt.Sprintf("account #%d: removed the backup of an interrupted relogin", n))
		default:
			checks = append(checks, check{Name: "relogin", Warning: true,
				Detail: fmt.Sprintf("account #%d has an interrupted relogin it cannot settle; run freebuff-auth relogin %d", n, n)})
		}
	}

	// Every account needs a credentials.json of its own user and a token.
	var noLogin, noToken []int
	for _, acc := range state.Accounts {
		n := AccountNumber(&state, acc.Key)
		if err := registry.VerifyProfile(acc); err != nil {
			noLogin = append(noLogin, n)
			continue
		}
		if _, ok := registry.ReadToken(acc.ConfigDir); !ok {
			noToken = append(noToken, n)
		}
	}
	switch {
	case len(noLogin)+len(noToken) > 0:
		var parts []string
		if len(noLogin) > 0 {
			parts = append(parts, joinNums(noLogin)+" lost their login")
		}
		if len(noToken) > 0 {
			parts = append(parts, joinNums(noToken)+" have no token")
		}
		// A warning, not a failure: the other accounts still work.
		checks = append(checks, check{Name: "profiles", Warning: true,
			Detail: strings.Join(parts, "; ") + "; run freebuff-auth relogin <number>"})
	case len(state.Accounts) == 0:
		checks = append(checks, check{Name: "profiles", OK: true, Detail: "no accounts yet; add one with freebuff-auth login"})
	default:
		checks = append(checks, check{Name: "profiles", OK: true, Detail: plural(len(state.Accounts), "account", "accounts") + " signed in"})
	}

	// Folders no account uses: empty ones are failed logins (removable); the
	// others may hold chats, so without --prune they are only reported.
	var empty, kept []registry.Leftover
	for _, lo := range mgr.Leftovers(state) {
		// A login running in another terminal has not registered yet.
		if lo.Empty && time.Since(lo.ModTime) > 10*time.Minute {
			empty = append(empty, lo)
		} else if !lo.Empty {
			kept = append(kept, lo)
		}
	}
	if len(empty) > 0 {
		if fix {
			removed := 0
			for _, lo := range empty {
				if err := os.Remove(lo.Dir); err == nil { // empty folders only
					removed++
				}
			}
			fixed = append(fixed, "removed "+plural(removed, "empty folder", "empty folders")+" left by failed logins")
		} else {
			checks = append(checks, check{Name: "leftovers", Warning: true,
				Detail: plural(len(empty), "empty folder", "empty folders") + " left by failed logins; run doctor --fix"})
		}
	}
	// Folders no account uses. Without --prune they are only listed; with it,
	// those that share every chat with the shared store or another profile go
	// first (backed up in backups/), and the rest are named so the user can
	// delete each on purpose instead of losing a chat to a blanket sweep.
	if len(kept) > 0 {
		pruneLeftovers(mgr, kept, prune, &checks, &fixed)
	}

	// Every account must hold its own login; a copied token makes Freebuff sign
	// several accounts in as one.
	if groups := sharedLoginGroups(&state); len(groups) > 0 {
		var parts []string
		for _, g := range groups {
			parts = append(parts, joinNums(g))
		}
		checks = append(checks, check{Name: "logins", Detail: "accounts " + strings.Join(parts, "; ") +
			" share one login; run freebuff-auth relogin <number> for each but the first"})
	} else {
		checks = append(checks, check{Name: "logins", OK: true, Detail: "every account has its own login"})
	}

	// Stale run records are cleaned here too.
	store := runs.NewStore()
	records, err := store.List()
	if err != nil {
		checks = append(checks, check{Name: "sessions", Detail: err.Error()})
	} else {
		checks = append(checks, check{Name: "sessions", OK: true, Detail: fmt.Sprintf("%d running", len(records))})
	}

	// Shared history links.
	cfg, cfgErr := config.Load(mgr.Root)
	if cfgErr != nil {
		checks = append(checks, check{Name: "config", Detail: cfgErr.Error()})
	} else {
		checks = append(checks, check{Name: "config", OK: true, Detail: "history mode " + cfg.Mode()})
		if cfg.Mode() != config.HistoryOff {
			problems, err := history.Doctor(mgr.Root, historyProfiles(&state), false)
			switch {
			case err != nil:
				checks = append(checks, check{Name: "history-links", Detail: err.Error()})
			case len(problems) > 0:
				checks = append(checks, check{Name: "history-links", Warning: true, Detail: fmt.Sprintf("%d problem(s); run history doctor --fix", len(problems))})
			default:
				checks = append(checks, check{Name: "history-links", OK: true})
			}
		}
	}

	// Backups present?
	if list, err := mgr.ListBackups(); err == nil {
		checks = append(checks, check{Name: "backups", OK: true, Detail: fmt.Sprintf("%d registry backup(s)", len(list))})
	}

	// Balance endpoint reachability (one request, never for an empty registry).
	if noNetwork || len(state.Accounts) == 0 {
		checks = append(checks, check{Name: "balance-api", OK: true, Detail: "skipped"})
	} else {
		baseURL := credits.BaseURLFromEnv(os.Getenv)
		sandbox.RequireLoopback(baseURL)
		client := credits.New(baseURL)
		client.Timeout = 2 * time.Second

		// Ask the server about every account: a token it rejects means that
		// account must log in again.
		var rejected []int
		reached, tried := false, 0
		for _, acc := range state.Accounts {
			token, ok := registry.ReadToken(acc.ConfigDir)
			if !ok {
				continue
			}
			tried++
			_, err := client.Fetch(context.Background(), token)
			switch {
			case err == nil:
				reached = true
			case errors.Is(err, credits.ErrAuth):
				reached = true
				rejected = append(rejected, AccountNumber(&state, acc.Key))
			}
		}
		switch {
		case tried == 0:
			checks = append(checks, check{Name: "balance-api", Warning: true, Detail: "no account has a token to test with"})
		case !reached:
			checks = append(checks, check{Name: "balance-api", Warning: true, Detail: "unreachable (offline?)"})
		default:
			checks = append(checks, check{Name: "balance-api", OK: true, Detail: "reachable"})
		}
		if len(rejected) > 0 {
			hint := fmt.Sprintf("freebuff-auth relogin %d", rejected[0])
			checks = append(checks, check{Name: "server-login",
				Detail: "the server rejects the login of " + joinNums(rejected) + "; run " + hint})
		} else if reached {
			checks = append(checks, check{Name: "server-login", OK: true, Detail: "the server accepts every account's login"})
		}
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"checks": checks, "fixed": fixed})
	}

	s := ui.Out
	s.Title("freebuff-auth doctor", Version)
	s.Println()
	width := 0
	for _, c := range checks {
		if w := ui.Width(c.Name); w > width {
			width = w
		}
	}
	failed, warned := 0, 0
	for _, c := range checks {
		mark := s.Green(ui.SymOK)
		switch {
		case c.OK:
		case c.Warning:
			mark = s.Yellow(ui.SymWarn)
			warned++
		default:
			mark = s.Red(ui.SymFail)
			failed++
		}
		s.Printf("  %s %s  %s\n", mark, ui.Pad(c.Name, width), s.Dim(c.Detail))
	}
	if len(fixed) > 0 {
		s.Println()
		for _, f := range fixed {
			s.Printf("  %s %s\n", s.Green("fixed"), f)
		}
	}
	s.Println()
	switch {
	case failed > 0:
		s.Fail("%s found", plural(failed, "problem", "problems"))
	case warned > 0:
		s.Warn("All good, with %s", plural(warned, "warning", "warnings"))
	default:
		s.Success("Everything looks healthy")
	}
	if failed > 0 {
		return fmt.Errorf("doctor found %d problem(s)", failed)
	}
	return nil
}

// cmdClean prunes old backups, keeping the newest five of each kind.
func (a *App) cmdClean(mgr *registry.Manager) error {
	dir := mgr.BackupsDir()
	if _, err := os.Stat(dir); err != nil {
		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{"removed": 0})
		}
		ui.Out.Printf("  %s\n", ui.Out.Dim("No backups to clean."))
		return nil
	}

	before, err := os.ReadDir(dir)
	if err != nil {
		return err
	}

	for _, prefix := range []string{"registry", "credentials", "history"} {
		if err := backup.Cleanup(dir, prefix, 5); err != nil {
			return fmt.Errorf("cleaning %s backups: %w", prefix, err)
		}
	}

	after, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	removed := len(before) - len(after)

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"removed": removed, "kept": len(after)})
	}
	ui.Out.Success("Removed %s %s", plural(removed, "old backup", "old backups"), ui.Out.Dim(fmt.Sprintf("(%d kept in %s)", len(after), filepath.Base(dir))))
	return nil
}
