package ui

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlainStreamHasNoANSI(t *testing.T) {
	var b bytes.Buffer
	s := Plain(&b)
	s.Success("Switched to %s", "work")
	s.Warn("careful")
	s.Fail("nope")
	s.Info("doing")
	s.Hint("freebuff-auth list", "see accounts")
	s.Title("freebuff-auth", "2 accounts")
	if strings.Contains(b.String(), "\x1b[") {
		t.Fatalf("plain stream emitted ANSI: %q", b.String())
	}
	want := "✓ Switched to work\n! careful\n✗ nope\n› doing\n  › freebuff-auth list  see accounts\nfreebuff-auth  2 accounts\n"
	if b.String() != want {
		t.Fatalf("got\n%q\nwant\n%q", b.String(), want)
	}
}

func TestColoredStreamWrapsAndStrips(t *testing.T) {
	var b bytes.Buffer
	s := Colored(&b)
	s.Success("ok")
	out := b.String()
	if !strings.Contains(out, "\x1b[32m✓\x1b[0m") {
		t.Fatalf("expected green check, got %q", out)
	}
	if Strip(out) != "✓ ok\n" {
		t.Fatalf("Strip = %q", Strip(out))
	}
}

func TestWidthPadTruncate(t *testing.T) {
	c := Colored(&bytes.Buffer{})
	if got := Width(c.Green("ab●")); got != 3 {
		t.Fatalf("Width = %d, want 3", got)
	}
	if got := Pad(c.Bold("ab"), 4); Strip(got) != "ab  " {
		t.Fatalf("Pad = %q", Strip(got))
	}
	if got := PadLeft("7", 3); got != "  7" {
		t.Fatalf("PadLeft = %q", got)
	}
	if got := Truncate("verylongname@example.com", 10); got != "verylongn…" {
		t.Fatalf("Truncate = %q", got)
	}
	if got := Truncate("short", 10); got != "short" {
		t.Fatalf("Truncate short = %q", got)
	}
}

func TestTableAlignsVisibleText(t *testing.T) {
	c := Colored(&bytes.Buffer{})
	tbl := Table{
		Columns: []Column{{Header: "#", Align: Right}, {Header: "NAME"}, {Header: "BUCKS", Align: Right}},
		Rows: [][]string{
			{"1", c.AccentBold("work"), "42"},
			{"10", "personal", c.Dim("—")},
		},
	}
	got := Strip(tbl.Render(c))
	want := "" +
		"   #  NAME      BUCKS\n" +
		"   1  work         42\n" +
		"  10  personal      —\n"
	if got != want {
		t.Fatalf("table:\n%s\nwant:\n%s", got, want)
	}
}

func TestKVSkipsEmptyAndAligns(t *testing.T) {
	var b bytes.Buffer
	Plain(&b).KV([2]string{"Email", "a@example.com"}, [2]string{"Alias", ""}, [2]string{"Profile", "/p"})
	want := "  Email    a@example.com\n  Profile  /p\n"
	if b.String() != want {
		t.Fatalf("KV:\n%q\nwant\n%q", b.String(), want)
	}
}

func TestWantColorHonoursNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("FORCE_COLOR", "1")
	Init(false)
	if Out.Color() || Err.Color() {
		t.Fatal("NO_COLOR must win over FORCE_COLOR")
	}
	t.Setenv("NO_COLOR", "")
	Init(true)
	if Out.Color() {
		t.Fatal("--no-color must disable colour")
	}
	Init(false)
	if !Out.Color() {
		t.Fatal("FORCE_COLOR should enable colour on a non-TTY")
	}
	t.Setenv("FORCE_COLOR", "")
	Init(false)
	if Out.Color() {
		t.Fatal("non-TTY test stdout must be plain")
	}
}
