package cli

import (
	"fmt"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// cmdRotate switches to the next account in registry order (round-robin).
func (a *App) cmdRotate(mgr *registry.Manager) error {
	runFlag := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--run":
			runFlag = true
		default:
			return fmt.Errorf("usage: freebuff-auth rotate [--run]")
		}
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}
	if len(state.Accounts) == 0 {
		return fmt.Errorf("no accounts registered")
	}

	next := 0
	for i, acc := range state.Accounts {
		if acc.Key == state.Active {
			next = (i + 1) % len(state.Accounts)
			break
		}
	}
	acc := state.Accounts[next]

	if err := mgr.Edit(func(st *registry.State) error {
		old := st.Active
		st.Active = acc.Key
		if old != acc.Key {
			st.Previous = old
		}
		return mgr.SyncAccountToLive(acc)
	}); err != nil {
		return fmt.Errorf("switching to %s: %w", acc.Email, err)
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"switched_to": acc,
			"previous":    state.Active,
		})
	}

	fmt.Printf("Rotated to %s (%s)\n", registry.Sanitize(acc.Email), acc.UserID)
	if runFlag {
		fmt.Println("Run freebuff with: freebuff-auth run")
	}
	return nil
}

// cmdRemove forgets an account registration. The profile directory is kept.
func (a *App) cmdRemove(mgr *registry.Manager) error {
	var query string
	yes := false
	force := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--yes", "-y":
			yes = true
		case "--force":
			force = true
		default:
			if strings.HasPrefix(arg, "-") || query != "" {
				return fmt.Errorf("usage: freebuff-auth remove <query> --yes [--force]")
			}
			query = arg
		}
	}
	if query == "" {
		return fmt.Errorf("usage: freebuff-auth remove <query> --yes [--force]")
	}
	if !yes {
		return fmt.Errorf("refusing to remove without --yes")
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}
	idx, err := registry.ResolveIndex(&state, query)
	if err != nil {
		return err
	}
	acc := state.Accounts[idx]

	running, err := runs.NewStore().IsAccountRunning(acc.Key)
	if err != nil {
		return fmt.Errorf("checking running sessions: %w", err)
	}
	if running && !force {
		return fmt.Errorf("account %s is running freebuff; stop it first or pass --force", registry.Sanitize(acc.Email))
	}

	if err := mgr.Edit(func(st *registry.State) error {
		pos := -1
		for i, candidate := range st.Accounts {
			if candidate.Key == acc.Key {
				pos = i
				break
			}
		}
		if pos < 0 {
			return fmt.Errorf("account %s is no longer registered", registry.Sanitize(acc.Email))
		}
		if len(st.Accounts) == 1 {
			return fmt.Errorf("cannot remove the only account")
		}

		st.Accounts = append(st.Accounts[:pos], st.Accounts[pos+1:]...)
		if st.Active == acc.Key {
			st.Active = st.Accounts[0].Key
		}
		if st.Previous == acc.Key {
			st.Previous = ""
		}
		return nil
	}); err != nil {
		return err
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"removed": acc,
		})
	}
	fmt.Printf("Removed account %s (%s)\n", registry.Sanitize(acc.Email), acc.UserID)
	fmt.Println("Profile directory kept:", acc.ConfigDir)
	return nil
}
