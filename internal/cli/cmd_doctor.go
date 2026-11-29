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
	noNetwork := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--no-network":
			noNetwork = true
		default:
			return fmt.Errorf("usage: freebuff-auth doctor [--no-network]")
		}
	}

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

	// Profiles still carry a valid credentials.json for the same user.
	broken := 0
	for _, acc := range state.Accounts {
		if err := registry.VerifyProfile(acc); err != nil {
			broken++
		}
	}
	if broken > 0 {
		checks = append(checks, check{
			Name:    "profiles",
			Warning: true,
			Detail:  fmt.Sprintf("%d of %d profile(s) need re-login", broken, len(state.Accounts)),
		})
	} else {
		checks = append(checks, check{Name: "profiles", OK: true})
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

		token, ok := registry.ReadToken(state.Accounts[0].ConfigDir)
		if !ok {
			checks = append(checks, check{Name: "balance-api", Warning: true, Detail: "no token for the first account"})
		} else if _, err := client.Fetch(context.Background(), token); err != nil && !errors.Is(err, credits.ErrAuth) {
			checks = append(checks, check{Name: "balance-api", Warning: true, Detail: "unreachable"})
		} else {
			checks = append(checks, check{Name: "balance-api", OK: true})
		}
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"checks": checks})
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
