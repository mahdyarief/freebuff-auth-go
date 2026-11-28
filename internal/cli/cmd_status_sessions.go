package cli

import (
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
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

	out := ui.Out
	if len(state.Accounts) == 0 {
		out.Printf("%s\n\n", out.Dim("No accounts registered yet."))
		out.Hints([2]string{"freebuff-auth login --alias work", "log in a new account"})
		return nil
	}

	sub := []string{plural(len(state.Accounts), "account", "accounts")}
	if h := historyLabel(mgr.Root); h != "" {
		sub = append(sub, h)
	}
	out.Title("freebuff-auth status", strings.Join(sub, " "+ui.SymDot+" "))
	out.Println()

	counts := map[string]int{}
	for _, r := range records {
		counts[r.AccountKey]++
	}
	accountTable(out, &state, state.Accounts, accountTableOpts{activeKey: state.Active, running: counts}).Print(out)
	out.Println()
	printSessionTable(out, &state, records)
	return nil
}
