package orca

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Only an explicitly confirmed follow-up may use a single attachment preview.
// This is a consistency check, not a cryptographic proof of hidden content.
var cardLayout = regexp.MustCompile(`^Enter a coding task or / for commands ╰─+╯ ┌─+┐X ([^📄┌└]+)… 📄 ([0-9,]+) chars └─+┘$`)

func previewMatches(card, brief string) bool {
	m := cardLayout.FindStringSubmatch(card)
	if m == nil || len(m[1]) < 25 || !strings.HasPrefix(strings.Join(strings.Fields(brief), " "), m[1]) {
		return false
	}
	n := strconv.Itoa(len(utf16.Encode([]rune(brief))))
	for i := len(n) - 3; i > 0; i -= 3 {
		n = n[:i] + "," + n[i:]
	}
	return m[2] == n
}
