package registry

import (
	"fmt"
	"time"
)

func register(state *State, profile Profile, dir string, original bool, alias string) (Account, error) {
	if err := validateAlias(alias); err != nil {
		return Account{}, err
	}
	for i := range state.Accounts {
		a := state.Accounts[i]
		if a.ConfigDir == dir || (original && a.Original) {
			if alias != "" {
				if collision(state, i, alias) {
					return Account{}, fmt.Errorf("alias collides with another account identifier")
				}
			}
			existing := &state.Accounts[i]
			existing.UserID = profile.ID
			existing.Email = profile.Email
			existing.Name = profile.Name
			existing.ConfigDir = dir
			if alias != "" {
				existing.Alias = alias
			}
			account := *existing
			old := state.Active
			state.Active = account.Key
			if old != account.Key {
				state.Previous = old
			}
			return account, nil
		}
	}
	if alias != "" && collision(state, -1, alias) {
		return Account{}, fmt.Errorf("alias collides with another account identifier")
	}
	key, err := newUUID()
	if err != nil {
		return Account{}, err
	}
	account := Account{
		Key:           key,
		UserID:        profile.ID,
		Email:         profile.Email,
		Name:          profile.Name,
		Alias:         alias,
		ConfigDir:     dir,
		Original:      original,
		CreatedAtUnix: uint64(time.Now().Unix()),
	}
	old := state.Active
	state.Active = account.Key
	if old != account.Key {
		state.Previous = old
	}
	state.Accounts = append(state.Accounts, account)
	return account, nil
}
