package cli

import (
	"fmt"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func (a *App) cmdAlias(mgr *registry.Manager) error {
	if len(a.args) < 2 {
		return fmt.Errorf("usage: freebuff-auth alias <set|clear|list> [args...]")
	}

	subcmd := a.args[1]

	switch subcmd {
	case "set":
		return a.cmdAliasSet(mgr)
	case "clear":
		return a.cmdAliasClear(mgr)
	case "list":
		return a.cmdAliasList(mgr)
	default:
		return fmt.Errorf("unknown alias subcommand: %s", subcmd)
	}
}

func (a *App) cmdAliasSet(mgr *registry.Manager) error {
	if len(a.args) < 4 {
		return fmt.Errorf("usage: freebuff-auth alias set <query> <alias>")
	}

	query := a.args[2]
	alias := a.args[3]

	if err := registry.ValidateAlias(alias); err != nil {
		return err
	}

	return mgr.Edit(func(state *registry.State) error {
		idx, err := registry.ResolveIndex(state, query)
		if err != nil {
			return err
		}

		state.Accounts[idx].Alias = alias

		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account": state.Accounts[idx],
			})
		}

		ui.Out.Success("Renamed %s to %s", registry.Sanitize(state.Accounts[idx].Email), ui.Out.AccentBold(alias))
		return nil
	})
}

func (a *App) cmdAliasClear(mgr *registry.Manager) error {
	if len(a.args) < 3 {
		return fmt.Errorf("usage: freebuff-auth alias clear <query>")
	}

	query := a.args[2]

	return mgr.Edit(func(state *registry.State) error {
		idx, err := registry.ResolveIndex(state, query)
		if err != nil {
			return err
		}

		state.Accounts[idx].Alias = ""

		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account": state.Accounts[idx],
			})
		}

		ui.Out.Success("Cleared the name of %s", registry.Sanitize(state.Accounts[idx].Email))
		return nil
	})
}

func (a *App) cmdAliasList(mgr *registry.Manager) error {
	state, err := mgr.List()
	if err != nil {
		return err
	}

	hasAliases := false
	for _, acc := range state.Accounts {
		if acc.Alias != "" {
			hasAliases = true
			ui.Out.Printf("  %s  %s  %s %s\n", ui.Out.Dim(fmt.Sprint(AccountNumber(&state, acc.Key))), ui.Out.AccentBold(acc.Alias), ui.Out.Dim(ui.SymArrow), registry.Sanitize(acc.Email))
		}
	}

	if !hasAliases {
		ui.Out.Printf("  %s\n", ui.Out.Dim("No names set. Add one with: freebuff-auth rename <query> <name>"))
	}

	return nil
}
