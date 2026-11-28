package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

// switchOptions is the parsed form of `switch [--run] [--no-activate] [Q] [-- ARGS]`.
type switchOptions struct {
	query      string
	run        bool
	noActivate bool
	freebuff   []string
}

func parseSwitchArgs(args []string) (switchOptions, error) {
	var opts switchOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--run":
			opts.run = true
		case arg == "--no-activate":
			opts.noActivate = true
		case arg == "--":
			opts.freebuff = args[i+1:]
			return opts, nil
		case strings.HasPrefix(arg, "-"):
			return opts, fmt.Errorf("unknown flag: %s", arg)
		case opts.query != "":
			return opts, fmt.Errorf("usage: freebuff-auth switch [--run] [--no-activate] [<query>] [-- <freebuff-args>]")
		default:
			opts.query = arg
		}
	}
	return opts, nil
}

func (a *App) cmdSwitch(mgr *registry.Manager) error {
	opts, err := parseSwitchArgs(a.args[1:])
	if err != nil {
		return err
	}

	if opts.run && opts.query == "" && !opts.noActivate {
		return fmt.Errorf("switch requires a query when --run is given")
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}
	if len(state.Accounts) == 0 {
		return fmt.Errorf("no accounts registered")
	}

	var acc registry.Account
	if opts.query == "" {
		picker := newPicker(mgr, &state, a.jsonMode)
		result, err := picker.Run()
		if err != nil {
			return err
		}
		if result == nil || result.Index < 0 || result.Index >= len(state.Accounts) {
			return nil
		}
		state, err = mgr.List()
		if err != nil {
			return err
		}
		if result.Index >= len(state.Accounts) {
			return fmt.Errorf("selected account disappeared")
		}
		acc = state.Accounts[result.Index]
	} else {
		idx, err := registry.ResolveIndex(&state, opts.query)
		if err != nil {
			return err
		}
		acc = state.Accounts[idx]
	}

	if !opts.noActivate {
		if err := a.activateAndSync(mgr, acc); err != nil {
			return err
		}
		if a.jsonMode {
			return a.jsonOutput(true, map[string]interface{}{
				"switched_to": acc,
			})
		}
		fmt.Printf("Switched to %s (%s)\n", registry.Sanitize(acc.Email), acc.UserID)
	} else if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"selected": acc,
		})
	}

	if opts.run || opts.noActivate {
		return runAccount(mgr, &acc, opts.freebuff, false, false)
	}
	return nil
}

// activateAndSync makes acc the active account and mirrors it to the live dir.
func (a *App) activateAndSync(mgr *registry.Manager, acc registry.Account) error {
	return mgr.Edit(func(state *registry.State) error {
		old := state.Active
		state.Active = acc.Key
		if old != acc.Key {
			state.Previous = old
		}
		if err := mgr.SyncAccountToLive(acc); err != nil {
			return fmt.Errorf("syncing to live: %w", err)
		}
		return nil
	})
}

type picker struct {
	mgr      *registry.Manager
	state    *registry.State
	jsonMode bool
	prompt   string

	// running and bucks are populated from local state/cache only, so opening
	// the picker never performs a network request.
	running map[string]bool
	credits map[string]string
}

func newPicker(mgr *registry.Manager, state *registry.State, jsonMode bool) *picker {
	p := &picker{
		mgr:      mgr,
		state:    state,
		jsonMode: jsonMode,
		prompt:   "Choice (number, r rename, d delete, c refresh balance, q quit): ",
		running:  map[string]bool{},
		credits:  map[string]string{},
	}
	if keys, err := runs.NewStore().RunningAccountKeys(); err == nil {
		p.running = keys
	}
	p.loadCachedCredits()
	return p
}

// loadCachedCredits fills the Bucks column from the on-disk cache only.
func (p *picker) loadCachedCredits() {
	cache := credits.NewCache(p.mgr.Root)
	cfg, err := config.Load(p.mgr.Root)
	if err != nil {
		return
	}
	ttl := time.Duration(cfg.CreditsTTLSeconds()) * time.Second
	for _, acc := range p.state.Accounts {
		entry, found, fresh := cache.Get(acc.Key, ttl)
		if !found || entry.Snapshot == nil {
			continue
		}
		status := entry.Status
		if status == "" {
			status = credits.StatusOK
		}
		if !fresh {
			status = credits.StatusStale
		}
		p.credits[acc.Key] = credits.Format(entry.Snapshot, status)
	}
}

