package cli

import (
	"errors"
	"testing"
)

func TestExitCodeFor(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, ExitOK},
		{errors.New("usage: freebuff-auth switch <query>"), ExitUsage},
		{errors.New("unknown command: bogus"), ExitUsage},
		{errors.New("alias collides with another account identifier"), ExitConflict},
		{errors.New("network error: could not reach the balance endpoint"), ExitNetwork},
		{errors.New("refusing to remove without --yes"), ExitRefused},
		{errors.New("no accounts registered"), ExitNotFound},
		{errors.New("no active account"), ExitNotFound},
		{errors.New("chat \"x\" not found"), ExitNotFound},
		{errors.New("something else went wrong"), ExitError},
	}
	for _, tc := range cases {
		if got := ExitCodeFor(tc.err); got != tc.want {
			t.Fatalf("ExitCodeFor(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestExitCodeFor_SandboxIsHandledBySandboxPackage(t *testing.T) {
	// sandbox.Guard exits with 70 before Run returns; make sure a normal error
	// never maps onto that code by accident.
	if ExitCodeFor(errors.New("boom")) == 70 {
		t.Fatal("exit 70 is reserved for sandbox violations")
	}
}
