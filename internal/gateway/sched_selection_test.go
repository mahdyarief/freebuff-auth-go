package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// nativeSelectionFixture wires a native scheduler to a fake native transport
// whose session state is controlled by the test.
type nativeSelectionFixture struct {
	s        *Scheduler
	rt       *nativeChatTestRT
	session  atomic.Value // string: "" means no active session, else active model
	fetches  atomic.Int32
	upstream atomic.Int32
	bodies   chan []byte
}

func newNativeSelectionFixture(t *testing.T, models ...string) *nativeSelectionFixture {
	t.Helper()
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok1"})
	f := &nativeSelectionFixture{bodies: make(chan []byte, 4)}
	f.session.Store("")
	rows := "[" + strings.Join(models, ",") + "]"
	nowMS := time.Now().UnixMilli()
	catalog := fmt.Sprintf(`{"protocol":1,"issuedAt":%d,"refreshAt":%d,"rows":%s}`, nowMS, nowMS+3600000, rows)

	f.rt = &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		switch req.URL.Path {
		case "/api/v1/freebuff/models":
			return nativeChatTestJSONResponse(http.StatusOK, catalog)
		case "/api/v1/freebuff/session":
			model, _ := f.session.Load().(string)
			if model == "" {
				return nativeChatTestJSONResponse(http.StatusNotFound, `{"error":"none"}`)
			}
			return nativeChatTestSessionResponse(req, "sess-1", model, time.Now().Add(30*time.Minute))
		case "/api/v1/chat/completions":
			f.upstream.Add(1)
			select {
			case f.bodies <- body:
			default:
			}
			return nativeChatTestJSONResponse(http.StatusOK, `{"id":"ok","object":"chat.completion","choices":[]}`)
		}
		return nativeChatTestJSONResponse(http.StatusInternalServerError, `{}`)
	}}
	nativeChatTestUseClient(t, f.rt)

	provider, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	f.s = NewNativeScheduler(home, provider)
	f.s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		f.fetches.Add(1)
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	return f
}

func (f *nativeSelectionFixture) pendingModel() string {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.pendingModel
}

func (f *nativeSelectionFixture) snapshotPending(t *testing.T) any {
	t.Helper()
	snap := f.s.Snapshot()
	raw := snapshotJSON(t, snap)
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		t.Fatal(err)
	}
	return obj["pending_model"]
}

func (f *nativeSelectionFixture) chat(model string) error {
	return f.s.Chat(context.Background(), schedBody(model), func([]byte) error { return nil })
}

func TestNativeSelection_ExplicitNoSessionHoldsPendingWithoutClaim(t *testing.T) {
	f := newNativeSelectionFixture(t, `{"key":"model-a","access":"open"},{"key":"model-b","access":"open"}`)

	err := f.chat("model-a")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 409 || ae.Code != "session_start_required" {
		t.Fatalf("expected 409 session_start_required, got %v", err)
	}
	if got := f.pendingModel(); got != "model-a" {
		t.Fatalf("pendingModel = %q", got)
	}
	if got := f.snapshotPending(t); got != "model-a" {
		t.Fatalf("snapshot pending_model = %v", got)
	}
	if n := f.fetches.Load(); n != 0 {
		t.Fatalf("credits fetched %d times on pending hold", n)
	}
	if n := f.upstream.Load(); n != 0 {
		t.Fatalf("upstream called %d times on pending hold", n)
	}
	claims, err := f.s.store().List()
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 0 {
		t.Fatalf("claims created on pending hold: %+v", claims)
	}
}

func TestNativeSelection_UnlistedOrMismatchedRejected(t *testing.T) {
	f := newNativeSelectionFixture(t, `{"key":"model-a","access":"open"}`)

	err := f.chat("other-model")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Code != "model_not_allowed" {
		t.Fatalf("expected model_not_allowed, got %v", err)
	}
	if f.pendingModel() != "" {
		t.Fatalf("pending set for unlisted model")
	}

	f.session.Store("model-a")
	err = f.chat("model-b")
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Code != "model_mismatch" {
		t.Fatalf("expected model_mismatch, got %v", err)
	}
	if n := f.fetches.Load(); n != 0 {
		t.Fatalf("credits fetched %d times on mismatch", n)
	}
	if n := f.upstream.Load(); n != 0 {
		t.Fatalf("upstream called %d times on mismatch", n)
	}
}

func TestNativeSelection_PendingGatesAutoAndClearsOnMatchingSession(t *testing.T) {
	f := newNativeSelectionFixture(t, `{"key":"model-a","access":"open"},{"key":"model-b","access":"open"}`)

	err := f.chat("model-a")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "session_start_required" {
		t.Fatalf("expected session_start_required, got %v", err)
	}

	// A held pending model with a different active session is refused.
	f.session.Store("model-b")
	err = f.chat(gatewayAutoModel)
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Code != "model_mismatch" {
		t.Fatalf("expected model_mismatch, got %v", err)
	}
	if f.pendingModel() != "model-a" {
		t.Fatalf("pending cleared on mismatch")
	}
	if n := f.upstream.Load(); n != 0 {
		t.Fatalf("upstream called %d times before match", n)
	}

	// With no session, auto still asks the caller to start one.
	f.session.Store("")
	err = f.chat(gatewayAutoModel)
	if !errors.As(err, &ae) || ae.Status != 409 || ae.Code != "session_start_required" {
		t.Fatalf("expected session_start_required, got %v", err)
	}

	// A matching session lets auto through and clears the pending choice.
	f.session.Store("model-a")
	if err := f.chat(gatewayAutoModel); err != nil {
		t.Fatalf("matching auto error = %v", err)
	}
	if f.pendingModel() != "" {
		t.Fatalf("pending not cleared after match: %q", f.pendingModel())
	}
	if n := f.upstream.Load(); n != 1 {
		t.Fatalf("upstream called %d times after match", n)
	}
	if n := f.fetches.Load(); n != 1 {
		t.Fatalf("credits fetched %d times after match", n)
	}
}

func TestNativeSelection_ExplicitMatchingPostsAndClearsPending(t *testing.T) {
	f := newNativeSelectionFixture(t, `{"key":"model-a","access":"open"},{"key":"model-b","access":"open"}`)

	if err := f.chat("model-a"); err == nil || f.pendingModel() != "model-a" {
		t.Fatalf("pending hold failed: %v", err)
	}

	f.session.Store("model-b")
	// An explicit matching choice clears pending even when it differs from it.
	if err := f.chat("model-b"); err != nil {
		t.Fatalf("explicit matching model error = %v", err)
	}
	if f.pendingModel() != "" {
		t.Fatalf("pending not cleared on explicit match: %q", f.pendingModel())
	}
	if n := f.upstream.Load(); n != 1 {
		t.Fatalf("upstream called %d times, want 1 POST", n)
	}
	reqs := f.rt.reqs()
	posts := 0
	for _, r := range reqs {
		if r.method == http.MethodPost {
			posts++
			if string(r.body) == "" || !json.Valid(r.body) {
				t.Fatalf("invalid POST body: %s", r.body)
			}
		}
	}
	if posts != 1 {
		t.Fatalf("POST count = %d, want 1", posts)
	}
}
