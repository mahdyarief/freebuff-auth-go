package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

type nativeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f nativeRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func nativeResp(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func nativeClient(fn nativeRoundTripFunc) *http.Client {
	return &http.Client{Transport: fn}
}

func TestNativeSession_ActiveValidatedFixedHostAndHeaders(t *testing.T) {
	exp := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	var calls int32
	client := nativeClient(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Scheme != "https" || r.URL.Host != "www.codebuff.com" || r.URL.Path != "/api/v1/freebuff/session" {
			t.Errorf("unexpected URL %s", r.URL.String())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("authorization = %q", got)
		}
		for _, h := range []string{"x-freebuff-instance-id", "x-freebuff-multi-session", "x-freebuff-model", "x-freebuff-takeover-instance-id", "x-freebuff-wallet-spend-limit"} {
			if r.Header.Get(h) != "" {
				t.Errorf("unexpected spoofed header %s=%q", h, r.Header.Get(h))
			}
		}
		return nativeResp(200, `{"status":"active","instanceId":"sess-1","model":"deepseek/flash","expiresAt":"`+exp.Format(time.RFC3339Nano)+`","remainingMs":1800000}`, nil), nil
	})
	info, err := nativeSession(context.Background(), client, "tok", "deepseek/flash")
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "sess-1" || info.Model != "deepseek/flash" || !info.ExpiresAt.Equal(exp) {
		t.Fatalf("unexpected info %+v", info)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	// Auto accepts any actual model and reports it.
	info2, err := nativeSession(context.Background(), client, "tok", gatewayAutoModel)
	if err != nil || info2.Model != "deepseek/flash" {
		t.Fatalf("auto should accept active model: %+v %v", info2, err)
	}
}

func TestNativeSession_RejectsNoSessionAndAdmissionErrors(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		headers    map[string]string
		wantStatus int
		wantCode   string
	}{
		{"404", 404, ``, nil, 503, "no_active_session"},
		{"none", 200, `{"status":"none"}`, nil, 503, "no_active_session"},
		{"ended", 200, `{"status":"ended","instanceId":"sess-1"}`, nil, 503, "no_active_session"},
		{"superseded", 200, `{"status":"superseded"}`, nil, 409, "session_superseded"},
		{"occupied", 409, `{"status":"session_limit_reached"}`, nil, 409, "session_limit_reached"},
		{"queue", 428, `{"error":"waiting_room_required"}`, map[string]string{"Retry-After": "7"}, 428, "waiting_room_required"},
		{"queued", 429, `{"error":"waiting_room_queued"}`, map[string]string{"Retry-After": "3"}, 429, "waiting_room_queued"},
		{"rate", 429, `{"status":"rate_limited"}`, map[string]string{"Retry-After": "9"}, 429, "rate_limited"},
		{"banned", 403, `{"status":"banned"}`, nil, 403, "banned"},
		{"model unavailable", 200, `{"status":"model_unavailable"}`, nil, 410, "model_unavailable"},
		{"server error no retry", 503, `{"error":"upstream"}`, nil, 503, "upstream_unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			client := nativeClient(func(r *http.Request) (*http.Response, error) {
				atomic.AddInt32(&calls, 1)
				if r.Method != http.MethodGet {
					t.Errorf("must not mutate session: method=%s", r.Method)
				}
				return nativeResp(tc.status, tc.body, tc.headers), nil
			})
			_, err := nativeSession(context.Background(), client, "tok", "")
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != tc.wantStatus || ae.Code != tc.wantCode {
				t.Fatalf("got %v, want status=%d code=%s", err, tc.wantStatus, tc.wantCode)
			}
			if (tc.status == 429 || tc.status == 428) && ae.RetryAfter == "" && tc.headers != nil {
				t.Fatalf("Retry-After not preserved: %+v", ae)
			}
			if calls != 1 {
				t.Fatalf("calls = %d, want 1", calls)
			}
		})
	}
}

