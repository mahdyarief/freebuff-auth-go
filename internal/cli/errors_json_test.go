package cli

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestJSONErrorEnvelope(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{errors.New("no account matches: nobody"), "not_found"},
		{errors.New("unknown command: nope"), "usage"},
		{errors.New("network error: could not reach the balance endpoint"), "network"},
		{errors.New("account has a running session; pass --force"), "refused"},
		{errors.New("disk on fire"), "error"},
	}
	for _, c := range cases {
		var env struct {
			OK    bool `json:"ok"`
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(jsonErrorEnvelope(c.err), &env); err != nil {
			t.Fatalf("%v: not JSON: %v", c.err, err)
		}
		if env.OK || env.Error.Code != c.code || env.Error.Message != c.err.Error() {
			t.Fatalf("%v: got %+v, want code %q", c.err, env, c.code)
		}
	}
}

func TestJSONError_IsNotPrintedTwice(t *testing.T) {
	err := jsonError("no_active", "no active account")
	var emitted *emittedJSONError
	if !errors.As(err, &emitted) {
		t.Fatal("jsonError must mark its error as already emitted")
	}
	if ExitCodeFor(err) != ExitNotFound {
		t.Fatalf("exit code = %d", ExitCodeFor(err))
	}
}
