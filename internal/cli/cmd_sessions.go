package cli

import (
	"fmt"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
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

	if a.jsonMode {
		out := make([]map[string]interface{}, 0, len(records))
		for _, r := range records {
			out = append(out, map[string]interface{}{
				"account_key":  r.AccountKey,
				"account_name": sessionAccountName(&state, r.AccountKey),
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

	printSessionTable(ui.Out, &state, records)
	if len(records) == 0 {
		ui.Out.Println()
		ui.Out.Hints([2]string{"freebuff-auth run -a <name>", "start one; each account can run in its own terminal"})
	}
	return nil
}

func sessionAccountName(state *registry.State, key string) string {
	for _, acc := range state.Accounts {
		if acc.Key == key {
			return runs.NameForAccount(acc)
		}
	}
	return key
}

// printSessionTable lists running sessions, or says there are none.
func printSessionTable(s *ui.Stream, state *registry.State, records []runs.RunRecord) {
	if len(records) == 0 {
		s.Printf("  %s\n", s.Dim("No running sessions."))
		return
	}
	s.Printf("%s  %s\n", s.Bold("Running sessions"), s.Dim(fmt.Sprint(len(records))))
	t := ui.Table{Columns: []ui.Column{
		{Header: "PID", Align: ui.Right},
		{Header: "ACCOUNT"},
		{Header: "STARTED"},
		{Header: "DIRECTORY", Max: 44},
		{Header: "CHAT"},
	}}
	for _, r := range records {
		name := registry.Sanitize(ui.Truncate(sessionAccountName(state, r.AccountKey), 24))
		t.Rows = append(t.Rows, []string{
			s.Dim(fmt.Sprint(r.PID)),
			s.Accent(name),
			s.Dim(sinceLabel(r.StartedAt)),
			ui.Truncate(r.CWD, 44),
			s.Dim(r.ChatID),
		})
	}
	t.Print(s)
}

// sinceLabel turns an RFC 3339 timestamp into "5m ago" style text.
func sinceLabel(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t, err = time.Parse(time.RFC3339Nano, ts)
	}
	if err != nil {
		return ts
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm ago", int(d.Hours()), int(d.Minutes())%60)
	default:
		return t.Local().Format("2006-01-02 15:04")
	}
}
