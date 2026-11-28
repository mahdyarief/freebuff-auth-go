package cli

// CommandSpec defines a CLI command with its metadata
type CommandSpec struct {
	Name        string
	Aliases     []string
	Description string
	Usage       string
	Examples    []string
}

// AllCommands returns all available command specs
func AllCommands() []CommandSpec {
	cmds := AllCommandsRename()
	cmds = append(cmds, []CommandSpec{
		{
			Name:        "list",
			Aliases:     []string{"ls"},
			Description: "List all registered accounts",
			Usage:       "freebuff-auth list [--active]",
			Examples:    []string{"freebuff-auth list", "freebuff-auth ls --active"},
		},
		{
			Name:        "add",
			Aliases:     []string{},
			Description: "Add a new account from an existing profile directory",
			Usage:       "freebuff-auth add <profile-dir> [alias]",
			Examples:    []string{"freebuff-auth add ~/.config/manicode", "freebuff-auth add /path/to/profile myalias"},
		},
		{
			Name:        "login",
			Aliases:     []string{},
			Description: "Run freebuff login and register the resulting account",
			Usage:       "freebuff-auth login [alias]",
			Examples:    []string{"freebuff-auth login", "freebuff-auth login work-account"},
		},
		{
			Name:        "import",
			Aliases:     []string{},
			Description: "Import an existing profile directory into the registry",
			Usage:       "freebuff-auth import <profile-dir> [alias]",
			Examples:    []string{"freebuff-auth import /path/to/profile", "freebuff-auth import /path/to/profile imported-account"},
		},
		{
			Name:        "switch",
			Aliases:     []string{"use"},
			Description: "Switch to a different account",
			Usage:       "freebuff-auth switch <query> [--run]",
			Examples:    []string{"freebuff-auth switch 2", "freebuff-auth use work", "freebuff-auth switch --run"},
		},
		{
			Name:        "rotate",
			Aliases:     []string{},
			Description: "Rotate to the next account in the list",
			Usage:       "freebuff-auth rotate [--run]",
			Examples:    []string{"freebuff-auth rotate", "freebuff-auth rotate --run"},
		},
		{
			Name:        "remove",
			Aliases:     []string{"rm"},
			Description: "Remove an account from the registry",
			Usage:       "freebuff-auth remove <query> --yes",
			Examples:    []string{"freebuff-auth remove 2 --yes", "freebuff-auth rm work --yes"},
		},
		{
			Name:        "current",
			Aliases:     []string{},
			Description: "Show the currently active account",
			Usage:       "freebuff-auth current",
			Examples:    []string{"freebuff-auth current"},
		},
		{
			Name:        "status",
			Aliases:     []string{},
			Description: "Show detailed status of all accounts",
			Usage:       "freebuff-auth status",
			Examples:    []string{"freebuff-auth status"},
		},
		{
			Name:        "paths",
			Aliases:     []string{"path"},
			Description: "Show paths for an account",
			Usage:       "freebuff-auth paths <query>",
			Examples:    []string{"freebuff-auth paths 2", "freebuff-auth path work"},
		},
		{
			Name:        "run",
			Aliases:     []string{},
			Description: "Run freebuff with the current account or -a <account>",
			Usage:       "freebuff-auth run [-a <account>] [-- <freebuff-args>]",
			Examples:    []string{"freebuff-auth run -- --help", "freebuff-auth run -a work -- -p myproject"},
		},
		{
			Name:        "sessions",
			Aliases:     []string{},
			Description: "Show running freebuff-auth sessions",
			Usage:       "freebuff-auth sessions [--json]",
			Examples:    []string{"freebuff-auth sessions", "freebuff-auth sessions --json"},
		},
		{
			Name:        "usage",
			Aliases:     []string{},
			Description: "Show usage information",
			Usage:       "freebuff-auth usage",
			Examples:    []string{"freebuff-auth usage"},
		},
	}...)
	return cmds
}

// HistoryCommands returns the history subcommands
func HistoryCommands() []CommandSpec {
	return []CommandSpec{
		{
			Name:        "status",
			Aliases:     []string{},
			Description: "Show shared history status",
			Usage:       "freebuff-auth history status",
			Examples:    []string{"freebuff-auth history status"},
		},
		{
			Name:        "enable",
			Aliases:     []string{},
			Description: "Enable shared history across accounts",
			Usage:       "freebuff-auth history enable [--force]",
			Examples:    []string{"freebuff-auth history enable", "freebuff-auth history enable --force"},
		},
		{
			Name:        "disable",
			Aliases:     []string{},
			Description: "Disable shared history and revert to per-account history",
			Usage:       "freebuff-auth history disable [--keep-only-active]",
			Examples:    []string{"freebuff-auth history disable", "freebuff-auth history disable --keep-only-active"},
		},
		{
			Name:        "sync",
			Aliases:     []string{},
			Description: "Sync history between accounts",
			Usage:       "freebuff-auth history sync",
			Examples:    []string{"freebuff-auth history sync"},
		},
		{
			Name:        "doctor",
			Aliases:     []string{},
			Description: "Check and repair shared history configuration",
			Usage:       "freebuff-auth history doctor",
			Examples:    []string{"freebuff-auth history doctor"},
		},
		{
			Name:        "export",
			Aliases:     []string{},
			Description: "Export shared history (excluding log.jsonl)",
			Usage:       "freebuff-auth history export <output-dir>",
			Examples:    []string{"freebuff-auth history export /tmp/history-export"},
		},
	}
}
