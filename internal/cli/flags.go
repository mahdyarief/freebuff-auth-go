package cli

import (
	"fmt"
	"strings"
)

// splitAlias pulls `--alias N` / `--alias=N` out of args. The remaining
// positionals are returned in order, so `add DIR --alias work` and
// `add --alias work DIR` both work.
func splitAlias(args []string) (positionals []string, alias string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if after, ok := strings.CutPrefix(arg, "--alias="); ok {
			alias = after
			continue
		}
		if arg == "--alias" {
			if i+1 >= len(args) {
				return nil, "", fmt.Errorf("--alias requires a value")
			}
			i++
			alias = args[i]
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return nil, "", fmt.Errorf("unknown flag: %s", arg)
		}
		positionals = append(positionals, arg)
	}
	return positionals, alias, nil
}
