package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/gateway"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

const modelsUsage = "usage: freebuff-auth models [-a <query>] [--all]"

type modelsOptions struct {
	account string
	all     bool
}

func parseModelsArgs(args []string) (modelsOptions, error) {
	var o modelsOptions
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--all":
			o.all = true
		case arg == "-a" || arg == "--account":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return o, fmt.Errorf("%s", modelsUsage)
			}
			i++
			o.account = strings.TrimSpace(args[i])
		default:
			return o, fmt.Errorf("%s", modelsUsage)
		}
	}
	return o, nil
}

// cmdModels lists an account's Freebuff model catalog with IDs, names and
// open/locked state, so an ID can be passed to ask/serve.
func (a *App) cmdModels(mgr *registry.Manager) error {
	opts, err := parseModelsArgs(a.args[1:])
	if err != nil {
		return err
	}
	state, err := mgr.List()
	if err != nil {
		return err
	}
	var acc registry.Account
	switch {
	case opts.account != "":
		idx, err := registry.ResolveIndex(&state, opts.account)
		if err != nil {
			return err
		}
		acc = state.Accounts[idx]
	case state.Active != "":
		for _, c := range state.Accounts {
			if c.Key == state.Active {
				acc = c
				break
			}
		}
	}
	if acc.Key == "" {
		if len(state.Accounts) == 1 {
			acc = state.Accounts[0]
		} else {
			return fmt.Errorf("no active account; pass -a <query>")
		}
	}

	chat, _, err := gateway.NewNativeProvider(mgr.Root)
	if err != nil {
		return err
	}
	sched := gateway.NewNativeScheduler(mgr.Root, chat)
	sched.PinNativeAccount(acc.Key)
	defer sched.ReleaseIdleClaims()

	entries, err := sched.NativeCatalog(context.Background())
	if err != nil {
		return modelsError(err, acc)
	}
	if !opts.all {
		open := entries[:0]
		for _, e := range entries {
			if e.Open {
				open = append(open, e)
			}
		}
		entries = open
	}

	if a.jsonMode {
		return a.jsonOutputMap(map[string]any{
			"account": registry.Sanitize(acc.Email),
			"models":  entries,
		})
	}

	s := ui.Out
	if len(entries) == 0 {
		s.Printf("  %s\n", s.Dim("No models."))
		return nil
	}
	t := ui.Table{Columns: []ui.Column{
		{Header: "ID"},
		{Header: "MODEL"},
		{Header: "ACCESS"},
	}}
	for _, e := range entries {
		access := s.Dim("locked")
		if e.Open {
			access = s.Green("open")
		}
		t.Rows = append(t.Rows, []string{e.Key, registry.Sanitize(e.Name), access})
	}
	t.Print(s)
	if !opts.all {
		s.Printf("\n  %s\n", s.Dim("--all also shows locked models"))
	}
	s.Hints(
		[2]string{"freebuff-auth ask -a <account> --model <ID> 'prompt'", "ask one model in one shot"},
		[2]string{"freebuff-auth serve", "expose all open IDs at /v1/models"},
	)
	return nil
}

func modelsError(err error, acc registry.Account) error {
	var apiErr *gateway.APIError
	if !errors.As(err, &apiErr) || apiErr == nil {
		return err
	}
	name := registry.Sanitize(acc.Email)
	switch apiErr.Code {
	case "catalog_unavailable", "native_timeout", "native_unavailable":
		return fmt.Errorf("could not read account %s's model catalog; try again later", name)
	case "unauthorized":
		return fmt.Errorf("account %s has no usable login token; run freebuff-auth relogin", name)
	}
	return err
}
