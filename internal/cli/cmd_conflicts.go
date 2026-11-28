package cli

import (
	"fmt"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// historyConflicts lists the forks the chat guard (or a sync conflict) saved,
// or forgets one with --clear. Forgetting never deletes the chat.
func (a *App) historyConflicts(mgr *registry.Manager, args []string) error {
	layout := history.Layout{Home: mgr.Root}
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--clear":
		if err := layout.ClearConflict(args[1]); err != nil {
			return err
		}
		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{"cleared": args[1]})
		}
		ui.Out.Success("Forgot fork %s (the chat itself is still in /history)", args[1])
		return nil
	default:
		return fmt.Errorf("usage: freebuff-auth history conflicts [--clear <fork-id>]")
	}

	list, err := layout.ConflictList()
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"conflicts": list})
	}
	s := ui.Out
	if len(list) == 0 {
		s.Success("No saved forks: no chat was overwritten by another session")
		return nil
	}
	s.Title("Saved forks", fmt.Sprintf("%d", len(list)))
	t := ui.Table{Columns: []ui.Column{{Header: "FORK"}, {Header: "FROM"}, {Header: "TITLE"}, {Header: "CREATED"}, {Header: "SESSIONS"}}}
	state, _ := mgr.List()
	for _, e := range list {
		id := e.ID
		if !e.Exists {
			id = s.Dim(id + " (deleted)")
		}
		pids := make([]string, 0, len(e.Sessions))
		for _, p := range e.Sessions {
			pids = append(pids, fmt.Sprint(p))
		}
		t.Rows = append(t.Rows, []string{id, s.Dim(e.From), truncateRunes(e.Title, 40), s.Dim(shortISO(e.CreatedAt)), s.Dim(strings.Join(pids, ","))})
	}
	t.Print(s)

	newest := list[0]
	query := "<account>"
	if newest.Account != "" {
		for _, acc := range state.Accounts {
			if acc.Key == newest.Account {
				query = acc.Alias
				if query == "" {
					query = fmt.Sprint(AccountNumber(&state, acc.Key))
				}
			}
		}
	}
	s.Hints(
		[2]string{"freebuff-auth run -a " + query + " -- --continue " + newest.ID, "continue the newest fork"},
		[2]string{"freebuff-auth history conflicts --clear " + newest.ID, "forget it here (the chat stays)"},
	)
	return nil
}

func shortISO(iso string) string {
	if len(iso) >= 16 {
		return strings.Replace(iso[:16], "T", " ", 1)
	}
	return iso
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
