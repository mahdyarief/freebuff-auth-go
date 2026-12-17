package cli

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/history"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func TestChatGuardConcurrent(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	mgr, err := registry.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	state, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Accounts) == 0 {
		t.Fatal("no account")
	}
	acc := &state.Accounts[0]

	pids := []int{os.Getpid(), os.Getppid()}
	errs := make([]error, len(pids))
	var wg sync.WaitGroup
	for i := range pids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store := runs.NewStore()
			_, _, err := chatGuard(mgr, store, acc, []string{"--continue", "chat-1"}, "refuse", pids[i], root, history.Layout{Home: root})
			errs[i] = err
		}(i)
	}
	wg.Wait()

	okCount := 0
	refused := 0
	for _, e := range errs {
		if e == nil {
			okCount++
		} else if !strings.Contains(e.Error(), "already in use") {
			t.Fatalf("unexpected error: %v", e)
		} else {
			refused++
		}
	}
	if okCount != 1 || refused != 1 {
		t.Fatalf("want exactly one success and one refusal, got %d success and %d refused (%v)", okCount, refused, errs)
	}
}
