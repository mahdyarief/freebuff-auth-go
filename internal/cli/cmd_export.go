package cli

import (
	"fmt"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// cmdExport writes one account as a plain Freebuff profile folder, for
// `import` on another computer or as a backup.
func (a *App) cmdExport(mgr *registry.Manager) error {
	var positionals []string
	chats := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--chats":
			chats = true
		default:
			positionals = append(positionals, arg)
		}
	}
	if len(positionals) != 2 {
		return fmt.Errorf("usage: freebuff-auth export <query> <folder> [--chats]")
	}
	state, err := mgr.List()
	if err != nil {
		return err
	}
	idx, err := registry.ResolveIndex(&state, positionals[0])
	if err != nil {
		return err
	}
	acc := state.Accounts[idx]
	res, err := registry.ExportProfile(acc, positionals[1], chats)
	if err != nil {
		return err
	}

	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"account": acc.Key, "export": res})
	}
	what := "login and settings"
	if chats {
		what = fmt.Sprintf("login, settings and %s", plural(res.Chats, "chat", "chats"))
	}
	ui.Out.Success("Exported %s (%s) to %s", who(ui.Out, acc), what, res.Dir)
	ui.Out.Warn("The folder holds this account's login token: treat it like a password and delete it once it is imported.")
	ui.Out.Hints([2]string{"freebuff-auth import " + res.Dir, "on the other computer"})
	return nil
}
