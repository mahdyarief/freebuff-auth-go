package cli

import (
	"fmt"
	"path/filepath"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// chatGuardLock serializes the chat holder check and store.Start across
// processes, including run auto. The caller must call the returned release
// function before exec so other runs are not blocked for the whole session.
func chatGuardLock(mgr *registry.Manager) (func(), error) {
	if mgr == nil {
		return nil, fmt.Errorf("chat guard: missing manager")
	}
	if err := mgr.EnsureRoot(); err != nil {
		return nil, err
	}
	lock, err := registry.Lock(filepath.Join(mgr.Root, ".chat-guard.lock"))
	if err != nil {
		return nil, fmt.Errorf("chat guard: taking lock: %w", err)
	}
	return func() { lock.Release() }, nil
}

// chatHolder returns the pid of another live session holding chatID, or 0.
func chatHolder(store *runs.Store, chatID string, pid int) (int, error) {
	live, err := store.List()
	if err != nil {
		return 0, fmt.Errorf("checking running sessions: %w", err)
	}
	for _, r := range live {
		if r.ChatID == chatID && r.PID != pid {
			return r.PID, nil
		}
	}
	return 0, nil
}

// chatGuard atomically checks whether chatID is held, applies force/fork, and
// records this run's claim with store.Start while holding the cross-process
// lock. It returns the chat id to continue with and the (possibly rewritten)
// freebuff args.
func chatGuard(mgr *registry.Manager, store *runs.Store, acc *registry.Account, freebuffArgs []string, busy string, pid int, cwd string, layout history.Layout) (string, []string, error) {
	chatID := continuedChatID(freebuffArgs)

	unlock, err := chatGuardLock(mgr)
	if err != nil {
		return chatID, freebuffArgs, err
	}
	defer unlock()

	if chatID != "" && busy != config.BusyForce {
		holder, err := chatHolder(store, chatID, pid)
		if err != nil {
			return chatID, freebuffArgs, err
		}
		if holder != 0 {
			if busy != config.BusyFork {
				return chatID, freebuffArgs, fmt.Errorf("chat %s is already in use by another session (pid %d); "+
					"pass --fork to continue in a copy, or --force to share it anyway (the sessions would overwrite each other)", chatID, holder)
			}
			forkID, err := forkBusyChat(layout, acc, chatID, pid, holder)
			if err != nil {
				return chatID, freebuffArgs, err
			}
			ui.Err.Info("Chat %s is open in another session (pid %d); continuing in a copy: %s", chatID, holder, forkID)
			freebuffArgs = replaceContinueID(freebuffArgs, forkID)
			chatID = forkID
		}
	}

	if err := store.Start(acc.Key, pid, cwd, runs.ArgsHash(freebuffArgs), chatID); err != nil {
		return chatID, freebuffArgs, fmt.Errorf("recording run: %w", err)
	}
	return chatID, freebuffArgs, nil
}
