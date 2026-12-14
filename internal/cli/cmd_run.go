package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

func (a *App) cmdRunWithAccount(mgr *registry.Manager) error {
	accountKey := ""
	busy := ""
	continueID := ""
	hasContinue := false
	checkBalance := true
	freebuffArgs := []string{}
	start := 1
	auto := len(a.args) > 1 && a.args[1] == "auto"
	if auto {
		start = 2
	}

	for i := start; i < len(a.args); i++ {
		arg := a.args[i]
		if arg == "-a" || arg == "--account" {
			if i+1 >= len(a.args) {
				return fmt.Errorf("usage: freebuff-auth run -a <account> [-- <freebuff-args>]")
			}
			i++
			accountKey = a.args[i]
			continue
		}
		if arg == "--continue" {
			if hasContinue {
				return fmt.Errorf("pass --continue once")
			}
			hasContinue = true
			if i+1 >= len(a.args) || strings.HasPrefix(a.args[i+1], "-") || strings.TrimSpace(a.args[i+1]) == "" {
				return fmt.Errorf("usage: freebuff-auth run [auto | -a <account>] --continue <chat-id>")
			}
			i++
			continueID = strings.TrimSpace(a.args[i])
			continue
		}
		if after, ok := strings.CutPrefix(arg, "--continue="); ok {
			if hasContinue {
				return fmt.Errorf("pass --continue once")
			}
			hasContinue = true
			continueID = strings.TrimSpace(after)
			if continueID == "" {
				return fmt.Errorf("usage: freebuff-auth run [auto | -a <account>] --continue <chat-id>")
			}
			continue
		}
		if arg == "--force" {
			busy = config.BusyForce
			continue
		}
		if arg == "--fork" {
			busy = config.BusyFork
			continue
		}
		if arg == "--no-credits" {
			checkBalance = false
			continue
		}
		if arg == "--" {
			rest := a.args[i+1:]
			if hasContinue && (continuedChatID(rest) != "" || hasContinueArg(rest)) {
				return fmt.Errorf("pass --continue once")
			}
			freebuffArgs = rest
			break
		}
		return fmt.Errorf("usage: freebuff-auth run [auto | -a <account>] [--continue <chat-id>] [--fork|--force] [--no-credits] [-- <freebuff-args>]")
	}
	if hasContinue {
		freebuffArgs = append([]string{"--continue", continueID}, freebuffArgs...)
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}

	var acc *registry.Account
	if auto && accountKey != "" {
		return fmt.Errorf("usage: run auto picks the account itself; drop -a")
	}
	if auto {
		if acc, err = a.pickAutoAccount(mgr, &state); err != nil {
			return err
		}
		defer runs.NewStore().Stop(os.Getpid()) // drop the claim if runAccount fails early
		// Like -a: never touch the active account, so parallel autos are safe.
		return runAccount(mgr, acc, freebuffArgs, busy, false, checkBalance)
	}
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

	return runAccount(mgr, acc, freebuffArgs, busy, accountKey == "", checkBalance)
}

// runAccount validates the profile, records the session and execs Freebuff.
// syncLive mirrors credentials to the live config dir; `run -a` keeps it false
// so parallel runs never touch global state.
// busy overrides history.on_busy_chat ("" keeps the config value).
// checkBalance shows the account's hours in the banner (it never blocks the run).
func runAccount(mgr *registry.Manager, acc *registry.Account, freebuffArgs []string, busy string, syncLive, checkBalance bool) error {
	// Verify profile is still valid
	if err := registry.VerifyProfile(*acc); err != nil {
		return err
	}
	// Offer to install Freebuff before anything is recorded or synced.
	if _, err := ensureFreebuff(); err != nil {
		return err
	}
	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return err
	}
	if busy == "" {
		busy = cfg.BusyChat()
	}

	if syncLive {
		// Only the account that owns the live profile may adopt its device;
		// any other account keeps its own, so two accounts never share one id.
		if err := mgr.AdoptLiveDeviceKey(acc.ConfigDir, acc.Original); err != nil {
			return fmt.Errorf("adopting the live device key: %w", err)
		}
		if err := mgr.SyncAccountToLive(*acc); err != nil {
			return fmt.Errorf("syncing to live: %w", err)
		}
	}
	// Each account runs with its own device identity so `run -a` never
	// presents another account's device to the server.
	if err := mgr.EnsureDeviceKey(acc.ConfigDir); err != nil {
		return fmt.Errorf("preparing the device key: %w", err)
	}

	// Shared history: pull chats in and freshen foreign traces before starting.
	if err := historyPreRun(mgr, acc); err != nil {
		return err
	}

	// A bare --continue lets Freebuff pick whichever chat was written last,
	// possibly one another session is holding. Resolve it here, by Freebuff's
	// own rule, so the busy-chat guard can see the id.
	freebuffArgs = resolveContinueChat(acc.ConfigDir, freebuffArgs)
	startedAt := time.Now()

	// Record the run before exec so sessions can see it.
	store := runs.NewStore()
	cwd, _ := os.Getwd()
	pid := os.Getpid()
	layout := history.Layout{Home: mgr.Root}

	// Two sessions writing the same chat overwrite each other's transcript.
	chatID := continuedChatID(freebuffArgs)
	if chatID != "" && busy != config.BusyForce {
		holder, err := chatHolder(store, chatID, pid)
		if err != nil {
			return err
		}
		if holder != 0 {
			if busy != config.BusyFork {
				return fmt.Errorf("chat %s is already in use by another session (pid %d); "+
					"pass --fork to continue in a copy, or --force to share it anyway (the sessions would overwrite each other)", chatID, holder)
			}
			forkID, err := forkBusyChat(layout, acc, chatID, pid, holder)
			if err != nil {
				return err
			}
			ui.Err.Info("Chat %s is open in another session (pid %d); continuing in a copy: %s", chatID, holder, forkID)
			freebuffArgs = replaceContinueID(freebuffArgs, forkID)
			chatID = forkID
		}
	}

	if err := store.Start(acc.Key, pid, cwd, runs.ArgsHash(freebuffArgs), chatID); err != nil {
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
	if st, err := mgr.List(); err == nil {
		if others := sharedLoginOf(&st, acc.Key); len(others) > 0 {
			ui.Err.Warn("This account shares its login with %s, so Freebuff signs in as one account for all of them. Fix: freebuff-auth relogin %d",
				joinNums(others), AccountNumber(&st, acc.Key))
		}
	}

	// Watch the chats while Freebuff runs: a branch another session overwrites
	// (picked inside the TUI, or by a plain `freebuff`) is kept as a fork.
	var guard *history.Guard
	if cfg.GuardEnabled() {
		guard = &history.Guard{Layout: layout, ProfileDir: acc.ConfigDir, Interval: guardInterval(), PID: pid, Account: acc.Key}
		guard.Start(chatID)
	}

	runErr := freebuff.Run(acc.ConfigDir, freebuffArgs)

	if guard != nil {
		forks, _ := guard.Stop()
		printGuardNotice(mgr, acc, forks)
	}

	// Merge the session's chats and prompt history back into the shared store.
	if err := historyPostRun(mgr, acc, startedAt); err != nil && runErr == nil {
		return err
	}
	return runErr
}

