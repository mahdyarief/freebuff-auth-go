package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Version, Commit and Date are stamped at release time:
//
//	go build -ldflags "-X github.com/mahdyarief/freebuff-auth-go/internal/cli.Version=1.2.3 ..."
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

func init() {
	// `go install github.com/mahdyarief/freebuff-auth-go/cmd/freebuff-auth@v1.2.3`
	// has no ldflags, but the module version is in the build info.
	if Version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			Version = trimV(v)
		}
	}
}

func trimV(v string) string {
	if len(v) > 1 && v[0] == 'v' {
		return v[1:]
	}
	return v
}

func isVersionArg(arg string) bool {
	return arg == "version" || arg == "--version" || arg == "-V"
}

func (a *App) cmdVersion() error {
	if a.jsonMode {
		return a.jsonOutput(true, map[string]string{
			"version":  Version,
			"commit":   Commit,
			"date":     Date,
			"go":       runtime.Version(),
			"platform": runtime.GOOS + "/" + runtime.GOARCH,
		})
	}
	fmt.Printf("freebuff-auth %s\n", Version)
	return nil
}
