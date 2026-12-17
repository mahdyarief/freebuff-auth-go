package orca

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

const idleView = `34m left · 42% ✕ End session
╭────╮
│ ▍Enter a coding task or / for commands │
╰────╯
 Glyph Cluster · ~/project · /model to
 change · Chat: test`

func TestScreen(t *testing.T) {
	for _, c := range []struct{ old, replace, want string }{
		{"34m", "34m", "idle"}, {"34m", "4:29", "idle"}, {"34m", "0:00", "expired"}, {"34m", "4:60", "time_unknown"}, {"to\n change", "to change", "idle"}, {"34m", "0m", "expired"},
		{"Glyph Cluster", "DeepSeek V4", "other_model"}, {"End session", "", "time_unknown"},
		{"▍", "queued ", "queue_signal"}, {"▍", "Account warning", "warning_or_dialog"},
		{"▍", "Driven by another agent", "warning_or_dialog"}, {"▍", "working...", "busy"},
		{"Enter a coding task", "secret draft", "draft_or_dialog"},
		{"╰────╯", "╰────╯\n│ 📄 4920 chars │\n╰────╯", "draft_or_dialog"},
		{"╰────╯", "", "incomplete_composer"},
	} {
		text := strings.Replace(idleView, c.old, c.replace, 1)
		if got := parseScreen(strings.Split(text, "\n")); got.State != c.want {
			t.Errorf("%s: got %+v want %s", c.replace, got, c.want)
		}
	}
}

func TestDecision(t *testing.T) {
	view := parseScreen(strings.Split(idleView, "\n"))
	s := monitor.Session{PID: 123, State: "idle"}
	c := candidate{session: s, id: "a", initial: view, current: view}
	if c.status(s, "a", nil) != "ready" || c.status(s, "b", nil) != "changed" || c.status(s, "a", []string{"id"}) != "dispatch_pending" {
		t.Fatal("identity/dispatch")
	}
	c.mail = 1
	if c.status(s, "a", nil) != "check_mail" {
		t.Fatal("pending mail")
	}
	c.mail = 0
	c.current.State = "busy"
	if c.status(s, "a", nil) == "ready" {
		t.Fatal("screen changed")
	}
}

func TestDispatchPages(t *testing.T) {
	pages := []string{
		`{"scope":{"source":"all"},"nextCursor":"next","workers":[{"terminal":"term_a","state":"succeeded","dispatchId":"done"}]}`,
		`{"scope":{"source":"all"},"workers":[{"terminal":"term_a","state":"starting","dispatchId":"pending"}]}`,
	}
	active := map[string][]string{"term_a": {}}
	q := func(dst any, args ...string) error {
		if len(pages) == 1 && args[len(args)-1] != "next" {
			t.Fatal("cursor")
		}
		err := json.Unmarshal([]byte(pages[0]), dst)
		pages = pages[1:]
		return err
	}
	l := ledger{ids: active, details: map[string][]worker{}}
	if err := l.dispatches(q, false); err != nil || len(active["term_a"]) != 1 || active["term_a"][0] != "pending" {
		t.Fatal(err, active)
	}
}

func TestOrcaSnapshot(t *testing.T) {
	dir := monitor.Canonical(t.TempDir())
	rows := []monitor.Session{{CWD: dir, PID: 123, State: "idle", CreditKnown: true, Credits: 0, Reason: "turn-finished"}}
	read := func() ([]monitor.Session, error) { return rows, nil }
	handle := func(int) string { return "term_a" }
	identify := func(monitor.Session) string { return "start/child" }
	scope := "all"
	q := func(dst any, args ...string) error {
		var raw string
		switch args[0] + " " + args[1] {
		case "terminal list":
			raw = `{"terminals":[{"handle":"term_a","incarnationId":"v1","ptyId":"p","executionHostId":"local","connected":true,"writable":true}]}`
		case "orchestration worker-list":
			raw = `{"workers":[],"scope":{"source":"` + scope + `"}}`
		case "orchestration inbox":
			raw = `{"messages":[]}`
		case "terminal read":
			b, _ := json.Marshal(strings.Split(idleView, "\n"))
			raw = `{"terminal":{"handle":"term_a","source":"screen","status":"running","tail":` + string(b) + "}}"
		default:
			return errors.New("unexpected Orca call")
		}
		return json.Unmarshal([]byte(raw), dst)
	}
	for _, tc := range []struct {
		cwd  string
		want string
	}{{dir, "ready"}, {dir + "-other", "unknown"}} {
		got, err := collect(rows, tc.cwd, []string{"term_a", "term_a"}, read, q, handle, identify)
		if err != nil || len(got) != 1 || got[0]["status"] != tc.want {
			t.Fatalf("%+v %v", got, err)
		}
	}

	scope = "bound"
	got, err := collect(rows, dir, []string{"term_a"}, read, q, handle, identify)
	if err != nil || len(got) != 1 || got[0]["status"] != "unknown" || got[0]["reason"] != "partial_dispatch_scope" || got[0]["draft"] != "empty" {
		t.Fatal(got, err)
	}
}
