package cli

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// pickKey is one decoded keypress.
type pickKey int

const (
	keyNone pickKey = iota
	keyUp
	keyDown
	keyHome
	keyEnd
	keyEnter
	keyQuit
	keyRename
	keyDelete
	keyRefresh
	keyDigit // value carried separately
)

type pickEvent struct {
	key   pickKey
	digit int
}

// decodeKeys turns raw terminal bytes into events. Arrow keys arrive as
// ESC [ A/B (or ESC O A/B); a lone ESC means quit.
func decodeKeys(b []byte) []pickEvent {
	var out []pickEvent
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == 0x1b:
			if i+2 < len(b) && (b[i+1] == '[' || b[i+1] == 'O') {
				switch b[i+2] {
				case 'A':
					out = append(out, pickEvent{key: keyUp})
				case 'B':
					out = append(out, pickEvent{key: keyDown})
				case 'H':
					out = append(out, pickEvent{key: keyHome})
				case 'F':
					out = append(out, pickEvent{key: keyEnd})
				}
				i += 2
				// Skip the rest of longer sequences such as ESC [ 1 ~.
				for i+1 < len(b) && b[i] >= '0' && b[i] <= '9' {
					i++
				}
				continue
			}
			out = append(out, pickEvent{key: keyQuit})
		case c == '\r' || c == '\n':
			out = append(out, pickEvent{key: keyEnter})
		case c == 0x03 || c == 0x04 || c == 'q' || c == 'Q':
			out = append(out, pickEvent{key: keyQuit})
		case c == 'k' || c == 'K':
			out = append(out, pickEvent{key: keyUp})
		case c == 'j' || c == 'J':
			out = append(out, pickEvent{key: keyDown})
		case c == 'g':
			out = append(out, pickEvent{key: keyHome})
		case c == 'G':
			out = append(out, pickEvent{key: keyEnd})
		case c == 'r' || c == 'R':
			out = append(out, pickEvent{key: keyRename})
		case c == 'd' || c == 'D':
			out = append(out, pickEvent{key: keyDelete})
		case c == 'c' || c == 'C':
			out = append(out, pickEvent{key: keyRefresh})
		case c >= '1' && c <= '9':
			out = append(out, pickEvent{key: keyDigit, digit: int(c - '0')})
		}
	}
	return out
}

type pickAction int

const (
	actNone pickAction = iota
	actSelect
	actQuit
	actRename
	actDelete
	actRefresh
)

// pickModel is the cursor state of the interactive picker.
type pickModel struct {
	cursor int
	n      int
}

// update applies one event and returns what the caller should do, acting on
// m.cursor.
func (m *pickModel) update(ev pickEvent) pickAction {
	if m.n == 0 {
		return actQuit
	}
	switch ev.key {
	case keyUp:
		m.cursor = (m.cursor - 1 + m.n) % m.n
	case keyDown:
		m.cursor = (m.cursor + 1) % m.n
	case keyHome:
		m.cursor = 0
	case keyEnd:
		m.cursor = m.n - 1
	case keyDigit:
		if ev.digit >= 1 && ev.digit <= m.n {
			m.cursor = ev.digit - 1
		}
	case keyEnter:
		return actSelect
	case keyQuit:
		return actQuit
	case keyRename:
		return actRename
	case keyDelete:
		return actDelete
	case keyRefresh:
		return actRefresh
	}
	return actNone
}

const pickerKeysHelp = "↑↓ move · enter select · r rename · d remove · c refresh bucks · q quit"

// frame renders the whole picker for the cursor position. Lines carry no
// trailing newline; the raw-mode loop joins them with CRLF.
func (p *picker) frame(s *ui.Stream, cursor int) []string {
	lines := []string{
		s.AccentBold("Switch account") + "  " + s.Dim(plural(len(p.state.Accounts), "account", "accounts")),
		"",
	}
	for i, row := range p.tableLines(s, cursor) {
		if i == 0 {
			lines = append(lines, "  "+row) // header
			continue
		}
		mark := " "
		if i-1 == cursor {
			mark = s.Accent(ui.SymArrow)
		}
		lines = append(lines, mark+" "+row)
	}
	lines = append(lines, "", "  "+s.Dim(pickerKeysHelp))
	return lines
}

// tableLines renders the header plus one line per account. cursor < 0 means no
// highlight (line mode).
func (p *picker) tableLines(s *ui.Stream, cursor int) []string {
	t := ui.Table{Indent: "", Columns: []ui.Column{
		{Header: "#", Align: ui.Right},
		{Header: "NAME"},
		{Header: "EMAIL"},
		{Header: "BUCKS", Align: ui.Right},
		{Header: "HOURS", Align: ui.Right},
		{Header: "STATUS"},
	}}
	for i, acc := range p.state.Accounts {
		// Same columns as `list`: NAME is the alias (— when unset), EMAIL always.
		name := s.Dim(ui.SymDash)
		if acc.Alias != "" {
			name = registry.Sanitize(ui.Truncate(acc.Alias, 20))
			if i == cursor {
				name = s.AccentBold(name)
			}
		}
		email := registry.Sanitize(ui.Truncate(acc.Email, 32))
		if i == cursor {
			email = s.Bold(email)
		}
		var status []string
		if acc.Key == p.state.Active {
			status = append(status, s.Green(ui.SymActive+" active"))
		}
		if p.running[acc.Key] {
			status = append(status, s.Green("running"))
		}
		t.Rows = append(t.Rows, []string{
			s.Dim(fmt.Sprint(i + 1)), name, email, styleBucks(s, p.credits[acc.Key]), styleHours(s, p.credits[acc.Key]), strings.Join(status, s.Dim(" · ")),
		})
	}
	return strings.Split(strings.TrimRight(t.Render(s), "\n"), "\n")
}

// interactive reports whether the arrow-key picker can run. FREEBUFF_AUTH_PICKER=line
// forces the numbered prompt.
func interactive() bool {
	if os.Getenv("FREEBUFF_AUTH_PICKER") == "line" {
		return false
	}
	return ui.IsTerminal(os.Stdin) && ui.IsTerminal(os.Stdout)
}

// runTUI is the arrow-key picker. It returns the chosen action and row.
func (p *picker) runTUI(start int) (pickAction, int, error) {
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return actNone, 0, err
	}
	s := ui.Out
	w := os.Stdout
	fmt.Fprint(w, "\x1b[?25l") // hide cursor
	drawn := 0
	clear := func() {
		if drawn > 0 {
			fmt.Fprintf(w, "\r\x1b[%dA\x1b[J", drawn)
		}
		drawn = 0
	}
	defer func() {
		clear()
		fmt.Fprint(w, "\x1b[?25h")
		_ = term.Restore(fd, old)
	}()

	m := pickModel{cursor: start, n: len(p.state.Accounts)}
	if m.cursor < 0 || m.cursor >= m.n {
		m.cursor = 0
	}
	draw := func() {
		clear()
		lines := p.frame(s, m.cursor)
		fmt.Fprint(w, strings.Join(lines, "\r\n")+"\r\n")
		drawn = len(lines)
	}
	draw()

	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return actQuit, m.cursor, nil
		}
		for _, ev := range decodeKeys(buf[:n]) {
			if act := m.update(ev); act != actNone {
				return act, m.cursor, nil
			}
		}
		draw()
	}
}
