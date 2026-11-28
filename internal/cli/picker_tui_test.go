package cli

import (
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

func TestDecodeKeys(t *testing.T) {
	cases := []struct {
		in   string
		want []pickKey
	}{
		{"\x1b[A", []pickKey{keyUp}},
		{"\x1b[B", []pickKey{keyDown}},
		{"\x1bOA", []pickKey{keyUp}},
		{"\x1b[H\x1b[F", []pickKey{keyHome, keyEnd}},
		{"jk", []pickKey{keyDown, keyUp}},
		{"\r", []pickKey{keyEnter}},
		{"q", []pickKey{keyQuit}},
		{"\x03", []pickKey{keyQuit}},
		{"\x1b", []pickKey{keyQuit}},
		{"rdc", []pickKey{keyRename, keyDelete, keyRefresh}},
		{"\x1b[1~", nil}, // unknown sequence is swallowed, not read as quit
	}
	for _, c := range cases {
		var got []pickKey
		for _, ev := range decodeKeys([]byte(c.in)) {
			got = append(got, ev.key)
		}
		if len(got) != len(c.want) {
			t.Fatalf("decodeKeys(%q) = %v, want %v", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("decodeKeys(%q) = %v, want %v", c.in, got, c.want)
			}
		}
	}
	if evs := decodeKeys([]byte("3")); len(evs) != 1 || evs[0].key != keyDigit || evs[0].digit != 3 {
		t.Fatalf("digit decode: %+v", evs)
	}
}

func TestPickModel_Update(t *testing.T) {
	m := pickModel{cursor: 0, n: 3}
	m.update(pickEvent{key: keyUp})
	if m.cursor != 2 {
		t.Fatalf("up from 0 should wrap to 2, got %d", m.cursor)
	}
	m.update(pickEvent{key: keyDown})
	if m.cursor != 0 {
		t.Fatalf("down from 2 should wrap to 0, got %d", m.cursor)
	}
	m.update(pickEvent{key: keyDigit, digit: 2})
	if m.cursor != 1 {
		t.Fatalf("digit 2 should move to 1, got %d", m.cursor)
	}
	m.update(pickEvent{key: keyDigit, digit: 9})
	if m.cursor != 1 {
		t.Fatalf("out-of-range digit must not move, got %d", m.cursor)
	}
	if act := m.update(pickEvent{key: keyEnter}); act != actSelect {
		t.Fatalf("enter = %v", act)
	}
	if act := m.update(pickEvent{key: keyRename}); act != actRename {
		t.Fatalf("r = %v", act)
	}
	if act := (&pickModel{}).update(pickEvent{key: keyDown}); act != actQuit {
		t.Fatalf("empty model should quit, got %v", act)
	}
}

func TestPickerFrame_MarksCursorRow(t *testing.T) {
	state := &registry.State{
		Active: "a",
		Accounts: []registry.Account{
			{Key: "a", Email: "a@example.com", Alias: "work"},
			{Key: "b", Email: "b@example.com"},
		},
	}
	p := &picker{state: state, running: map[string]bool{}, credits: map[string]string{"a": "42"}}
	lines := p.frame(ui.Plain(nil), 1)
	var rowA, rowB string
	for _, l := range lines {
		switch {
		case strings.Contains(l, "work"):
			rowA = l
		case strings.Contains(l, "b@example.com"):
			rowB = l
		}
	}
	if !strings.HasPrefix(rowB, ui.SymArrow) {
		t.Fatalf("cursor row should start with the arrow: %q", rowB)
	}
	if strings.HasPrefix(rowA, ui.SymArrow) {
		t.Fatalf("non-cursor row must not have the arrow: %q", rowA)
	}
	if !strings.Contains(rowA, "42") || !strings.Contains(rowA, "active") {
		t.Fatalf("row A missing bucks/active: %q", rowA)
	}
	if !strings.Contains(lines[len(lines)-1], "enter select") {
		t.Fatalf("frame should end with key help: %q", lines[len(lines)-1])
	}
}
