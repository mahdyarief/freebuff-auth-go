package ui

import (
	"fmt"
	"strings"
)

// Align is a column alignment.
type Align int

const (
	Left Align = iota
	Right
)

// Column describes one table column.
type Column struct {
	Header string
	Align  Align
	// Max truncates plain cell text to this many runes (0 = no limit).
	Max int
}

// Table is an aligned, header-labelled table. Cells may already contain colour;
// widths are measured on visible text.
type Table struct {
	Columns []Column
	Rows    [][]string
	// Indent is printed before every line (default two spaces).
	Indent string
}

// Render returns the table as text, one line per row, with a dim header.
func (t Table) Render(s *Stream) string {
	indent := t.Indent
	if indent == "" {
		indent = "  "
	}
	widths := make([]int, len(t.Columns))
	cells := make([][]string, len(t.Rows))
	for i, c := range t.Columns {
		widths[i] = Width(c.Header)
	}
	for r, row := range t.Rows {
		cells[r] = make([]string, len(t.Columns))
		for i := range t.Columns {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			if m := t.Columns[i].Max; m > 0 && !strings.Contains(cell, "\x1b[") {
				cell = Truncate(cell, m)
			}
			cells[r][i] = cell
			if w := Width(cell); w > widths[i] {
				widths[i] = w
			}
		}
	}

	var b strings.Builder
	line := func(values []string, header bool) {
		parts := make([]string, len(values))
		for i, v := range values {
			if header {
				v = s.Dim(v)
			}
			if t.Columns[i].Align == Right {
				parts[i] = PadLeft(v, widths[i])
			} else {
				parts[i] = Pad(v, widths[i])
			}
		}
		fmt.Fprintf(&b, "%s%s\n", indent, strings.TrimRight(strings.Join(parts, "  "), " "))
	}

	headers := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		headers[i] = c.Header
	}
	line(headers, true)
	for _, row := range cells {
		line(row, false)
	}
	return b.String()
}

// Print writes the rendered table.
func (t Table) Print(s *Stream) { fmt.Fprint(s.W, t.Render(s)) }
