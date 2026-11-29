package cli

import (
	"fmt"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// registerForTest registers the profile in dir in place, the way the removed
// `add` command did (including shared-history adoption), so tests can set up
// accounts without a login. It accepts an optional "--alias NAME".
func registerForTest(dir string, args ...string) error {
	alias := ""
	if len(args) == 2 && args[0] == "--alias" {
		alias = args[1]
	} else if len(args) != 0 {
		return fmt.Errorf("registerForTest: unexpected args %v", args)
	}
	mgr, err := registry.FromEnv()
	if err != nil {
		return err
	}
	prof, err := registry.ReadProfile(dir)
	if err != nil {
		return err
	}
	if prof == nil {
		return fmt.Errorf("no credentials.json in %s", dir)
	}
	return mgr.Edit(func(st *registry.State) error {
		acc, err := registry.Register(st, *prof, dir, false, alias)
		if err != nil {
			return err
		}
		return historyAdoptProfile(mgr, acc)
	})
}
