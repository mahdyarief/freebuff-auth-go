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
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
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
		ui.Out.Success("Switched to %s", who(ui.Out, acc))
	} else if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{
			"selected": acc,
		})
	}

	if opts.run || opts.noActivate {
		return runAccount(mgr, &acc, opts.freebuff, false, false, true)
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

	// running and credits are populated from local state/cache only, so opening
	// the picker never performs a network request.
	running map[string]bool
	credits map[string]string

	in *bufio.Scanner
}

func newPicker(mgr *registry.Manager, state *registry.State, jsonMode bool) *picker {
	p := &picker{
		mgr:      mgr,
		state:    state,
		jsonMode: jsonMode,
		running:  map[string]bool{},
		credits:  map[string]string{},
	}
	p.reload()
	return p
}

// reload re-reads accounts, running sessions and cached balances.
func (p *picker) reload() {
	if p.mgr != nil {
		if state, err := p.mgr.List(); err == nil {
			p.state = &state
		}
	}
	if keys, err := runs.NewStore().RunningAccountKeys(); err == nil {
		p.running = keys
	}
	p.loadCachedCredits()
}

// loadCachedCredits fills the Bucks column from the on-disk cache only.
func (p *picker) loadCachedCredits() {
	if p.mgr == nil {
		return
	}
	cache := credits.NewCache(p.mgr.Root)
	cfg, err := config.Load(p.mgr.Root)
	if err != nil {
		return
	}
	ttl := time.Duration(cfg.CreditsTTLSeconds()) * time.Second
	for _, acc := range p.state.Accounts {
		entry, found, fresh := cache.Get(acc.Key, ttl)
		if !found || (entry.Snapshot == nil && entry.Status != credits.StatusAuth) {
			continue
		}
		status := entry.Status
		if status == "" {
			status = credits.StatusOK
		}
		if !fresh && status != credits.StatusAuth {
			status = credits.StatusStale
		}
		p.credits[acc.Key] = credits.Format(entry.Snapshot, status)
	}
}

// rows renders one plain line per account (no header, no colour). It is pure
// so the layout can be tested without a terminal.
func (p *picker) rows() []string {
	lines := p.tableLines(ui.Plain(nil), -1)
	return lines[1:]
}

func (p *picker) scanner() *bufio.Scanner {
	if p.in == nil {
		p.in = bufio.NewScanner(os.Stdin)
	}
	return p.in
}

// prompt prints a question and reads one trimmed line ("" on EOF).
func (p *picker) prompt(q string) (string, bool) {
	ui.Out.Printf("%s %s ", ui.Out.Accent("?"), q)
	sc := p.scanner()
	if !sc.Scan() {
		ui.Out.Println()
		return "", false
	}
	return strings.TrimSpace(sc.Text()), true
}

func (p *picker) activeIndex() int {
	for i, acc := range p.state.Accounts {
		if acc.Key == p.state.Active {
			return i
		}
	}
	return 0
}

// Run shows the picker until an account is chosen (Index >= 0) or the user
// quits (Index -1). Rename, remove and refresh return to the list.
func (p *picker) Run() (*PickerResult, error) {
	if interactive() {
		return p.runInteractive()
	}
	return p.runLines()
}

func (p *picker) runInteractive() (*PickerResult, error) {
	cursor := p.activeIndex()
	for {
		p.reload()
		if len(p.state.Accounts) == 0 {
			return &PickerResult{Index: -1}, nil
		}
		act, idx, err := p.runTUI(cursor)
		if err != nil {
			// The terminal refused raw mode: fall back to numbered input.
			return p.runLines()
		}
		cursor = idx
		switch act {
		case actSelect:
			return &PickerResult{Index: idx}, nil
		case actQuit:
			return &PickerResult{Index: -1}, nil
		case actRename:
			p.renameAt(idx)
		case actDelete:
			p.deleteAt(idx)
		case actRefresh:
			p.refreshAt(idx)
		}
	}
}

func (p *picker) runLines() (*PickerResult, error) {
	s := ui.Out
	for {
		p.reload()
		s.Printf("%s  %s\n\n", s.AccentBold("Switch account"), s.Dim(plural(len(p.state.Accounts), "account", "accounts")))
		for _, line := range p.tableLines(s, -1) {
			s.Printf("  %s\n", line)
		}
		s.Println()
		input, ok := p.prompt("Choose a number " + s.Dim("(r rename · d remove · c refresh bucks · q quit)"))
		if !ok {
			return &PickerResult{Index: -1}, nil
		}
		switch {
		case input == "" || strings.EqualFold(input, "q"):
			return &PickerResult{Index: -1}, nil
		case strings.EqualFold(input, "r"):
			if idx, ok := p.askIndex("Rename which account?"); ok {
				p.renameAt(idx)
			}
		case strings.EqualFold(input, "d"):
			if idx, ok := p.askIndex("Remove which account?"); ok {
				p.deleteAt(idx)
			}
		case strings.EqualFold(input, "c"):
			if idx, ok := p.askIndex("Refresh Bucks for which account?"); ok {
				p.refreshAt(idx)
			}
		default:
			n, err := strconv.Atoi(input)
			if err != nil || n < 1 || n > len(p.state.Accounts) {
				ui.Err.Warn("Pick a number from 1 to %d.", len(p.state.Accounts))
				continue
			}
			return &PickerResult{Index: n - 1}, nil
		}
		s.Println()
	}
}

