package registry

import (
	"fmt"
)

func sanitizeKey(name string) string {
	// Simple sanitize: remove problematic characters
	result := ""
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			result += string(r)
		}
	}
	if result == "" {
		result = "import"
	}
	return result
}

// ValidateAlias validates an alias string
func ValidateAlias(alias string) error {
	return validateAlias(alias)
}

// SetAlias sets an alias on an account in the state
func SetAlias(state *State, idx int, alias string) error {
	if idx < 0 || idx >= len(state.Accounts) {
		return fmt.Errorf("invalid account index")
	}
	if err := validateAlias(alias); err != nil {
		return err
	}
	state.Accounts[idx].Alias = alias
	return nil
}

// ClearAlias clears an alias on an account in the state
func ClearAlias(state *State, idx int) error {
	if idx < 0 || idx >= len(state.Accounts) {
		return fmt.Errorf("invalid account index")
	}
	state.Accounts[idx].Alias = ""
	return nil
}
