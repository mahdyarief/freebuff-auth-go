package cli

func AllCommandsRename() []CommandSpec {
	return []CommandSpec{
		{
			Name:        "sessions",
			Aliases:     []string{},
			Description: "Show running freebuff-auth sessions",
			Usage:       "freebuff-auth sessions [--json]",
			Examples:    []string{"freebuff-auth sessions", "freebuff-auth sessions --json"},
		},
		{
			Name:        "rename",
			Aliases:     []string{},
			Description: "Rename an account alias",
			Usage:       "freebuff-auth rename <query> <name|--clear>",
			Examples:    []string{"freebuff-auth rename 1 work-account", "freebuff-auth rename 1 --clear"},
		},
	}
}