// rows renders the table lines, including the running-session and Bucks
// columns. It is pure so the layout can be tested without a terminal.
func (p *picker) rows() []string {
	lines := make([]string, 0, len(p.state.Accounts))
	for i, acc := range p.state.Accounts {
		marker := "  "
		if acc.Key == p.state.Active {
			marker = "> "
		}
		line := fmt.Sprintf("%s%d. %s <%s>", marker, i+1, runs.NameForAccount(acc), acc.UserID)
		if acc.Key == p.state.Active {
			line += " [active]"
		}
		if p.running[acc.Key] {
			line += " [running]"
		}
		if b, ok := p.credits[acc.Key]; ok && b != "" {
			line += fmt.Sprintf("  Bucks: %s", b)
		}
		lines = append(lines, line)
	}
	return lines
}

func (p *picker) Run() (*PickerResult, error) {
	for {
		// Re-read state each pass so a rename or delete is reflected immediately.
		if state, err := p.mgr.List(); err == nil {
			p.state = &state
			p.loadCachedCredits()
		}

		fmt.Println("Select an account to switch to:")
		fmt.Println()
		for _, line := range p.rows() {
			fmt.Println(line)
		}
		fmt.Println()
		fmt.Print(p.prompt)

		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			return &PickerResult{Index: -1}, nil
		}
		input := strings.TrimSpace(scanner.Text())

		switch {
		case input == "" || input == "q" || input == "Q":
			return &PickerResult{Index: -1}, nil
		case strings.EqualFold(input, "r"):
			return p.askRename()
		case strings.EqualFold(input, "d"):
			return p.askDelete()
		case strings.EqualFold(input, "c"):
			p.askCredits()
			continue
		default:
			n, err := strconv.Atoi(input)
			if err != nil || n < 1 || n > len(p.state.Accounts) {
				fmt.Fprintf(os.Stderr, "invalid selection\n")
				continue
			}
			return &PickerResult{Index: n - 1}, nil
		}
	}
}

func (p *picker) askRename() (*PickerResult, error) {
	fmt.Println("Rename an account:")
	fmt.Println()
	for i, acc := range p.state.Accounts {
		fmt.Printf("  %d. %s (%s)\n", i+1, acc.Email, acc.UserID)
	}
	fmt.Println()
	fmt.Print("Choose account to rename (number, or q to quit): ")

	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return &PickerResult{Index: -1}, nil
	}
	input := strings.TrimSpace(scanner.Text())
	if input == "" || input == "q" || input == "Q" {
		return &PickerResult{Index: -1}, nil
	}
	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(p.state.Accounts) {
		fmt.Fprintf(os.Stderr, "invalid selection\n")
		return nil, nil
	}

	acc := p.state.Accounts[n-1]
	fmt.Printf("New name for %s (or leave empty to clear, q to cancel): ", acc.Email)
	if !scanner.Scan() {
		return &PickerResult{Index: -1}, nil
	}
	newName := strings.TrimSpace(scanner.Text())
	if newName == "q" || newName == "Q" {
		return &PickerResult{Index: -1}, nil
	}

	if newName == "" {
		if err := p.mgr.Edit(func(state *registry.State) error {
			idx, err := registry.ResolveIndex(state, acc.Key)
			if err != nil {
				return err
			}
			state.Accounts[idx].Alias = ""
			if p.jsonMode {
				return p.jsonOutput(true, map[string]interface{}{
					"account": state.Accounts[idx],
				})
			}
			fmt.Printf("Cleared alias for %s\n", acc.Email)
			return nil
		}); err != nil {
			return nil, err
		}
	} else {
		if err := registry.ValidateAlias(newName); err != nil {
			fmt.Fprintf(os.Stderr, "invalid alias: %v\n", err)
			return nil, nil
		}
		if err := p.mgr.Edit(func(state *registry.State) error {
			idx, err := registry.ResolveIndex(state, acc.Key)
			if err != nil {
				return err
			}
			if collision(state, idx, newName) {
				return fmt.Errorf("alias collides with another account identifier")
			}
			state.Accounts[idx].Alias = newName
			if p.jsonMode {
				return p.jsonOutput(true, map[string]interface{}{
					"account": state.Accounts[idx],
				})
			}
			fmt.Printf("Set alias '%s' for %s\n", newName, acc.Email)
			return nil
		}); err != nil {
			return nil, err
		}
	}

	return p.Run()
}

