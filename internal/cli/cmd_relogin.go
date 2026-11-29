package cli

import (
	"fmt"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/freebuff"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// sharedLoginGroups lists, as account numbers, the accounts that hold the
// same login token (the server sees each group as one account).
func sharedLoginGroups(state *registry.State) [][]int {
	var out [][]int
	for _, g := range registry.SharedLogins(state.Accounts) {
		nums := make([]int, 0, len(g))
		for _, i := range g {
			nums = append(nums, AccountNumber(state, state.Accounts[i].Key))
		}
		out = append(out, nums)
	}
	return out
}

// sharedLoginOf returns the other account numbers sharing acc's login.
func sharedLoginOf(state *registry.State, key string) []int {
	me := AccountNumber(state, key)
	for _, g := range sharedLoginGroups(state) {
		for _, n := range g {
			if n == me {
				var others []int
				for _, o := range g {
					if o != me {
						others = append(others, o)
					}
				}
				return others
			}
		}
	}
	return nil
}

func joinNums(nums []int) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(parts, ", ")
}

// warnSharedLogins explains that some accounts sign in with one login, so
// Freebuff (and the balance) treats them as one account.
func warnSharedLogins(s *ui.Stream, state *registry.State) {
	groups := sharedLoginGroups(state)
	if len(groups) == 0 {
		return
	}
	for _, g := range groups {
		s.Println()
		s.Printf("  %s Accounts %s use the same login, so Freebuff signs them in as one account\n", s.Red(ui.SymFail), joinNums(g))
		s.Printf("    %s\n", s.Dim("and they show one shared balance. Log each one in again:"))
		var hints [][2]string
		for _, n := range g[1:] {
			hints = append(hints, [2]string{fmt.Sprintf("freebuff-auth relogin %d", n), "sign in with that account's own email"})
		}
		s.Hints(hints...)
	}
}

// cmdRelogin signs a registered account in again inside its own profile,
// replacing whatever login it holds. Chats and settings in the profile stay.
func (a *App) cmdRelogin(mgr *registry.Manager) error {
	if len(a.args) != 2 {
		return fmt.Errorf("usage: freebuff-auth relogin <query>")
	}
	if _, err := ensureFreebuff(); err != nil {
		return err
	}
	state, err := mgr.List()
	if err != nil {
		return err
	}
	idx, err := registry.ResolveIndex(&state, a.args[1])
	if err != nil {
		return err
	}
	acc := state.Accounts[idx]

	// A running session of this account reads its login from this profile;
	// swapping it underneath would sign that session out or mix accounts.
	// Sessions of other accounts are not affected.
	if running, err := runs.NewStore().IsAccountRunning(acc.Key); err == nil && running {
		return fmt.Errorf("account #%d has a running Freebuff session; close it first (see: freebuff-auth sessions), then run relogin again", idx+1)
	}

	restore, commit, err := registry.ResetLogin(acc.ConfigDir)
	if err != nil {
		return fmt.Errorf("signing %s out: %w", acc.Email, err)
	}
	ui.Err.Info("Log in as %s in the browser window Freebuff opens", ui.Err.Bold(acc.Email))
	if err := freebuff.Run(acc.ConfigDir, []string{"login"}); err != nil {
		_ = restore()
		return fmt.Errorf("freebuff login failed (the previous login was put back): %w", err)
	}
	profile, err := registry.ReadProfile(acc.ConfigDir)
	if err != nil || profile == nil {
		_ = restore()
		return fmt.Errorf("freebuff login wrote no usable credentials (the previous login was put back)")
	}
	if profile.ID != acc.UserID {
		_ = restore()
		return fmt.Errorf("you logged in as %s, but account #%d is %s; nothing was changed. "+
			"Run it again and pick %s (or add the other one with: freebuff-auth login)",
			registry.Sanitize(profile.Email), idx+1, registry.Sanitize(acc.Email), registry.Sanitize(acc.Email))
	}
	commit()

	var updated registry.Account
	if err := mgr.Edit(func(st *registry.State) error {
		for i := range st.Accounts {
			if st.Accounts[i].Key == acc.Key {
				st.Accounts[i].Email, st.Accounts[i].Name = profile.Email, profile.Name
				updated = st.Accounts[i]
			}
		}
		return nil
	}); err != nil {
		return err
	}
	state, _ = mgr.List()
	if a.jsonMode {
		return a.jsonOutput(true, map[string]interface{}{"account": updated, "shares_login_with": sharedLoginOf(&state, acc.Key)})
	}
	ui.Out.Success("Logged in again as %s", who(ui.Out, updated))
	if others := sharedLoginOf(&state, acc.Key); len(others) > 0 {
		ui.Out.Warn("It still shares a login with %s. Run relogin for those accounts too.", joinNums(others))
		return nil
	}
	warnSharedLogins(ui.Out, &state)
	return nil
}
