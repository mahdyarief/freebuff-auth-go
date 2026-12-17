package cli

import (
	"slices"
	"testing"
)

func TestMonitorSelection(t *testing.T) {
	t.Setenv("ORCA_TERMINAL_HANDLE", "")
	t.Setenv("ORCA_AGENT_SESSION_ID", "")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "local"}, {[]string{"--adapter=orca"}, ""},
		{[]string{"--terminal", "term_a", "--cwd", ".", "--check"}, "orca"},
		{[]string{"--terminal", "term_a"}, "orca"},
		{[]string{"--check"}, ""}, {[]string{"--watch", "4"}, ""},
		{[]string{"--watch", "9223372036854775807"}, ""},
		{[]string{"--adapter", "local"}, ""}, {[]string{"--cwd", "--table"}, ""},
	} {
		o, err := parseMonitorCommandOptions(tc.args)
		if (tc.want == "") != (err != nil) || err == nil && o.adapter != tc.want {
			t.Errorf("%v: %+v %v", tc.args, o, err)
		}
	}
	t.Setenv("ORCA_AGENT_SESSION_ID", "example")
	if o, _ := parseMonitorCommandOptions(nil); o.adapter != "orca" {
		t.Error(o)
	}
	t.Setenv("ORCA_AGENT_SESSION_ID", "")
	t.Setenv("ORCA_TERMINAL_HANDLE", "term_a")
	if o, _ := parseMonitorCommandOptions(nil); o.adapter != "orca" {
		t.Error(o)
	}
	for _, code := range []int{1, 2} {
		if ExitCodeFor(monitorExit(code)) != code {
			t.Error(code)
		}
	}
	if !slices.Equal(MonitorArgs("freebuff-ready", nil), []string{"monitor", "--check", "--json"}) || !slices.Equal(MonitorArgs("freebuff-monitor", []string{"--table"}), []string{"monitor", "--table"}) {
		t.Error("alias flags")
	}
	if monitorString("x\033y") != "x?y" {
		t.Error("control character in table")
	}
}

func TestMonitorWorkerFlags(t *testing.T) {
	base := []string{"--cwd", ".", "--terminal", "term_a"}
	for _, tc := range []struct {
		args  []string
		valid bool
	}{
		{[]string{"--reserve"}, true}, {[]string{"--reserve", "--watch", "5"}, false},
		{[]string{"--verify", "ctx_a", "--recover"}, true}, {[]string{"--recover"}, false},
		{[]string{"--reserve", "--verify", "ctx_a"}, false},
		{[]string{"--verify", "ctx_a", "--terminal", "term_b"}, false},
	} {
		o, err := parseMonitorCommandOptions(append(base, tc.args...))
		if (err == nil) != tc.valid || tc.valid && (!o.json || !o.check) {
			t.Error(tc, err)
		}
	}
	m := map[string]any{"terminal": "term_a", "status": "busy", "cwd": "private", "dispatch_details": []string{"x"}}
	compactMonitor(m)
	if len(m) != 2 || m["status"] != "busy" {
		t.Error(m)
	}
}
