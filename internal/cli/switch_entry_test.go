package cli

import (
	"reflect"
	"testing"
)

// freebuff-switch is the account picker (Rust parity: `freebuff-switch [--run]`),
// not a second copy of freebuff-auth.
func TestSwitchArgs(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, []string{"switch"}},
		{[]string{"--run"}, []string{"switch", "--run"}},
		{[]string{"--no-activate"}, []string{"switch", "--no-activate"}},
		{[]string{"--json", "--run"}, []string{"switch", "--json", "--run"}},
		{[]string{"2"}, []string{"switch", "2"}},
		{[]string{"work", "--run", "--", "--continue"}, []string{"switch", "work", "--run", "--", "--continue"}},
		// Meta commands keep working so installers can smoke-test the binary.
		{[]string{"--version"}, []string{"--version"}},
		{[]string{"-V"}, []string{"-V"}},
		{[]string{"version"}, []string{"version"}},
		{[]string{"--help"}, []string{"switch-help"}},
		{[]string{"-h"}, []string{"switch-help"}},
		{[]string{"help"}, []string{"switch-help"}},
	}
	for _, c := range cases {
		if got := SwitchArgs(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SwitchArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSwitchHelpPrintsPickerUsage(t *testing.T) {
	out, err := captureStdout(t, func() error { return Run([]string{"switch-help"}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"freebuff-switch", "--run", "--no-activate"} {
		if !contains(out, want) {
			t.Fatalf("switch help missing %q:\n%s", want, out)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// The npm package ships one binary; its freebuff-switch launcher calls
// `freebuff-auth --as-freebuff-switch ...`.
func TestEntryArgs(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{"list"}, []string{"list"}},
		{[]string{AsSwitchFlag}, []string{"switch"}},
		{[]string{AsSwitchFlag, "--run"}, []string{"switch", "--run"}},
		{[]string{AsSwitchFlag, "--version"}, []string{"--version"}},
		{[]string{AsSwitchFlag, "--help"}, []string{"switch-help"}},
		// Only the first argument counts.
		{[]string{"list", AsSwitchFlag}, []string{"list", AsSwitchFlag}},
	}
	for _, c := range cases {
		if got := EntryArgs(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("EntryArgs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