func (p *picker) askIndex(q string) (int, bool) {
	input, ok := p.prompt(q + " " + ui.Out.Dim("(number, empty to cancel)"))
	if !ok || input == "" {
		return 0, false
	}
	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(p.state.Accounts) {
		ui.Err.Warn("Pick a number from 1 to %d.", len(p.state.Accounts))
		return 0, false
	}
	return n - 1, true
}

// renameAt asks for a new display name for row idx (empty clears it).
func (p *picker) renameAt(idx int) {
	acc := p.state.Accounts[idx]
	current := acc.Alias
	if current == "" {
		current = ui.SymDash
	}
	newName, ok := p.prompt(fmt.Sprintf("New name for %s %s", ui.Out.Bold(registry.Sanitize(acc.Email)),
		ui.Out.Dim("(now "+current+"; empty clears, Esc/q cancels)")))
	if !ok || strings.EqualFold(newName, "q") || newName == "\x1b" {
		return
	}
	if newName != "" {
		if err := registry.ValidateAlias(newName); err != nil {
			ui.Err.Fail("Invalid name: %v", err)
			return
		}
	}
	err := p.mgr.Edit(func(state *registry.State) error {
		i, err := registry.ResolveIndex(state, acc.Key)
		if err != nil {
			return err
		}
		if newName != "" && collision(state, i, newName) {
			return fmt.Errorf("alias collides with another account identifier")
		}
		state.Accounts[i].Alias = newName
		return nil
	})
	switch {
	case err != nil:
		ui.Err.Fail("%s", sentence(err.Error()))
	case newName == "":
		ui.Out.Success("Cleared the name of %s", registry.Sanitize(acc.Email))
	default:
		ui.Out.Success("Renamed %s to %s", registry.Sanitize(acc.Email), ui.Out.AccentBold(newName))
	}
}

// deleteAt removes row idx from the registry after confirmation. Files stay.
func (p *picker) deleteAt(idx int) {
	acc := p.state.Accounts[idx]
	if len(p.state.Accounts) == 1 {
		ui.Err.Warn("Cannot remove the only account.")
		return
	}
	if p.running[acc.Key] {
		ui.Err.Warn("%s has a running session; stop it first (or: freebuff-auth remove %d --yes --force).",
			accountLabel(acc), idx+1)
		return
	}
	answer, ok := p.prompt(fmt.Sprintf("Remove %s from freebuff-auth? %s", ui.Out.Bold(accountLabel(acc)),
		ui.Out.Dim("Its profile folder is kept. [y/N]")))
	if !ok || !strings.EqualFold(answer, "y") {
		ui.Out.Printf("  %s\n", ui.Out.Dim("Cancelled."))
		return
	}
	err := p.mgr.Edit(func(state *registry.State) error {
		i := -1
		for j, a := range state.Accounts {
			if a.Key == acc.Key {
				i = j
				break
			}
		}
		if i < 0 {
			return fmt.Errorf("account not found")
		}
		if len(state.Accounts) == 1 {
			return fmt.Errorf("cannot remove the only account")
		}
		if acc.Key == state.Active {
			next := i + 1
			if next >= len(state.Accounts) {
				next = i - 1
			}
			state.Active = state.Accounts[next].Key
		}
		state.Accounts = append(state.Accounts[:i], state.Accounts[i+1:]...)
		return nil
	})
	if err != nil {
		ui.Err.Fail("Remove failed: %v", err)
		return
	}
	ui.Out.Success("Removed %s %s", accountLabel(acc), ui.Out.Dim("(profile kept at "+acc.ConfigDir+")"))
}

// refreshAt re-fetches one account's balance (`c`). It only talks to the
// configured endpoint, honouring the sandbox guard.
func (p *picker) refreshAt(idx int) {
	acc := p.state.Accounts[idx]
	baseURL := credits.BaseURLFromEnv(os.Getenv)
	sandbox.RequireLoopback(baseURL)

	cfg, err := config.Load(p.mgr.Root)
	if err != nil {
		ui.Err.Fail("Reading config: %v", err)
		return
	}
	ui.Out.Info("Fetching Bucks for %s…", accountLabel(acc))
	client := credits.New(baseURL)
	cache := credits.NewCache(p.mgr.Root)
	row := fetchBalanceCtx(context.Background(), client, cache, acc, true,
		time.Duration(cfg.CreditsTTLSeconds())*time.Second)
	p.credits[acc.Key] = credits.Format(row.Entry.Snapshot, row.Status)
	ui.Out.Success("%s: %s Bucks", accountLabel(acc), styleBucks(ui.Out, p.credits[acc.Key]))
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
