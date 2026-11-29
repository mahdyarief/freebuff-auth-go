package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

func (a *App) cmdList(mgr *registry.Manager) error {
	activeOnly := false
	noCredits := false
	refresh := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--active":
			activeOnly = true
		case "--no-credits":
			noCredits = true
		case "--refresh":
			refresh = true
		default:
			return fmt.Errorf("usage: freebuff-auth list [--active] [--no-credits] [--refresh]")
		}
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}

	if len(state.Accounts) == 0 {
		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"accounts": []interface{}{},
			})
		}
		s := ui.Out
		s.Printf("%s\n\n", s.Dim("No accounts registered yet."))
		s.Hints(
			[2]string{"freebuff-auth login --alias work", "log in a new account"},
			[2]string{"freebuff-auth add", "or register the profile Freebuff already uses"},
		)
		return nil
	}

	activeKey := state.Active
	if activeKey == "" && len(state.Accounts) > 0 {
		activeKey = state.Accounts[0].Key
	}

	rows := state.Accounts
	if activeOnly {
		rows = nil
		for _, acc := range state.Accounts {
			if acc.Key == activeKey {
				rows = append(rows, acc)
			}
		}
	}

	// The Bucks column is fetched from the balance endpoint unless disabled.
	balances, sharedNote := a.listBalances(mgr, rows, noCredits, refresh)

	if !a.jsonMode {
		a.printAccountList(mgr, &state, rows, activeKey, balances, sharedNote, noCredits)
		return nil
	}

	{
		accounts := make([]map[string]interface{}, 0, len(rows))
		for _, acc := range rows {
			entry := map[string]interface{}{
				"key":             acc.Key,
				"user_id":         acc.UserID,
				"email":           acc.Email,
				"name":            acc.Name,
				"alias":           acc.Alias,
				"config_dir":      acc.ConfigDir,
				"active":          acc.Key == activeKey,
				"created_at_unix": acc.CreatedAtUnix,
			}
			if creditsJSON, ok := balancesJSON[acc.Key]; ok {
				entry["credits"] = creditsJSON
			}
			accounts = append(accounts, entry)
		}
		out := map[string]interface{}{
			"accounts": accounts,
			"active":   activeKey,
		}
		if sharedNote != "" {
			out["credits_note"] = sharedNote
		}
		return a.jsonOutput(true, out)
	}
}

// printAccountList paints the human view of `list`.
func (a *App) printAccountList(mgr *registry.Manager, state *registry.State, rows []registry.Account,
	activeKey string, balances map[string]string, sharedNote string, noCredits bool) {
	s := ui.Out

	subtitle := []string{plural(len(state.Accounts), "account", "accounts")}
	running := runningCounts()
	if n := len(running); n > 0 {
		total := 0
		for _, c := range running {
			total += c
		}
		subtitle = append(subtitle, plural(total, "session", "sessions")+" running")
	}
	if h := historyLabel(mgr.Root); h != "" {
		subtitle = append(subtitle, h)
	}
	s.Title("freebuff-auth", strings.Join(subtitle, " "+ui.SymDot+" "))
	s.Println()

	var bucks map[string]string
	if len(balances) > 0 {
		bucks = balances
	}
	accountTable(s, state, rows, accountTableOpts{activeKey: activeKey, balances: bucks, resets: balancesResets, running: running}).Print(s)
	s.Println()

	legend := []string{s.Green(ui.SymActive) + " active"}
	if bucks != nil {
		legend = append(legend, "Bucks = Freebucks you can spend now", "Hours = Bucks ÷ 5, as Freebuff shows it", s.Dim("*")+" cached")
	}
	s.Printf("  %s\n", s.Dim(strings.Join(legend, "   ")))
	if sharedNote != "" {
		s.Printf("  %s %s\n", s.Yellow(ui.SymWarn), sharedNote)
	}
	if bucks == nil && !noCredits {
		s.Printf("  %s\n", s.Dim("Bucks are off (config credits.in_list=false)."))
	}
	warnSharedLogins(s, state)
	s.Println()
	s.Hints(
		[2]string{"freebuff-auth run -a <name>", "run any account, in parallel"},
		[2]string{"freebuff-switch", "pick and switch interactively"},
	)
}

func (a *App) cmdAdd(mgr *registry.Manager) error {
	positionals, alias, err := splitAlias(a.args[1:])
	if err != nil {
		return err
	}
	if len(positionals) > 1 {
		return fmt.Errorf("usage: freebuff-auth add [<profile-dir>] [--alias NAME]")
	}

	// With no directory argument the default live profile is registered.
	profileDir := mgr.OriginalDir
	if len(positionals) == 1 {
		profileDir = positionals[0]
	}

	profile, err := registry.ReadProfile(profileDir)
	if err != nil {
		return fmt.Errorf("reading profile: %w", err)
	}
	if profile == nil {
		return fmt.Errorf("no valid credentials.json found in %s", profileDir)
	}

	return mgr.Edit(func(state *registry.State) error {
		acc, err := registry.Register(state, *profile, profileDir, false, alias)
		if err != nil {
			return err
		}
		// Shared history: a new account inherits existing chats.
		if err := historyAdoptProfile(mgr, acc); err != nil {
			return err
		}

		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account": acc,
			})
		}

		ui.Out.Success("Added %s", who(ui.Out, acc))
		ui.Out.KV([2]string{"Profile", acc.ConfigDir}, [2]string{"User id", acc.UserID})
		return nil
	})
}