// guardInterval is how often the chat guard looks (the sandbox may shorten it).
func guardInterval() time.Duration {
	if sandbox.Enabled() {
		if ms, err := strconv.Atoi(os.Getenv("FREEBUFF_AUTH_TEST_GUARD_MS")); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return 2 * time.Second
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

// forkBusyChat copies a busy chat into a new one for this session.
func forkBusyChat(layout history.Layout, acc *registry.Account, chatID string, pid, holder int) (string, error) {
	src := history.FindChat(acc.ConfigDir, chatID)
	if src == "" {
		return "", fmt.Errorf("chat %s not found in this account's profile, so it cannot be forked", chatID)
	}
	res, err := layout.ForkChat(filepath.Dir(src), src, history.ForkOptions{
		From: chatID, Sessions: []int{holder, pid}, Account: acc.Key,
	})
	if err != nil {
		return "", fmt.Errorf("forking chat %s: %w", chatID, err)
	}
	return res.ID, nil
}

// replaceContinueID points the --continue argument at another chat.
func replaceContinueID(args []string, id string) []string {
	out := append([]string(nil), args...)
	for i, arg := range out {
		if strings.HasPrefix(arg, "--continue=") {
			out[i] = "--continue=" + id
			return out
		}
		if arg == "--continue" && i+1 < len(out) {
			out[i+1] = id
			return out
		}
	}
	return out
}

// printGuardNotice tells the user, after Freebuff has given the terminal back,
// which branches were saved as forks.
func printGuardNotice(mgr *registry.Manager, acc *registry.Account, forks []history.GuardFork) {
	if len(forks) == 0 {
		return
	}
	query := acc.Alias
	if query == "" {
		if state, err := mgr.List(); err == nil {
			query = fmt.Sprint(AccountNumber(&state, acc.Key))
		}
	}
	s := ui.Err
	for _, f := range forks {
		name := f.Chat
		if f.Title != "" {
			name = fmt.Sprintf("%q", f.Title)
		}
		s.Println()
		s.Printf("%s Chat %s was also written by another session.\n", s.Yellow(ui.SymWarn), name)
		s.Printf("  The version it overwrote is saved as chat %s.\n", s.Bold(f.Fork))
		s.Hints([2]string{"freebuff-auth run -a " + query + " -- --continue " + f.Fork, "continue that version"})
	}
	s.Hints([2]string{"freebuff-auth history conflicts", "list every saved fork"})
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

// hasContinueArg reports whether args contain a `--continue` flag.
func hasContinueArg(args []string) bool {
	for _, arg := range args {
		if arg == "--continue" || strings.HasPrefix(arg, "--continue=") {
			return true
		}
	}
	return false
}

// resolveContinueChat rewrites a bare `--continue` into `--continue <id>`,
// choosing the chat exactly as Freebuff would (newest transcript in the
// current project of this profile). Anything else is returned unchanged.
func resolveContinueChat(profileDir string, args []string) []string {
	for i, arg := range args {
		if arg != "--continue" {
			continue
		}
		// An explicit id, or a flag, means this is not the bare form.
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return args
		}
		cwd, err := os.Getwd()
		if err != nil {
			return args
		}
		id := history.MostRecentChatIn(profileDir, filepath.Base(cwd))
		if id == "" {
			return args
		}
		resolved := make([]string, 0, len(args)+1)
		resolved = append(resolved, args[:i+1]...)
		resolved = append(resolved, id)
		return append(resolved, args[i+1:]...)
	}
	return args
}
