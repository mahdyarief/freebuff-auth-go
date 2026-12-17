package cli

import (
	"path/filepath"
	"slices"
	"strings"
)

// MonitorAlias preserves the flat JSON contract used by prechecks when the
// same executable is installed under one of the two legacy command names.
func MonitorAlias(path string) bool {
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	return name == "freebuff-monitor" || name == "freebuff-ready"
}

func MonitorArgs(path string, args []string) []string {
	flags := []string{"monitor"}
	if strings.TrimSuffix(filepath.Base(path), ".exe") == "freebuff-ready" && !slices.Contains(args, "--check") {
		flags = append(flags, "--check")
	}
	if !slices.Contains(args, "--table") && !slices.Contains(args, "--json") {
		flags = append(flags, "--json")
	}
	return append(flags, args...)
}