func (a *App) cmdLogin(mgr *registry.Manager) error {
	alias := ""
	for i := 1; i < len(a.args); i++ {
		arg := a.args[i]
		if after, ok := strings.CutPrefix(arg, "--alias="); ok {
			alias = after
			continue
		}
		if arg == "--alias" {
			if i+1 >= len(a.args) {
				return fmt.Errorf("--alias requires a value")
			}
			i++
			alias = a.args[i]
			continue
		}
		if arg == "--run" {
			continue
		}
		return fmt.Errorf("usage: freebuff-auth login [--alias NAME]")
	}

	// Freebuff does the login; offer to install it before creating a profile.
	if _, err := ensureFreebuff(); err != nil {
		return err
	}

	// Log in inside a fresh, empty profile. Nothing is copied from the live
	// profile: a copied token would make this account sign in as the live one.
	loginDir, err := mgr.NewLoginProfile("login-" + strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		return fmt.Errorf("creating login profile: %w%s", err, loginRetryHint)
	}
	// Until the account is registered, any failure removes the new folder
	// (and whatever login Freebuff saved for it), so a retry starts clean.
	registered := false
	defer func() {
		if !registered {
			_ = mgr.DiscardLoginProfile(loginDir)
		}
	}()

	ui.Err.Info("Opening Freebuff login in a new profile %s", ui.Err.Dim(loginDir))
	if err := freebuff.Run(loginDir, []string{"login"}); err != nil {
		return fmt.Errorf("freebuff login failed: %w%s", err, loginRetryHint)
	}

	profile, err := registry.ReadProfile(loginDir)
	if err != nil {
		return fmt.Errorf("reading the new login: %w%s", err, loginRetryHint)
	}
	if profile == nil {
		return fmt.Errorf("freebuff login finished without signing in (no credentials.json)%s", loginRetryHint)
	}

	return mgr.Edit(func(state *registry.State) error {
		acc, err := registry.Register(state, *profile, loginDir, false, alias)
		if err != nil {
			return err
		}
		registered = true
		if err := historyAdoptProfile(mgr, acc); err != nil {
			return err
		}

		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account": acc,
			})
		}

		ui.Out.Success("Logged in as %s", who(ui.Out, acc))
		warnSharedLogins(ui.Out, state)
		ui.Out.Hints(
			[2]string{"freebuff-auth run -a " + accountLabel(acc), "start Freebuff with it"},
			[2]string{"freebuff-auth switch " + accountLabel(acc), "make it the default"},
		)
		return nil
	})
}

func (a *App) cmdImport(mgr *registry.Manager) error {
	positionals, alias, err := splitAlias(a.args[1:])
	if err != nil {
		return err
	}
	if len(positionals) != 1 {
		return fmt.Errorf("usage: freebuff-auth import <profile-dir> [--alias NAME]")
	}

	profileDir := positionals[0]

	profile, err := registry.ReadProfile(profileDir)
	if err != nil {
		return fmt.Errorf("reading profile: %w", err)
	}
	if profile == nil {
		return fmt.Errorf("no valid credentials.json found in %s", profileDir)
	}

	// Import: copy that profile (with its own token) to a managed directory.
	importDir, err := mgr.CopyProfile(profileDir, "import-"+profile.ID[:8])
	if err != nil {
		return fmt.Errorf("creating import directory: %w", err)
	}

	return mgr.Edit(func(state *registry.State) error {
		acc, err := registry.Register(state, *profile, importDir, false, alias)
		if err != nil {
			return err
		}
		if err := historyAdoptProfile(mgr, acc); err != nil {
			return err
		}

		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account":  acc,
				"imported": importDir,
			})
		}

		ui.Out.Success("Imported %s", who(ui.Out, acc))
		ui.Out.KV([2]string{"From", profileDir}, [2]string{"Profile", importDir})
		return nil
	})
}

func (a *App) cmdUsage(mgr *registry.Manager) error {
	s := ui.Out
	s.Printf("%s  %s\n\n", s.AccentBold("freebuff-auth"), "several Freebuff accounts on one machine")
	s.Println(s.Bold("Get started"))
	s.Hints(
		[2]string{"freebuff-auth login --alias work", "log in an account in its own profile"},
		[2]string{"freebuff-auth login --alias personal", "…and another one"},
		[2]string{"freebuff-auth list", "accounts, Bucks and running sessions"},
		[2]string{"freebuff-auth run -a work", "run Freebuff as work (parallel-safe)"},
		[2]string{"freebuff-switch", "pick the default account interactively"},
	)
	s.Println()
	s.Println(s.Bold("Optional"))
	s.Hints(
		[2]string{"freebuff-auth history enable --yes", "one chat history for every account"},
		[2]string{"freebuff-auth credits --all", "Freebucks detail per account"},
	)
	s.Printf("\n%s\n", s.Dim(`All commands: freebuff-auth help · details: freebuff-auth <command> --help`))
	return nil
}

// loginRetryHint ends every login error: nothing was registered and the new
// folder was removed, so the user can simply try again.
const loginRetryHint = "\nNothing was saved; run freebuff-auth login again, or freebuff-auth doctor to check this machine"
