// Package ui is freebuff-auth's terminal design system: colour that turns
// itself off when it should, a small set of symbols, aligned tables, label/value
// blocks and consistent success / warning / error / hint lines.
//
// Colour is decided per stream: it is on only for a terminal, and off with
// --no-color, NO_COLOR, TERM=dumb or a non-TTY (pipes, tests, --json).
// FORCE_COLOR turns it on regardless of the TTY check (not over --no-color).
package ui

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// Stream is a styled writer for one output stream.
type Stream struct {
	W     io.Writer
	color bool
}

var (
	// Out is stdout, Err is stderr. Both start plain; Init enables colour.
	Out = &Stream{W: os.Stdout}
	Err = &Stream{W: os.Stderr}
)

// Init decides colour for stdout and stderr. noColor comes from --no-color.
func Init(noColor bool) {
	Out = &Stream{W: os.Stdout, color: wantColor(os.Stdout, noColor)}
	Err = &Stream{W: os.Stderr, color: wantColor(os.Stderr, noColor)}
}

// Plain returns an uncoloured stream (used in tests and for --json).
func Plain(w io.Writer) *Stream { return &Stream{W: w} }

// Colored returns a stream that always colours (used in tests).
func Colored(w io.Writer) *Stream { return &Stream{W: w, color: true} }

func wantColor(f *os.File, noColor bool) bool {
	if noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	if os.Getenv("FORCE_COLOR") != "" {
		return enableVT(f)
	}
	if !term.IsTerminal(int(f.Fd())) {
		return false
	}
	return enableVT(f)
}

// IsTerminal reports whether f is an interactive terminal.
func IsTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// Color reports whether this stream emits ANSI colour.
func (s *Stream) Color() bool { return s.color }

// Symbols. They are plain Unicode that every modern terminal renders
// (Windows Terminal, conhost on Windows 10+, macOS, Linux).
const (
	SymOK     = "✓"
	SymFail   = "✗"
	SymWarn   = "!"
	SymArrow  = "›"
	SymActive = "●"
	SymIdle   = "○"
	SymDot    = "·"
	SymDash   = "—"
)

const (
	codeReset  = "\x1b[0m"
	codeBold   = "\x1b[1m"
	codeDim    = "\x1b[2m"
	codeRed    = "\x1b[31m"
	codeGreen  = "\x1b[32m"
	codeYellow = "\x1b[33m"
	codeCyan   = "\x1b[36m"
	codeMag    = "\x1b[35m"
)

func (s *Stream) wrap(code, text string) string {
	if !s.color || text == "" {
		return text
	}
	return code + text + codeReset
}

func (s *Stream) Bold(t string) string    { return s.wrap(codeBold, t) }
func (s *Stream) Dim(t string) string     { return s.wrap(codeDim, t) }
func (s *Stream) Red(t string) string     { return s.wrap(codeRed, t) }
func (s *Stream) Green(t string) string   { return s.wrap(codeGreen, t) }
func (s *Stream) Yellow(t string) string  { return s.wrap(codeYellow, t) }
func (s *Stream) Accent(t string) string  { return s.wrap(codeCyan, t) }
func (s *Stream) Magenta(t string) string { return s.wrap(codeMag, t) }

// AccentBold is the brand style for names and titles.
func (s *Stream) AccentBold(t string) string {
	if !s.color || t == "" {
		return t
	}
	return codeBold + codeCyan + t + codeReset
}

// Printf writes formatted text as-is.
func (s *Stream) Printf(format string, args ...any) { fmt.Fprintf(s.W, format, args...) }

// Println writes a line.
func (s *Stream) Println(args ...any) { fmt.Fprintln(s.W, args...) }

// Success prints "✓ message".
func (s *Stream) Success(format string, args ...any) {
	fmt.Fprintf(s.W, "%s %s\n", s.Green(SymOK), fmt.Sprintf(format, args...))
}

// Warn prints "! message".
func (s *Stream) Warn(format string, args ...any) {
	fmt.Fprintf(s.W, "%s %s\n", s.Yellow(SymWarn), fmt.Sprintf(format, args...))
}

// Fail prints "✗ message".
func (s *Stream) Fail(format string, args ...any) {
	fmt.Fprintf(s.W, "%s %s\n", s.Red(SymFail), fmt.Sprintf(format, args...))
}

// Info prints "› message" for progress lines.
func (s *Stream) Info(format string, args ...any) {
	fmt.Fprintf(s.W, "%s %s\n", s.Accent(SymArrow), fmt.Sprintf(format, args...))
}

// Hint prints an indented next-step suggestion: "  › command   what it does".
func (s *Stream) Hint(command, what string) {
	if what == "" {
		fmt.Fprintf(s.W, "  %s %s\n", s.Dim(SymArrow), s.Accent(command))
		return
	}
	fmt.Fprintf(s.W, "  %s %s  %s\n", s.Dim(SymArrow), s.Accent(command), s.Dim(what))
}

// Hints prints several next steps with their descriptions aligned.
func (s *Stream) Hints(pairs ...[2]string) {
	width := 0
	for _, p := range pairs {
		if w := Width(p[0]); w > width {
			width = w
		}
	}
	for _, p := range pairs {
		fmt.Fprintf(s.W, "  %s %s  %s\n", s.Dim(SymArrow), s.Accent(Pad(p[0], width)), s.Dim(p[1]))
	}
}

// Title prints a bold heading with an optional dim subtitle.
func (s *Stream) Title(title, subtitle string) {
	if subtitle == "" {
		fmt.Fprintf(s.W, "%s\n", s.AccentBold(title))
		return
	}
	fmt.Fprintf(s.W, "%s  %s\n", s.AccentBold(title), s.Dim(subtitle))
}

// KV prints aligned "label  value" lines, indented by two spaces. Empty values
// are skipped so callers can pass optional fields directly.
func (s *Stream) KV(pairs ...[2]string) {
	width := 0
	for _, p := range pairs {
		if p[1] != "" && Width(p[0]) > width {
			width = Width(p[0])
		}
	}
	for _, p := range pairs {
		if p[1] == "" {
			continue
		}
		fmt.Fprintf(s.W, "  %s  %s\n", s.Dim(Pad(p[0], width)), p[1])
	}
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

// Strip removes ANSI colour codes.
func Strip(t string) string { return ansi.ReplaceAllString(t, "") }

// Width is the visible width of t (ANSI codes ignored, one column per rune).
func Width(t string) int { return utf8.RuneCountInString(Strip(t)) }

// Pad right-pads t to width visible columns.
func Pad(t string, width int) string {
	if n := width - Width(t); n > 0 {
		return t + strings.Repeat(" ", n)
	}
	return t
}

// PadLeft left-pads t to width visible columns.
func PadLeft(t string, width int) string {
	if n := width - Width(t); n > 0 {
		return strings.Repeat(" ", n) + t
	}
	return t
}

// Truncate shortens t to at most width visible runes, ending with "…".
// It is meant for plain (uncoloured) cell text.
func Truncate(t string, width int) string {
	if width <= 0 || utf8.RuneCountInString(t) <= width {
		return t
	}
	r := []rune(t)
	if width == 1 {
		return "…"
	}
	return string(r[:width-1]) + "…"
}
