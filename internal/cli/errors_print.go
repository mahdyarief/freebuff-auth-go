package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// PrintError reports a failed command on stderr: "✗ Message" plus, when one
// fits, a next step. With --json it stays a single plain line (stdout already
// carries the JSON document when the command produced one).
func PrintError(err error, args []string) {
	if _, ok := err.(monitorExit); ok {
		return
	}
	if err == nil {
		return
	}
	jsonMode, noColor := scanGlobalFlags(args)
	if jsonMode {
		var emitted *emittedJSONError
		if !errors.As(err, &emitted) {
			fmt.Fprintln(os.Stderr, string(jsonErrorEnvelope(err)))
		}
		return
	}
	ui.Init(noColor)
	s := ui.Err
	s.Fail("%s", sentence(err.Error()))
	if hints := hintsFor(err, commandName(args)); len(hints) > 0 {
		s.Hints(hints...)
	}
}

func scanGlobalFlags(args []string) (jsonMode, noColor bool) {
	for _, a := range args {
		switch a {
		case "--":
			return
		case "--json":
			jsonMode = true
		case "--no-color":
			noColor = true
		}
	}
	return
}

func commandName(args []string) string {
	for _, a := range args {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// sentence capitalises the first letter so errors read as messages.
func sentence(msg string) string {
	r, n := utf8.DecodeRuneInString(msg)
	if r == utf8.RuneError || !unicode.IsLower(r) {
		return msg
	}
	return string(unicode.ToUpper(r)) + msg[n:]
}

// hintsFor returns next-step suggestions for common failures.
func hintsFor(err error, cmd string) [][2]string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no accounts registered"):
		return [][2]string{
			{"freebuff-auth login", "log in your first account"},
			{"freebuff-auth import <freebuff-dir>", "or copy in a profile you already logged in with"},
		}
	case strings.Contains(msg, "no active account"):
		return [][2]string{{"freebuff-auth switch", "pick an account"}}
	case strings.Contains(msg, "no account matches"), strings.Contains(msg, "invalid account number"):
		return [][2]string{{"freebuff-auth list", "see account numbers and names"}}
	case strings.Contains(msg, "unknown command"):
		return [][2]string{{"freebuff-auth help", "all commands"}}
	case IsUsageError(msg) && cmd != "":
		if c, ok := findCommand(cmd); ok {
			return [][2]string{{"freebuff-auth " + c.Name + " --help", "options and examples"}}
		}
	case strings.Contains(msg, "network error"):
		return [][2]string{{"freebuff-auth credits --cached", "show the last known balance"}}
	case strings.Contains(msg, "finding freebuff"), strings.Contains(msg, "freebuff binary"):
		return [][2]string{{"npm install -g freebuff", "install the Freebuff CLI, or set FREEBUFF_BIN"}}
	}
	return nil
}