func TestNativeSession_RejectsUncertainExpiredAndIncompatible(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	cases := []struct {
		name    string
		status  int
		body    string
		req     string
		wantSt  int
		wantErr string
	}{
		{"malformed json", 200, `{bad`, "", 503, "session_uncertain"},
		{"missing status", 200, `{"instanceId":"s","model":"m","expiresAt":"` + future + `"}`, "", 503, "session_uncertain"},
		{"missing id", 200, `{"status":"active","model":"m","expiresAt":"` + future + `"}`, "", 503, "session_uncertain"},
		{"id with space", 200, `{"status":"active","instanceId":"s 1","model":"m","expiresAt":"` + future + `"}`, "", 503, "session_uncertain"},
		{"missing model", 200, `{"status":"active","instanceId":"s","expiresAt":"` + future + `"}`, "", 503, "session_uncertain"},
		{"missing expiry", 200, `{"status":"active","instanceId":"s","model":"m"}`, "", 503, "session_uncertain"},
		{"bad expiry", 200, `{"status":"active","instanceId":"s","model":"m","expiresAt":"tomorrow"}`, "", 503, "session_uncertain"},
		{"past expiry", 200, `{"status":"active","instanceId":"s","model":"m","expiresAt":"` + past + `"}`, "", 503, "session_expired"},
		{"zero remaining", 200, `{"status":"active","instanceId":"s","model":"m","expiresAt":"` + future + `","remainingMs":0}`, "", 503, "session_expired"},
		{"mismatch model", 200, `{"status":"active","instanceId":"s","model":"m","expiresAt":"` + future + `"}`, "other", 400, "model_mismatch"},
		{"unknown status", 200, `{"status":"weird"}`, "", 503, "session_uncertain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := nativeClient(func(r *http.Request) (*http.Response, error) {
				return nativeResp(tc.status, tc.body, nil), nil
			})
			_, err := nativeSession(context.Background(), client, "tok", tc.req)
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != tc.wantSt || ae.Code != tc.wantErr {
				t.Fatalf("got %v, want status=%d code=%s", err, tc.wantSt, tc.wantErr)
			}
		})
	}
}

func TestNativeSession_RefusesRedirectAndHandlesCancellation(t *testing.T) {
	var calls int32
	client := nativeClient(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		return nativeResp(302, ``, map[string]string{"Location": "https://evil.invalid/x"}), nil
	})
	_, err := nativeSession(context.Background(), client, "tok", "")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "native_refused" {
		t.Fatalf("redirect must fail, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("redirect was followed: calls=%d", calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = nativeSession(ctx, client, "tok", "")
	if !errors.As(err, &ae) || ae.Code != "request_cancelled" {
		t.Fatalf("cancelled request got %v", err)
	}
}

func TestScheduler_RecordNativeSessionUpdatesExpiryAndModelWithoutLeakingID(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	exp := time.Now().Add(45 * time.Minute).UTC().Truncate(time.Second)
	var probeCalls int32
	rt := nativeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&probeCalls, 1)
		return nativeResp(200, `{"status":"active","instanceId":"server-secret-id","model":"deepseek/flash","expiresAt":"`+exp.Format(time.RFC3339Nano)+`","remainingMs":2700000}`, nil), nil
	})
	var ups int
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		info, err := nativeSession(ctx, nativeClient(rt), "tok", gatewayAutoModel)
		if err != nil {
			return err
		}
		if err := recordNativeSession(ctx, info); err != nil {
			return err
		}
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if ups != 1 || probeCalls != 1 {
		t.Fatalf("ups=%d probe=%d", ups, probeCalls)
	}
	claims, err := runs.NewStoreAt(home).List()
	if err != nil || len(claims) != 1 {
		t.Fatalf("claims=%+v err=%v", claims, err)
	}
	if claims[0].Model != "deepseek/flash" || claims[0].ExpiresAt != exp.Format(time.RFC3339Nano) {
		t.Fatalf("claim not updated with authoritative model/expiry: %+v", claims[0])
	}
	snap := s.Snapshot()
	aliases := snap["aliases"].(map[string]any)
	if len(aliases) != 1 {
		t.Fatalf("aliases=%+v", aliases)
	}
	for _, v := range aliases {
		acct := v.(map[string]any)
		if acct["model"] != "deepseek/flash" {
			t.Fatalf("monitor model not updated: %+v", acct)
		}
		if acct["session_remaining"] == "unknown" || acct["session_remaining"] == "expired" {
			t.Fatalf("monitor remaining not updated: %+v", acct)
		}
		if acct["unavailable_reason"] != nil {
			t.Fatalf("unexpected unavailable reason: %+v", acct)
		}
	}
	raw := snapshotJSON(t, snap)
	if strings.Contains(raw, "server-secret-id") {
		t.Fatalf("monitor leaked native session id: %s", raw)
	}
}

