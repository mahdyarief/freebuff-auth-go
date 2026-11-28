package cli

import (
	"fmt"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

func (a *App) cmdCurrent(mgr *registry.Manager) error {
	state, err := mgr.List()
	if err != nil {
		return err
	}

	if state.Active == "" {
		// Rust parity: an error (exit 3), not a silent success.
		const msg = "no active account; run `freebuff-auth login` or `add`"
		if a.jsonMode {
			return jsonError("no_active", msg)
		}
		return fmt.Errorf("%s", msg)
	}

	for _, acc := range state.Accounts {
		if acc.Key == state.Active {
			if a.jsonMode {
				return a.jsonOutput(true, map[string]interface{}{
					"account": acc,
				})
			}
			printAccountCard(ui.Out, &state, acc)
			return nil
		}
	}

	return nil
}

func (a *App) cmdStatus(mgr *registry.Manager) error {
	return a.statusWithSessions(mgr)
}

func (a *App) cmdPaths(mgr *registry.Manager) error {
	if len(a.args) < 2 {
		return fmt.Errorf("usage: freebuff-auth paths <query>")
	}

	query := a.args[1]

	state, err := mgr.List()
	if err != nil {
		return err
	}

	idx, err := registry.ResolveIndex(&state, query)
	if err != nil {
		return err
	}

	acc := state.Accounts[idx]

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"account": acc,
			"paths": map[string]string{
				"profile":  acc.ConfigDir,
				"registry": mgr.Root,
				"accounts": mgr.RegistryPath(),
				"original": mgr.OriginalDir,
				"live":     mgr.OriginalDir,
			},
		})
	}

	out := ui.Out
	out.Title(accountLabel(acc), fmt.Sprintf("#%d %s %s", AccountNumber(&state, acc.Key), ui.SymDot, acc.UserID))
	out.KV(
		[2]string{"Profile", acc.ConfigDir},
		[2]string{"Live dir", mgr.OriginalDir},
		[2]string{"Registry", mgr.RegistryPath()},
		[2]string{"Home", mgr.Root},
	)
	return nil
}

// printAccountCard is the detail view of one account (current).
func printAccountCard(s *ui.Stream, state *registry.State, acc registry.Account) {
	sub := []string{fmt.Sprintf("#%d", AccountNumber(state, acc.Key)), "active"}
	if n := runningCounts()[acc.Key]; n > 0 {
		sub = append(sub, plural(n, "session", "sessions")+" running")
	}
	s.Printf("%s %s  %s\n", s.Green(ui.SymActive), s.AccentBold(accountLabel(acc)), s.Dim(strings.Join(sub, " "+ui.SymDot+" ")))
	email := ""
	if acc.Alias != "" {
		email = registry.Sanitize(acc.Email)
	}
	s.KV(
		[2]string{"Email", email},
		[2]string{"Name", registry.Sanitize(acc.Name)},
		[2]string{"User id", acc.UserID},
		[2]string{"Profile", acc.ConfigDir},
		[2]string{"Added", registry.AddedAtLocal(acc.CreatedAtUnix)},
	)
}

func AccountNumber(state *registry.State, key string) int {
	for i, acc := range state.Accounts {
		if acc.Key == key {
			return i + 1
		}
	}
	return 0
}

func resolveFreebuffBinary() (string, error) {
	return freebuff.ResolveBinary()
}

func (a *App) cmdRunLegacy(mgr *registry.Manager) error {
	if len(a.args) < 3 || a.args[1] != "--" {
		return fmt.Errorf("usage: freebuff-auth run -- <freebuff-args>")
	}

	freebuffArgs := a.args[2:]

	state, err := mgr.List()
	if err != nil {
		return err
	}

	var activeAcc *registry.Account
	for i := range state.Accounts {
		if state.Accounts[i].Key == state.Active {
			activeAcc = &state.Accounts[i]
			break
		}
	}

	if activeAcc == nil {
		return fmt.Errorf("no active account")
	}

	// Sync account to live
	if err := mgr.SyncAccountToLive(*activeAcc); err != nil {
		return fmt.Errorf("syncing to live: %w", err)
	}

	// Resolve binary (offering to install Freebuff when it is missing)
	binaryPath, err := ensureFreebuff()
	if err != nil {
		return err
	}

	// Run freebuff with config dir
	printRunBanner(*activeAcc, binaryPath, freebuffArgs, nil)

	return freebuff.Run(activeAcc.ConfigDir, freebuffArgs)
}
