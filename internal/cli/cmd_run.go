package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func (a *App) cmdRunWithAccount(mgr *registry.Manager) error {
	accountKey := ""
	force := false
	checkBalance := true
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
		if arg == "--no-credits" {
			checkBalance = false
			continue
		}
		if arg == "--" {
			freebuffArgs = a.args[i+1:]
			break
		}
		return fmt.Errorf("usage: freebuff-auth run [-a <account>] [--force] [--no-credits] [-- <freebuff-args>]")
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

	return runAccount(mgr, acc, freebuffArgs, force, accountKey == "", checkBalance)
}

// runAccount validates the profile, records the session and execs Freebuff.
// syncLive mirrors credentials to the live config dir; `run -a` keeps it false
// so parallel runs never touch global state.
// checkBalance shows the account's hours in the banner (it never blocks the run).
func runAccount(mgr *registry.Manager, acc *registry.Account, freebuffArgs []string, force, syncLive, checkBalance bool) error {
	// Verify profile is still valid
	if err := registry.VerifyProfile(*acc); err != nil {
		return err
	}
	// Offer to install Freebuff before anything is recorded or synced.
	if _, err := ensureFreebuff(); err != nil {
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

	// In shared mode a bare --continue is ambiguous: Freebuff would pick whichever
	// chat was written last, possibly one another session is holding. Resolve it
	// here so the busy-chat guard can see the id.
	if resolved, err := resolveContinueChat(mgr, freebuffArgs); err != nil {
		return err
	} else {
		freebuffArgs = resolved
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

	var bal *runBalance
	if checkBalance {
		bal = runBalanceInfo(mgr, *acc)
	}
	printRunBanner(*acc, binaryPath, freebuffArgs, bal)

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

// resolveContinueChat rewrites a bare `--continue` into `--continue <id>` when
// shared history is on, matching how Freebuff itself would choose the chat but
// making the choice visible to the concurrency guard. Anything else is returned
// unchanged, including an explicit id.
func resolveContinueChat(mgr *registry.Manager, args []string) ([]string, error) {
	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return args, err
	}
	if cfg.Mode() == config.HistoryOff {
		return args, nil
	}

	for i, arg := range args {
		if arg != "--continue" {
			continue
		}
		// An explicit id, or a flag, means this is not the bare form.
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return args, nil
		}
		cwd, err := os.Getwd()
		if err != nil {
			return args, nil
		}
		id, err := history.Layout{Home: mgr.Root}.MostRecentChat(filepath.Base(cwd))
		if err != nil {
			return args, err
		}
		if id == "" {
			return args, nil
		}
		resolved := make([]string, 0, len(args)+1)
		resolved = append(resolved, args[:i+1]...)
		resolved = append(resolved, id)
		return append(resolved, args[i+1:]...), nil
	}
	return args, nil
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
