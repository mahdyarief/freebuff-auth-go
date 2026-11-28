package cli

import (
	"fmt"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func (a *App) statusWithSessions(mgr *registry.Manager) error {
	state, err := mgr.List()
	if err != nil {
		return err
	}

	var records []runs.RunRecord
	if s := runs.NewStore(); s != nil {
		records, _ = s.List()
	}

	if a.jsonMode {
		accounts := make([]map[string]interface{}, 0, len(state.Accounts))
		for _, acc := range state.Accounts {
			accounts = append(accounts, map[string]interface{}{
				"key":             acc.Key,
				"user_id":         acc.UserID,
				"email":           acc.Email,
				"name":            acc.Name,
				"alias":           acc.Alias,
				"config_dir":      acc.ConfigDir,
				"active":          acc.Key == state.Active,
				"created_at_unix": acc.CreatedAtUnix,
			})
		}
		sessions := make([]map[string]interface{}, 0, len(records))
		for _, r := range records {
			sessions = append(sessions, map[string]interface{}{
				"account_key": r.AccountKey,
				"pid":         r.PID,
				"started_at":  r.StartedAt,
				"cwd":         r.CWD,
				"args_hash":   r.ArgsHash,
				"chat_id":     r.ChatID,
			})
		}
		return a.jsonOutput(true, map[string]interface{}{
			"accounts": accounts,
			"active":   state.Active,
			"sessions": sessions,
		})
	}

	fmt.Println("Accounts:")
	fmt.Println()
	for i, acc := range state.Accounts {
		active := ""
		if acc.Key == state.Active {
			active = " [ACTIVE]"
		}
		fmt.Printf("%d. %s <%s>%s\n", i+1, acc.Email, acc.UserID, active)
		if acc.Alias != "" {
			fmt.Printf("   Alias: %s\n", acc.Alias)
		}
		if acc.Name != "" {
			fmt.Printf("   Name: %s\n", acc.Name)
		}
		fmt.Printf("   Profile: %s\n", acc.ConfigDir)
		if acc.CreatedAtUnix > 0 {
			fmt.Printf("   Added: %s\n", registry.AddedAtLocal(acc.CreatedAtUnix))
		}
		fmt.Println()
	}

	if len(records) > 0 {
		fmt.Println("Running sessions:")
		fmt.Println()
		for _, r := range records {
			fmt.Printf("PID %d\n", r.PID)
			fmt.Printf("  Account: %s\n", r.AccountKey)
			fmt.Printf("  Started: %s\n", r.StartedAt)
			fmt.Printf("  CWD: %s\n", r.CWD)
			if r.ArgsHash != "" {
				fmt.Printf("  Args hash: %s\n", r.ArgsHash)
			}
			if r.ChatID != "" {
				fmt.Printf("  Chat: %s\n", r.ChatID)
			}
			fmt.Println()
		}
	}

	return nil
}
