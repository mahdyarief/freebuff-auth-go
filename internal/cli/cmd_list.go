package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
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
		fmt.Fprintln(os.Stderr, "No accounts registered.")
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

	// In JSON mode stdout must carry nothing but the document, so the table is
	// only painted for humans.
	if !a.jsonMode {
		for i, acc := range rows {
			isActive := acc.Key == activeKey
			prefix := "  "
			if isActive {
				prefix = "> "
			}

			name := ""
			if acc.Alias != "" {
				name = acc.Alias
			} else {
				name = acc.Email
			}
			line := fmt.Sprintf("%s%d. %s <%s>", prefix, i+1, name, acc.UserID)
			if isActive {
				line += " [active]"
			}
			if b, ok := balances[acc.Key]; ok {
				line += fmt.Sprintf("  Bucks: %s", b)
			}
			fmt.Println(line)

			if acc.Name != "" && acc.Alias == "" {
				fmt.Fprintf(os.Stderr, "   Name: %s\n", acc.Name)
			}
			fmt.Fprintf(os.Stderr, "   Config: %s\n", acc.ConfigDir)

			if acc.CreatedAtUnix > 0 {
				fmt.Fprintf(os.Stderr, "   Added: %s\n", registry.AddedAtLocal(acc.CreatedAtUnix))
			}
		}
	}

	if a.jsonMode {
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

	if sharedNote != "" {
		fmt.Printf("\nNote: %s\n", sharedNote)
	}

	return nil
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

		fmt.Printf("Added account %s (%s)\n", acc.Email, acc.UserID)
		if alias != "" {
			fmt.Printf("  Alias: %s\n", alias)
		}
		fmt.Printf("  Key: %s\n", acc.Key)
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

	// Log in inside a fresh, isolated profile so the live dir is untouched.
	loginDir, err := mgr.SnapshotOriginal("login-" + strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		return fmt.Errorf("creating login profile: %w", err)
	}

	fmt.Fprintf(os.Stderr, "Logging in to Freebuff in %s\n", loginDir)
	if err := freebuff.Run(loginDir, []string{"login"}); err != nil {
		return fmt.Errorf("freebuff login failed: %w", err)
	}

	profile, err := registry.ReadProfile(loginDir)
	if err != nil {
		return fmt.Errorf("reading profile: %w", err)
	}
	if profile == nil {
		return fmt.Errorf("freebuff login produced no credentials.json in %s", loginDir)
	}

	return mgr.Edit(func(state *registry.State) error {
		acc, err := registry.Register(state, *profile, loginDir, false, alias)
		if err != nil {
			return err
		}
		if err := historyAdoptProfile(mgr, acc); err != nil {
			return err
		}

		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account": acc,
			})
		}

		fmt.Printf("Logged in as %s (%s)\n", acc.Email, acc.UserID)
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

	// Import: copy profile to managed directory
	importDir, err := mgr.SnapshotOriginal("import-" + profile.ID[:8])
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

		fmt.Printf("Imported account %s (%s)\n", acc.Email, acc.UserID)
		fmt.Printf("  From: %s\n", profileDir)
		fmt.Printf("  To: %s\n", importDir)
		return nil
	})
}

func (a *App) cmdUsage(mgr *registry.Manager) error {
	fmt.Println(`Freebuff-auth is a multi-account manager for the Freebuff CLI.

It allows you to:
- Register multiple Freebuff accounts
- Switch between accounts easily
- Share chat history across accounts (opt-in)
- Run Freebuff with any account

Quick start:
  freebuff-auth login          # Login and register your first account
  freebuff-auth list           # List all registered accounts
  freebuff-auth switch 2       # Switch to account #2
  freebuff-auth run -- --help  # Run freebuff with current account

Use "freebuff-auth help" for a list of all commands.`)
	return nil
}