func TestScheduler_RecordNativeRejectsChangedSessionAndLeavesCLIClaim(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var phase int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		p := atomic.LoadInt32(&phase)
		exp := time.Now().Add(time.Duration(int(p)+1) * time.Hour).UTC().Truncate(time.Second)
		id := "server-1"
		if p >= 1 {
			id = "server-2"
		}
		if err := recordNativeSession(ctx, nativeSessionInfo{ID: id, Model: "m1", ExpiresAt: exp}); err != nil {
			return err
		}
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), accountContextKey{}, "k1")

	// A CLI claim owns the account. recordNativeInfo must fail without
	// overwriting the CLI claim.
	cliPID := os.Getpid()
	cli := runs.RunRecord{AccountKey: "k1", PID: cliPID, Owner: runs.OwnerCLI, SessionID: "cli-session"}
	if err := runs.NewStoreAt(home).Claim(cli); err != nil {
		t.Fatal(err)
	}
	recErr := s.recordNativeInfo(ctx, nativeSessionInfo{ID: "server-1", Model: "m1", ExpiresAt: time.Now().Add(2 * time.Hour).UTC()})
	var ae *APIError
	if !errors.As(recErr, &ae) || ae.Code != "session_unavailable" {
		t.Fatalf("expected session_unavailable while CLI claim exists, got %v", recErr)
	}
	claims, _ := runs.NewStoreAt(home).List()
	var cliSeen bool
	for _, c := range claims {
		if c.Owner == runs.OwnerCLI && c.SessionID == "cli-session" && c.PID == cliPID {
			cliSeen = true
		}
	}
	if !cliSeen {
		t.Fatalf("CLI claim was overwritten or removed: %+v", claims)
	}
	// Remove the CLI claim so the gateway claim is usable again.
	if err := runs.NewStoreAt(home).Release(cli); err != nil {
		t.Fatal(err)
	}
	ctx = context.WithValue(context.Background(), accountContextKey{}, "k1")

	// A different server session id on the same account must not be adopted.
	atomic.StoreInt32(&phase, 1)
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Code != "session_superseded" {
		t.Fatalf("expected session_superseded, got %v", err)
	}
	snap := snapshotJSON(t, s.Snapshot())
	if strings.Contains(snap, "server-1") || strings.Contains(snap, "server-2") {
		t.Fatalf("monitor leaked session id: %s", snap)
	}
}

func snapshotJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestNativeScheduler_PinsActiveAccountRejectsOtherModelsAndExternalEnv(t *testing.T) {
	home := schedSetupHome(t,
		schedTestAccount{key: "k1", name: "alpha", tok: "tok1"},
		schedTestAccount{key: "k2", name: "beta", tok: "tok2"},
	)
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", "https://upstream.example/v1")
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_KEY", "external-key")
	t.Setenv("FREEBUFF_GATEWAY_MODEL", "external-model")

	var used []string
	s := NewNativeScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		used = append(used, AccountFromContext(ctx))
		return emit([]byte(`{"id":"r1"}`))
	})
	if s.mode != modeCLI || !s.nativeOnly || s.nativeKey != "k1" {
		t.Fatalf("unexpected native scheduler: mode=%v native=%v key=%q", s.mode, s.nativeOnly, s.nativeKey)
	}
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	nowMS := time.Now().UnixMilli()
	catalog := fmt.Sprintf(`{"protocol":1,"issuedAt":%d,"refreshAt":%d,"rows":[{"key":"model-a","access":"open"}]}`, nowMS, nowMS+3600000)
	rt := &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		switch req.URL.Path {
		case "/api/v1/freebuff/models":
			return nativeChatTestJSONResponse(http.StatusOK, catalog)
		case "/api/v1/freebuff/session":
			return nativeChatTestJSONResponse(http.StatusNotFound, `{"error":"none"}`)
		}
		return nativeChatTestJSONResponse(http.StatusInternalServerError, `{}`)
	}}
	nativeChatTestUseClient(t, rt)

	err := s.Chat(context.Background(), schedBody("other-model"), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Code != "model_not_allowed" {
		t.Fatalf("expected model_not_allowed, got %v", err)
	}
	if len(used) != 0 {
		t.Fatalf("upstream called for disallowed model: %v", used)
	}

	if err := s.Chat(context.Background(), schedBody(gatewayAutoModel), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(used) != 1 || used[0] != "k1" {
		t.Fatalf("native scheduler did not pin active account: %v", used)
	}

	// Switching the active account must fail closed rather than move the
	// native session to another account.
	mgr := &registry.Manager{Root: home, OriginalDir: home}
	st, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	st.Active = "k2"
	if err := registry.WriteState(home+"/accounts.json", &st); err != nil {
		t.Fatal(err)
	}
	err = s.Chat(context.Background(), schedBody(gatewayAutoModel), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "native_account_changed" {
		t.Fatalf("expected native_account_changed, got %v", err)
	}
	if len(used) != 1 {
		t.Fatalf("native scheduler switched accounts: %v", used)
	}
}

// PinNativeAccount lets a one-shot CLI scheduler use a non-active account
// (ask -a / ask auto), while a vanished account still fails closed.
func TestNativeScheduler_PinnedNonActiveAccount(t *testing.T) {
	home := schedSetupHome(t,
		schedTestAccount{key: "k1", name: "alpha", tok: "tok1"},
		schedTestAccount{key: "k2", name: "beta", tok: "tok2"},
	)
	var used []string
	s := NewNativeScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		used = append(used, AccountFromContext(ctx))
		return emit([]byte(`{"id":"r1"}`))
	})
	s.PinNativeAccount("k2")
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	nowMS := time.Now().UnixMilli()
	catalog := fmt.Sprintf(`{"protocol":1,"issuedAt":%d,"refreshAt":%d,"rows":[{"key":"model-a","access":"open"}]}`, nowMS, nowMS+3600000)
	rt := &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		switch req.URL.Path {
		case "/api/v1/freebuff/models":
			return nativeChatTestJSONResponse(http.StatusOK, catalog)
		case "/api/v1/freebuff/session":
			return nativeChatTestJSONResponse(http.StatusNotFound, `{"error":"none"}`)
		}
		return nativeChatTestJSONResponse(http.StatusInternalServerError, `{}`)
	}}
	nativeChatTestUseClient(t, rt)

	if err := s.Chat(context.Background(), schedBody(gatewayAutoModel), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(used) != 1 || used[0] != "k2" {
		t.Fatalf("pinned scheduler used %v, want k2", used)
	}

	// A pinned account that disappears must not silently fall back to k1.
	mgr := &registry.Manager{Root: home, OriginalDir: home}
	st, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	st.Accounts = st.Accounts[:1]
	if err := registry.WriteState(home+"/accounts.json", &st); err != nil {
		t.Fatal(err)
	}
	err = s.Chat(context.Background(), schedBody(gatewayAutoModel), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "no_active_account" {
		t.Fatalf("expected no_active_account for vanished pin, got %v", err)
	}
}
