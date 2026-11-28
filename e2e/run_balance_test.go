package e2e

import (
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

// The run banner says how much the account has left before Freebuff takes the
// terminal, warns when it is under an hour even on a 1x model, and points at a
// better account from the cache. It never blocks the run.
func TestRun_BannerShowsBalanceAndSuggestsAnotherAccount(t *testing.T) {
	e := newEnv(t)
	srv := fakeapi.New()
	defer srv.Close()
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())

	e.addProfile("user-42", "rich")
	e.addProfile("user-0", "empty")
	srv.SetBalance("fake-token-user-42", 42)
	srv.SetBalance("fake-token-user-0", 0)

	e.mustRun("list") // warms the cache the suggestion reads

	out := e.mustRun("run", "-a", "rich")
	if !strings.Contains(out, "8:24 h left") || !strings.Contains(out, "42 Freebucks") {
		t.Fatalf("banner for rich has no balance:\n%s", out)
	}
	if strings.Contains(out, "less than an hour") {
		t.Fatalf("rich must not be warned:\n%s", out)
	}

	out = e.mustRun("run", "-a", "empty")
	if !strings.Contains(out, "0:00 h left") {
		t.Fatalf("banner for empty has no balance:\n%s", out)
	}
	if !strings.Contains(out, "less than an hour") {
		t.Fatalf("empty must be warned:\n%s", out)
	}
	if !strings.Contains(out, "freebuff-auth run -a rich") {
		t.Fatalf("banner should suggest the account with hours left:\n%s", out)
	}
	if len(e.reports()) != 2 {
		t.Fatalf("the warning must not stop Freebuff from starting, reports=%d", len(e.reports()))
	}

	out = e.mustRun("run", "--no-credits", "-a", "rich")
	if strings.Contains(out, "h left") {
		t.Fatalf("--no-credits must skip the balance:\n%s", out)
	}
}

// With the balance endpoint unreachable the banner just omits the balance.
func TestRun_BannerSurvivesNetworkFailure(t *testing.T) {
	e := newEnv(t) // API URL points at a closed port
	e.addProfile("user-42", "rich")

	out, err := e.run("run", "-a", "rich")
	if err != nil {
		t.Fatalf("run must not fail when the balance cannot be fetched: %v\n%s", err, out)
	}
	if strings.Contains(out, "h left") {
		t.Fatalf("no balance expected without the API:\n%s", out)
	}
	if len(e.reports()) != 1 {
		t.Fatalf("freebuff did not start: %d reports", len(e.reports()))
	}
}
