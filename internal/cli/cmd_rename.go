package cli

import (
	"fmt"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func (a *App) cmdRename(mgr *registry.Manager) error {
	if len(a.args) < 3 {
		return fmt.Errorf("usage: freebuff-auth rename <query> <name|--clear>")
	}

	query := a.args[1]
	name := a.args[2]
	clear := name == "--clear"

	return mgr.Edit(func(state *registry.State) error {
		idx, err := registry.ResolveIndex(state, query)
		if err != nil {
			return err
		}

		acc := state.Accounts[idx]

		if clear {
			state.Accounts[idx].Alias = ""
			if a.jsonMode {
				return a.jsonOutput(true, map[string]interface{}{
					"account": acc,
				})
			}
			ui.Out.Success("Cleared the name of %s", registry.Sanitize(acc.Email))
			return nil
		}

		if err := registry.ValidateAlias(name); err != nil {
			return err
		}

		if collision(state, idx, name) {
			return fmt.Errorf("alias collides with another account identifier")
		}

		state.Accounts[idx].Alias = name
		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"account": acc,
			})
		}
		ui.Out.Success("Renamed %s to %s", registry.Sanitize(acc.Email), ui.Out.AccentBold(name))
		return nil
	})
}
