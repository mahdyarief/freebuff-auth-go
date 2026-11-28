package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// PickerResult represents the result of an interactive account selection.
type PickerResult struct {
	Index int    // -1 if cancelled
	Key   string // account key, empty if cancelled
}

// PickAccount displays an interactive account picker and returns the selected account.
// Returns a PickerResult with Index=-1 if the user cancels (Ctrl+C, Ctrl+D, or empty input).
func PickAccount(mgr *registry.Manager, accounts []registry.Account, activeKey string) (*PickerResult, error) {
	if len(accounts) == 0 {
		return &PickerResult{Index: -1}, nil
	}

	// Display the list
	fmt.Println("Select an account:")
	fmt.Println()

	for i, acc := range accounts {
		marker := "  "
		if acc.Key == activeKey {
			marker = "> "
		}
		line := fmt.Sprintf("%s%d. %s <%s>", marker, i+1, acc.Email, acc.UserID)
		if acc.Alias != "" {
			line += fmt.Sprintf(" (alias: %s)", acc.Alias)
		}
		if acc.Key == activeKey {
			line += " [active]"
		}
		fmt.Println(line)

		if acc.Name != "" {
			fmt.Fprintf(os.Stderr, "   Name: %s\n", acc.Name)
		}
		fmt.Fprintf(os.Stderr, "   Config: %s\n", acc.ConfigDir)
		fmt.Println()
	}

	fmt.Print("Choice (number, or q to quit): ")

	// Read input
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		// EOF or error
		return &PickerResult{Index: -1}, nil
	}
	input := strings.TrimSpace(scanner.Text())

	if input == "" || input == "q" || input == "Q" {
		return &PickerResult{Index: -1}, nil
	}

	// Try parsing as number
	n, err := parseNumber(input)
	if err != nil {
		return &PickerResult{Index: -1}, fmt.Errorf("invalid choice: %s", input)
	}

	if n < 1 || n > len(accounts) {
		return &PickerResult{Index: -1}, fmt.Errorf("choice out of range: %d", n)
	}

	acc := accounts[n-1]
	return &PickerResult{
		Index: n - 1,
		Key:   acc.Key,
	}, nil
}

// parseNumber parses a string as a number, supporting various formats.
func parseNumber(s string) (int, error) {
	// Try direct integer parse
	n, err := parseInt(s)
	if err == nil {
		return n, nil
	}

	// Handle negative numbers as previous account reference
	if len(s) > 0 && s[0] == '-' {
		// "-" means previous account - handled elsewhere, but for picker we reject it
		return 0, fmt.Errorf("use 'q' to quit")
	}

	return 0, fmt.Errorf("not a number: %s", s)
}

// parseInt is a simple integer parser.
func parseInt(s string) (int, error) {
	if len(s) == 0 {
		return 0, fmt.Errorf("empty")
	}

	sign := 1
	start := 0
	if s[0] == '-' {
		sign = -1
		start = 1
	} else if s[0] == '+' {
		start = 1
	}

	if start >= len(s) {
		return 0, fmt.Errorf("no digits")
	}

	n := 0
	for i := start; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("non-digit: %c", c)
		}
		n = n*10 + int(c-'0')
		if n > 1000000 {
			return 0, fmt.Errorf("too large")
		}
	}

	return sign * n, nil
}
