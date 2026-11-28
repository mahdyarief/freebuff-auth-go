package cli

import (
	"fmt"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// styleBucks colours a Bucks cell produced by credits.Format:
// "42" green, "0" yellow, "42*" with a dim star (cached), "!auth" red, "∞"
// accent, "—" dim.
func styleBucks(s *ui.Stream, v string) string {
	switch {
	case v == "" || v == ui.SymDash:
		return s.Dim(ui.SymDash)
	case v == "!auth":
		return s.Red("!auth")
	case v == "∞":
		return s.Accent("∞")
	case strings.HasSuffix(v, "*"):
		return styleBucks(s, strings.TrimSuffix(v, "*")) + s.Dim("*")
	case v == "0":
		return s.Yellow("0")
	default:
		return s.Green(v)
	}
}

// styleHours renders the hours cell beside Bucks ("3:00", cached "3:00*").
// Cells without a number stay blank so "—"/"!auth" are only shown once.
func styleHours(s *ui.Stream, bucks string) string {
	h := credits.HoursCell(bucks)
	switch {
	case h == "":
		return ""
	case h == "∞":
		return s.Accent(h)
	case strings.HasSuffix(h, "*"):
		return strings.TrimSuffix(h, "*") + s.Dim("*")
	default:
		return h
	}
}

// accountLabel is the name people recognise: alias, else email.
func accountLabel(acc registry.Account) string {
	return registry.Sanitize(runs.NameForAccount(acc))
}

func shortDate(unix uint64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(int64(unix), 0).Local().Format("2006-01-02")
}

// historyLabel describes the shared-history mode for headers.
func historyLabel(root string) string {
	cfg, err := config.Load(root)
	if err != nil {
		return ""
	}
	switch m := cfg.Mode(); m {
	case config.HistoryOff, "":
		return "history per account"
	default:
		return fmt.Sprintf("history shared (%s)", m)
	}
}

type accountTableOpts struct {
	activeKey string
	balances  map[string]string // nil hides the Bucks column
	resets    map[string]string // daily pool reset per account, beside Bucks
	running   map[string]int
}

// accountTable renders the shared account table used by list and status.
func accountTable(s *ui.Stream, state *registry.State, rows []registry.Account, o accountTableOpts) ui.Table {
	cols := []ui.Column{
		{Header: " "},
		{Header: "#", Align: ui.Right},
		{Header: "NAME", Max: 20},
		{Header: "EMAIL", Max: 32},
	}
	sameChat := map[string]bool{}
	if len(o.running) > 0 {
		sameChat = sameChatKeys()
	}
	if o.balances != nil {
		cols = append(cols, ui.Column{Header: "BUCKS", Align: ui.Right}, ui.Column{Header: "HOURS", Align: ui.Right}, ui.Column{Header: "RESETS", Align: ui.Right})
	}
	cols = append(cols, ui.Column{Header: "SESSION"}, ui.Column{Header: "ADDED"})

	t := ui.Table{Columns: cols}
	for _, acc := range rows {
		active := acc.Key == o.activeKey
		marker := " "
		if active {
			marker = s.Green(ui.SymActive)
		}
		name := s.Dim(ui.SymDash)
		if acc.Alias != "" {
			name = registry.Sanitize(ui.Truncate(acc.Alias, 20))
			if active {
				name = s.AccentBold(name)
			}
		}
		email := registry.Sanitize(ui.Truncate(acc.Email, 32))
		if acc.Alias == "" && active {
			email = s.AccentBold(email)
		}
		row := []string{marker, s.Dim(fmt.Sprint(AccountNumber(state, acc.Key))), name, email}
		if o.balances != nil {
			row = append(row, styleBucks(s, o.balances[acc.Key]), styleHours(s, o.balances[acc.Key]), s.Dim(o.resets[acc.Key]))
		}
		session := ""
		if n := o.running[acc.Key]; n == 1 {
			session = s.Green("running")
		} else if n > 1 {
			session = s.Green(fmt.Sprintf("running ×%d", n))
		}
		if session != "" && sameChat[acc.Key] {
			session += " " + s.Yellow("(same chat)")
		}
		row = append(row, session, s.Dim(shortDate(acc.CreatedAtUnix)))
		t.Rows = append(t.Rows, row)
	}
	return t
}

// sameChatKeys marks accounts with a live session on a chat another live
// session also holds (only possible with --force, or a chat picked in the TUI
// and recorded later).
func sameChatKeys() map[string]bool {
	out := map[string]bool{}
	records, err := runs.NewStore().List()
	if err != nil {
		return out
	}
	byChat := map[string][]string{}
	for _, r := range records {
		if r.ChatID != "" {
			byChat[r.ChatID] = append(byChat[r.ChatID], r.AccountKey)
		}
	}
	for _, keys := range byChat {
		if len(keys) > 1 {
			for _, k := range keys {
				out[k] = true
			}
		}
	}
	return out
}

// runningCounts maps account key → number of live freebuff-auth sessions.
func runningCounts() map[string]int {
	out := map[string]int{}
	records, err := runs.NewStore().List()
	if err != nil {
		return out
	}
	for _, r := range records {
		out[r.AccountKey]++
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// who renders an account for success messages: "work (alice@example.com)"
// with the name highlighted, or just the email when there is no alias.
func who(s *ui.Stream, acc registry.Account) string {
	if acc.Alias == "" {
		return s.AccentBold(registry.Sanitize(acc.Email))
	}
	return s.AccentBold(registry.Sanitize(acc.Alias)) + " " + s.Dim("("+registry.Sanitize(acc.Email)+")")
}

// printRunBanner is shown on stderr right before Freebuff takes the terminal.
func printRunBanner(acc registry.Account, binary string, args []string, bal *runBalance) {
	s := ui.Err
	s.Printf("%s Freebuff as %s\n", s.Accent(ui.SymArrow), who(s, acc))
	extra := ""
	if len(args) > 0 {
		extra = strings.Join(args, " ")
	}
	pairs := [][2]string{{"profile", acc.ConfigDir}}
	if bal != nil {
		pairs = append(pairs, bal.pairs...)
	}
	pairs = append(pairs, [2]string{"binary", s.Dim(binary)}, [2]string{"args", extra})
	s.KV(pairs...)
	printRunBalance(s, bal)
	s.Println()
}
