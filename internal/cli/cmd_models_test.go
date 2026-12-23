package cli

import "testing"

func TestParseModelsArgs(t *testing.T) {
	ok := []struct {
		args []string
		want modelsOptions
	}{
		{nil, modelsOptions{}},
		{[]string{"--all"}, modelsOptions{all: true}},
		{[]string{"-a", "work"}, modelsOptions{account: "work"}},
		{[]string{"--account", "work", "--all"}, modelsOptions{account: "work", all: true}},
	}
	for _, tc := range ok {
		got, err := parseModelsArgs(tc.args)
		if err != nil || got != tc.want {
			t.Fatalf("parseModelsArgs(%v) = %#v, %v; want %#v", tc.args, got, err, tc.want)
		}
	}
	bad := [][]string{
		{"-a"},
		{"-a", ""},
		{"nope"},
	}
	for _, args := range bad {
		if _, err := parseModelsArgs(args); err == nil {
			t.Fatalf("parseModelsArgs(%v) should fail", args)
		}
	}
}
