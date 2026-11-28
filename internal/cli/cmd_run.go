package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func (a *App) cmdRunWithAccount(mgr *registry.Manager) error {
	accountKey := ""
	force := false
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
		if arg == "--force" {
			force = true
			continue
		}
		if arg == "--" {
			freebuffArgs = a.args[i+1:]
			break
		}
		return fmt.Errorf("usage: freebuff-auth run [-a <account>] [--force] [-- <freebuff-args>]")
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

	return runAccount(mgr, acc, freebuffArgs, force, accountKey == "")
}

// runAccount validates the profile, records the session and execs Freebuff.
// syncLive mirrors credentials to the live config dir; `run -a` keeps it false
// so parallel runs never touch global state.
func runAccount(mgr *registry.Manager, acc *registry.Account, freebuffArgs []string, force, syncLive bool) error {
	// Verify profile is still valid
	if err := registry.VerifyProfile(*acc); err != nil {
		return err
	}

	if syncLive {
		if err := mgr.SyncAccountToLive(*acc); err != nil {
			return fmt.Errorf("syncing to live: %w", err)
		}
	}

	// Shared history: pull chats in and freshen foreign traces before starting.
	if err := historyPreRun(mgr, acc); err != nil {
		return err
	}
	startedAt := time.Now()

	// Record the run before exec so sessions can see it.
	store := runs.NewStore()
	runArgsHash := runs.ArgsHash(freebuffArgs)
	cwd, _ := os.Getwd()
	pid := os.Getpid()
	chatID := continuedChatID(freebuffArgs)

	// Two sessions writing the same chat would overwrite run-state.json.
	if err := ensureChatUnused(store, chatID, pid, force); err != nil {
		return err
	}

	if err := store.Start(acc.Key, pid, cwd, runArgsHash, chatID); err != nil {
		return fmt.Errorf("recording run: %w", err)
	}
	defer store.Stop(pid)

	// Resolve binary
	binaryPath, err := freebuff.ResolveBinary()
	if err != nil {
		return fmt.Errorf("finding freebuff: %w", err)
	}

	fmt.Fprintf(os.Stderr, "Running freebuff as %s (%s)\n", registry.Sanitize(acc.Email), acc.UserID)
	fmt.Fprintf(os.Stderr, "  Binary: %s\n", binaryPath)
	fmt.Fprintf(os.Stderr, "  Config: %s\n", acc.ConfigDir)
	fmt.Fprintf(os.Stderr, "  Args: %v\n", freebuffArgs)

	runErr := freebuff.Run(acc.ConfigDir, freebuffArgs)

	// Merge the session's chats and prompt history back into the shared store.
	if err := historyPostRun(mgr, acc, startedAt); err != nil && runErr == nil {
		return err
	}
	return runErr
}

// continuedChatID returns the chat id a `--continue` invocation would resume.
func continuedChatID(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if after, ok := strings.CutPrefix(arg, "--continue="); ok {
			return after
		}
		if arg == "--continue" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// ensureChatUnused rejects resuming a chat that another live session holds,
// because both would write the same run-state.json.
func ensureChatUnused(store *runs.Store, chatID string, pid int, force bool) error {
	if chatID == "" || force {
		return nil
	}
	live, err := store.List()
	if err != nil {
		return fmt.Errorf("checking running sessions: %w", err)
	}
	for _, r := range live {
		if r.ChatID == chatID && r.PID != pid {
			return fmt.Errorf("chat %s is already in use by pid %d; pass --force to continue anyway", chatID, r.PID)
		}
	}
	return nil
}
