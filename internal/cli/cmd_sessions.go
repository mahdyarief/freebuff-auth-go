package cli

import (
	"fmt"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func (a *App) cmdSessions(mgr *registry.Manager) error {
	var records []runs.RunRecord
	if s := runs.NewStore(); s != nil {
		records, _ = s.List()
	}

	// Sessions show the display name of their account, like list/current do.
	state, err := mgr.List()
	if err != nil {
		return err
	}
	displayName := func(key string) string {
		for _, acc := range state.Accounts {
			if acc.Key == key {
				return runs.NameForAccount(acc)
			}
		}
		return key
	}

	if a.jsonMode {
		out := make([]map[string]interface{}, 0, len(records))
		for _, r := range records {
			out = append(out, map[string]interface{}{
				"account_key":  r.AccountKey,
				"account_name": displayName(r.AccountKey),
				"pid":          r.PID,
				"started_at":   r.StartedAt,
				"cwd":          r.CWD,
				"args_hash":    r.ArgsHash,
				"chat_id":      r.ChatID,
			})
		}
		return a.jsonOutput(true, map[string]interface{}{
			"sessions": out,
		})
	}

	if len(records) == 0 {
		fmt.Println("No running sessions.")
		return nil
	}

	fmt.Println("Running sessions:")
	fmt.Println()
	for _, r := range records {
		fmt.Printf("PID %d\n", r.PID)
		fmt.Printf("  Account: %s (%s)\n", displayName(r.AccountKey), r.AccountKey)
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
	return nil
}