func (p *picker) askDelete() (*PickerResult, error) {
	fmt.Println("Delete an account:")
	fmt.Println()
	for i, acc := range p.state.Accounts {
		fmt.Printf("  %d. %s (%s)\n", i+1, acc.Email, acc.UserID)
	}
	fmt.Println()
	fmt.Print("Choose account to delete (number, or q to quit): ")

	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return &PickerResult{Index: -1}, nil
	}
	input := strings.TrimSpace(scanner.Text())
	if input == "" || input == "q" || input == "Q" {
		return &PickerResult{Index: -1}, nil
	}
	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(p.state.Accounts) {
		fmt.Fprintf(os.Stderr, "invalid selection\n")
		return nil, nil
	}

	acc := p.state.Accounts[n-1]
	fmt.Printf("Delete %s (%s)? [y/N]: ", acc.Email, acc.UserID)
	if !scanner.Scan() {
		return &PickerResult{Index: -1}, nil
	}
	confirm := strings.TrimSpace(scanner.Text())
	if confirm != "y" && confirm != "Y" {
		fmt.Println("Cancelled.")
		return p.Run()
	}

	if len(p.state.Accounts) == 1 {
		fmt.Println("Cannot remove the only account.")
		return p.Run()
	}

	if err := p.mgr.Edit(func(state *registry.State) error {
		idx := -1
		for i, a := range state.Accounts {
			if a.Key == acc.Key {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("account not found")
		}
		if len(state.Accounts) == 1 {
			return fmt.Errorf("cannot remove the only account")
		}
		if acc.Key == state.Active {
			next := idx + 1
			if next >= len(state.Accounts) {
				next = idx - 1
			}
			state.Active = state.Accounts[next].Key
		}
		state.Accounts = append(state.Accounts[:idx], state.Accounts[idx+1:]...)
		if p.jsonMode {
			return p.jsonOutput(true, map[string]interface{}{
				"removed": acc,
			})
		}
		fmt.Printf("Removed account %s (%s)\n", acc.Email, acc.UserID)
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "remove failed: %v\n", err)
		return nil, err
	}

	return p.Run()
}

func (p *picker) jsonOutput(ok bool, v interface{}) error {
	return jsonOutputInternal(ok, v)
}

func jsonOutputInternal(ok bool, v interface{}) error {
	result := map[string]interface{}{
		"ok": ok,
	}
	if ok {
		result["data"] = v
	} else {
		result["error"] = v
	}
	out, _ := json.Marshal(result)
	fmt.Println(string(out))
	return nil
}

func IsUsageOrNoAccountsError(err error) bool {
	if err == nil {
		return false
	}
	if err.Error() == "no accounts registered" || err.Error() == "unknown command" {
		return true
	}
	return false
}

func collision(state *registry.State, skip int, alias string) bool {
	for i, a := range state.Accounts {
		if i == skip {
			continue
		}
		if strings.EqualFold(a.Alias, alias) || strings.EqualFold(a.Email, alias) || a.UserID == alias || a.Key == alias {
			return true
		}
	}
	return false
}

// askCredits refreshes the cached balance of one account (`c` in the picker).
// It only talks to the configured endpoint, honouring the sandbox guard.
func (p *picker) askCredits() {
	fmt.Print("Refresh balance for account number (or q to cancel): ")
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return
	}
	input := strings.TrimSpace(scanner.Text())
	if input == "" || strings.EqualFold(input, "q") {
		return
	}
	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(p.state.Accounts) {
		fmt.Fprintf(os.Stderr, "invalid selection\n")
		return
	}
	acc := p.state.Accounts[n-1]

	baseURL := credits.BaseURLFromEnv(os.Getenv)
	sandbox.RequireLoopback(baseURL)

	cfg, err := config.Load(p.mgr.Root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading config: %v\n", err)
		return
	}

	client := credits.New(baseURL)
	cache := credits.NewCache(p.mgr.Root)
	row := fetchBalanceCtx(context.Background(), client, cache, acc, true,
		time.Duration(cfg.CreditsTTLSeconds())*time.Second)

	p.credits[acc.Key] = credits.Format(row.Entry.Snapshot, row.Status)
	fmt.Printf("Balance for %s: %s\n", registry.Sanitize(runs.NameForAccount(acc)), p.credits[acc.Key])
}
