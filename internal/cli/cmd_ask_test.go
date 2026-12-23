package cli

import "testing"

func TestParseAskArgs(t *testing.T) {
	ok := []struct {
		args   []string
		want   askOptions
		reason string
	}{
		{[]string{"say hai"}, askOptions{prompt: "say hai"}, "bare prompt"},
		{[]string{"say", "hai"}, askOptions{prompt: "say hai"}, "words are joined"},
		{[]string{"auto", "0", "--model", "m", "say hai"}, askOptions{auto: true, min: 0, explicitMin: true, model: "m", prompt: "say hai"}, "auto with threshold and model"},
		{[]string{"auto", "--model", "m", "hi"}, askOptions{auto: true, min: autoMinBucks, model: "m", prompt: "hi"}, "auto with no threshold keeps the run auto default"},
		{[]string{"-a", "work", "--model", "m", "hi"}, askOptions{account: "work", model: "m", prompt: "hi"}, "-a account"},
		{[]string{"--", "--model", "not a flag", "here"}, askOptions{prompt: "--model not a flag here"}, "-- passes the rest verbatim"},
		{[]string{"--json", "hi"}, askOptions{prompt: "hi"}, "--json is ignored (stripped by Run)"},
	}
	for _, c := range ok {
		got, err := parseAskArgs(c.args)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", c.reason, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.reason, got, c.want)
		}
	}

	bad := [][]string{
		{},
		{"   "},
		{"--model", "m"},
		{"--model", ""},
		{"-a"},
		{"-a", "  ", "hi"},
		{"auto", "abc", "hi"},
		{"auto", "-a", "work", "hi"},
		{"--nope", "hi"},
	}
	for _, args := range bad {
		if _, err := parseAskArgs(args); err == nil {
			t.Errorf("parseAskArgs(%q) accepted", args)
		}
	}
}

func TestAskReplyText(t *testing.T) {
	cases := map[string]string{
		`{"choices":[{"message":{"content":"hello"}}]}`: "hello",
		`{"choices":[{"delta":{"content":"he"}},{"delta":{"content":"llo"}}]}`: "hello",
		`{"choices":[{"delta":{}},{"message":{"content":"done"}}]}`:           "done",
		`not json`: "",
		`{}`:       "",
	}
	for chunk, want := range cases {
		if got := askReplyText([]byte(chunk)); got != want {
			t.Errorf("askReplyText(%s) = %q, want %q", chunk, got, want)
		}
	}
}
