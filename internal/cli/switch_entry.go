package cli

import "fmt"

// SwitchArgs turns freebuff-switch's argv into freebuff-auth's: everything is
// `switch ...` (the interactive picker when no query is given), except the
// version and help meta commands.
func SwitchArgs(args []string) []string {
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version", "-V":
			return args
		case "help", "--help", "-h":
			return []string{"switch-help"}
		}
	}
	return append([]string{"switch"}, args...)
}

func (a *App) switchHelp() error {
	fmt.Println(`Usage: freebuff-switch [<query>] [--run] [--no-activate] [-- <freebuff-args>]

Pick an account interactively (or by <query>: number, alias, email or user id)
and make it the active one.

Options:
  --run           Run Freebuff with the chosen account right away
  --no-activate   Run the chosen account without changing the active account
                  (safe next to other running sessions; implies --run)
  --json          JSON output
  --version, -V   Show version

In the picker, type a number and Enter to choose, or:
  r rename   d remove   c refresh Bucks   q (or empty) quit

Everything else lives in freebuff-auth (see "freebuff-auth help").`)
	return nil
}
