package cli

import (
	"fmt"
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func (a *App) cmdRunWithAccount(mgr *registry.Manager) error {
	accountKey := ""
	freebuffArgs := []string{}

	for i := 1; i < len(a.args); i++ {
		arg := a.args[i]
		if arg == "-a" || arg == "--account" {
			if i+1 >= len(a.args) {
				return fmt.Errorf("usage: freebuff-auth run -a <account> [-- <freebuff-args>]")
			}
			i++
			accountKey = a.args[i]
			continue
		}
		if arg == "--" {
			freebuffArgs = a.args[i+1:]
			break
		}
		return fmt.Errorf("usage: freebuff-auth run [-a <account>] [-- <freebuff-args>]")
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}

	var acc *registry.Account
	if accountKey != "" {
		idx, err := registry.ResolveIndex(&state, accountKey)
		if err != nil {
			return err
		}
		acc = &state.Accounts[idx]
	} else {
		for i := range state.Accounts {
			if state.Accounts[i].Key == state.Active {
				acc = &state.Accounts[i]
				break
			}
		}
		if acc == nil {
			return fmt.Errorf("no active account")
		}
	}

	// Verify profile is still valid
	if err := registry.VerifyProfile(*acc); err != nil {
		return err
	}

	// run -a does not sync to live and does not touch global state.
	// Sync only when using the active account or when the profile is not the
	// original live config dir (to keep credentials.json current for the live path).
	if accountKey == "" || mgr.OriginalDir != acc.ConfigDir {
		if err := mgr.SyncAccountToLive(*acc); err != nil {
			return fmt.Errorf("syncing to live: %w", err)
		}
	}

	// Record the run before exec so sessions can see it.
	store := runs.NewStore()
	runArgsHash := runs.ArgsHash(freebuffArgs)
	cwd, _ := os.Getwd()
	pid := os.Getpid()
	if err := store.Start(acc.Key, pid, cwd, runArgsHash, ""); err != nil {
		return fmt.Errorf("recording run: %w", err)
	}
	defer store.Stop(pid)

	// Resolve binary
	binaryPath, err := freebuff.ResolveBinary()
	if err != nil {
		return fmt.Errorf("finding freebuff: %w", err)
	}

	fmt.Fprintf(os.Stderr, "Running freebuff as %s (%s)\n", acc.Email, acc.UserID)
	fmt.Fprintf(os.Stderr, "  Binary: %s\n", binaryPath)
	fmt.Fprintf(os.Stderr, "  Config: %s\n", acc.ConfigDir)
	fmt.Fprintf(os.Stderr, "  Args: %v\n", freebuffArgs)

	return freebuff.Run(acc.ConfigDir, freebuffArgs)
}
