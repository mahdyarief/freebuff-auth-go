package cli

import (
	"fmt"
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func (a *App) cmdCurrent(mgr *registry.Manager) error {
	state, err := mgr.List()
	if err != nil {
		return err
	}

	if state.Active == "" {
		if a.jsonMode {
			return a.jsonOutput(false, map[string]interface{}{
				"error": map[string]string{
					"code":    "no_active",
					"message": "no active account",
				},
			})
		}
		fmt.Println("No active account.")
		return nil
	}

	for _, acc := range state.Accounts {
		if acc.Key == state.Active {
			if a.jsonMode {
				return a.jsonOutput(true, map[string]interface{}{
					"account": acc,
				})
			}
			name := acc.Email
			if acc.Alias != "" {
				name = acc.Alias
			}
			fmt.Printf("#%d %s <%s>\n", AccountNumber(&state, acc.Key), name, acc.UserID)
			if acc.Alias != "" {
				fmt.Printf("  Alias: %s\n", acc.Alias)
			}
			if acc.Name != "" {
				fmt.Printf("  Name: %s\n", acc.Name)
			}
			fmt.Printf("  Profile: %s\n", acc.ConfigDir)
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

	fmt.Printf("Account %s (%s)\n", acc.Email, acc.UserID)
	fmt.Printf("  Profile: %s\n", acc.ConfigDir)
	fmt.Printf("  Registry: %s\n", mgr.Root)
	fmt.Printf("  Accounts file: %s\n", mgr.RegistryPath())
	fmt.Printf("  Original config: %s\n", mgr.OriginalDir)
	fmt.Printf("  Live config: %s\n", mgr.OriginalDir)

	return nil
}

func (a *App) cmdRotate(mgr *registry.Manager) error {
	return fmt.Errorf("rotate not yet implemented")
}

func (a *App) cmdRemove(mgr *registry.Manager) error {
	return fmt.Errorf("remove not yet implemented")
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

	// Resolve binary
	binaryPath, err := freebuff.ResolveBinary()
	if err != nil {
		return fmt.Errorf("finding freebuff: %w", err)
	}

	// Run freebuff with config dir
	fmt.Fprintf(os.Stderr, "Running freebuff as %s (%s)\n", activeAcc.Email, activeAcc.UserID)
	fmt.Fprintf(os.Stderr, "  Binary: %s\n", binaryPath)
	fmt.Fprintf(os.Stderr, "  Config: %s\n", activeAcc.ConfigDir)
	fmt.Fprintf(os.Stderr, "  Args: %v\n", freebuffArgs)

	return freebuff.Run(activeAcc.ConfigDir, freebuffArgs)
}
