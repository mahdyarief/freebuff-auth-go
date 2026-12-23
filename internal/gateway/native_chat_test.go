package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

var nativeUUIDv4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type nativeChatTestRT struct {
	mu       sync.Mutex
	requests []nativeChatTestReq
	handler  func(req *http.Request, body []byte) *http.Response
	runs     []string
}

// runIDs returns the fake run ids handed out, in order.
func (rt *nativeChatTestRT) runIDs() []string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]string, len(rt.runs))
	copy(out, rt.runs)
	return out
}

type nativeChatTestReq struct {
	method string
	url    string
	header http.Header
	body   []byte
}

func (rt *nativeChatTestRT) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	// Run lifecycle calls are intercepted before they are counted or handed
	// to the per-test handler: they always get a fake server-assigned run id.
	if req.URL.Path == nativeRunPath {
		rt.mu.Lock()
		rt.runs = append(rt.runs, fmt.Sprintf("run-%d", len(rt.runs)+1))
		id := rt.runs[len(rt.runs)-1]
		rt.mu.Unlock()
		resp := nativeChatTestJSONResponse(http.StatusOK, `{"runId":"`+id+`"}`)
		resp.Request = req
		return resp, nil
	}
	rt.mu.Lock()
	rt.requests = append(rt.requests, nativeChatTestReq{
		method: req.Method,
		url:    req.URL.String(),
		header: req.Header.Clone(),
		body:   append([]byte(nil), body...),
	})
	rt.mu.Unlock()
	if req.URL.Scheme != "https" || req.URL.Host != "www.codebuff.com" {
		return nil, errors.New("unexpected native host")
	}
	resp := rt.handler(req, body)
	if resp == nil {
		return nil, errors.New("fake handler returned nil response")
	}
	resp.Request = req
	if resp.Header == nil {
		resp.Header = make(http.Header)
	}
	return resp, nil
}

func (rt *nativeChatTestRT) count() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.requests)
}

func (rt *nativeChatTestRT) reqs() []nativeChatTestReq {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]nativeChatTestReq, len(rt.requests))
	copy(out, rt.requests)
	return out
}

func nativeChatTestUseClient(t *testing.T, rt http.RoundTripper) {
	// Pair the fake upstream with an isolated process table on every OS.
	originalScan := directProcScanner
	directProcScanner = func() (directSnapshot, error) { return directSnapshot{}, nil }
	t.Cleanup(func() { directProcScanner = originalScan })
	t.Helper()
	prev := nativeHTTPClientFactory
	nativeHTTPClientFactory = func() (*http.Client, error) {
		return &http.Client{Transport: rt}, nil
	}
	t.Cleanup(func() { nativeHTTPClientFactory = prev })
}

func nativeChatTestAccount(t *testing.T, token string) (home, key string) {
	t.Helper()
	home = t.TempDir()
	profileDir := filepath.Join(home, "profiles", "acct")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	nativeChatTestWriteToken(t, profileDir, token)
	state := registry.State{
		Version: 1,
		Accounts: []registry.Account{{
			Key:       "acct-key",
			UserID:    "user-1",
			Email:     "acct@example.test",
			ConfigDir: profileDir,
		}},
		Active: "acct-key",
	}
	if err := registry.WriteState(filepath.Join(home, "accounts.json"), &state); err != nil {
		t.Fatal(err)
	}
	return home, "acct-key"
}

func nativeChatTestWriteToken(t *testing.T, profileDir, token string) {
	t.Helper()
	creds := `{"default":{"authToken":"` + token + `","tokenStore":"file"}}`
	if err := os.WriteFile(filepath.Join(profileDir, "credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
}

func nativeChatTestCtx(home, key string, rec nativeSessionRecorder) context.Context {
	_ = home
	ctx := context.WithValue(context.Background(), accountContextKey{}, key)
	if rec != nil {
		ctx = context.WithValue(ctx, nativeRecorderKey{}, rec)
	}
	return ctx
}

// nativeChatTestSessionResponse answers with the instance the request bound, so
// the fixture behaves like the real instance-bound session row.
func nativeChatTestSessionResponse(req *http.Request, id, model string, expires time.Time) *http.Response {
	if inst := req.Header.Get("x-freebuff-instance-id"); inst != "" {
		id = inst
	}
	body, _ := json.Marshal(map[string]any{
		"status":      "active",
		"instanceId":  id,
		"model":       model,
		"expiresAt":   expires.UTC().Format(time.RFC3339Nano),
		"remainingMs": int64(time.Until(expires).Milliseconds()),
	})
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(body))),
	}
}

func nativeChatTestJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func nativeChatTestSSEResponse(events ...string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(strings.Join(events, ""))),
	}
}

func nativeChatTestAPIError(t *testing.T, err error) *APIError {
	t.Helper()
	var ae *APIError
	if !errors.As(err, &ae) || ae == nil {
		t.Fatalf("expected *APIError, got %T (%v)", err, err)
	}
	return ae
}

func TestNativeProviderModelsAndSandbox(t *testing.T) {
	prevFactory := nativeHTTPClientFactory
	t.Cleanup(func() { nativeHTTPClientFactory = prevFactory })

	if sandbox.Enabled() {
		if _, _, err := NewNativeProvider(t.TempDir()); err == nil || !strings.Contains(err.Error(), "sandbox") {
			t.Fatalf("sandboxed NewNativeProvider error = %v, want sandbox refusal", err)
		}
	}

	rt := &nativeChatTestRT{handler: func(*http.Request, []byte) *http.Response {
		return nativeChatTestJSONResponse(http.StatusOK, `{}`)
	}}
	nativeChatTestUseClient(t, rt)
	chat, models, err := NewNativeProvider(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if chat == nil {
		t.Fatal("chat func is nil")
	}
	if len(models) != 1 || models[0] != providerAutoModel {
		t.Fatalf("models = %v, want only %q", models, providerAutoModel)
	}
	if rt.count() != 0 {
		t.Fatalf("provider construction made %d network requests", rt.count())
	}

	// Outside the sandbox the default client is constructible without dialing.
	t.Setenv("FREEBUFF_AUTH_SANDBOX", "")
	nativeHTTPClientFactory = func() (*http.Client, error) {
		if sandbox.Enabled() {
			return nil, errors.New("sandbox")
		}
		return newNativeHTTPClient(), nil
	}
	chat, models, err = NewNativeProvider(t.TempDir())
	if err != nil || chat == nil || len(models) != 1 || models[0] != providerAutoModel {
		t.Fatalf("non-sandbox NewNativeProvider: chat=%v models=%v err=%v", chat, models, err)
	}
}

func TestNativeProviderRequestMetadataAndTokenPerRequest(t *testing.T) {
	home, key := nativeChatTestAccount(t, "token-one")
	lockedModel := "fixture-bare"
	expires := time.Now().Add(30 * time.Minute)
	var recorded int
	var recordCalledBeforeChat bool
	var currentToken = "token-one"

	var rt *nativeChatTestRT
	rt = &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		if got := req.Header.Get("Authorization"); got != "Bearer "+currentToken {
			t.Errorf("%s auth = %q, want token %q", req.URL.Path, got, currentToken)
		}
		for _, h := range []string{
			"x-freebuff-model", "x-freebuff-wallet-spend-limit",
			"x-freebuff-device-key-id", "x-freebuff-device-signature",
			"x-freebuff-device-timestamp", "x-freebuff-acting-user-id",
			"x-freebuff-reuse-instance-id", "x-freebuff-takeover-instance-id",
			"x-freebuff-purchase-continuity", "cookie",
		} {
			if got := req.Header.Get(h); got != "" {
				t.Errorf("%s sent unexpected header %s=%q", req.URL.Path, h, got)
			}
		}
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/api/v1/freebuff/session":
			return nativeChatTestSessionResponse(req, "sess-1", lockedModel, expires)
		case req.Method == http.MethodPost && req.URL.Path == "/api/v1/chat/completions":
			recordCalledBeforeChat = recorded == 1
			var obj map[string]any
			if err := json.Unmarshal(body, &obj); err != nil {
				t.Fatalf("chat body invalid: %v (%s)", err, body)
			}
			if obj["model"] != lockedModel {
				t.Errorf("upstream model = %v, want locked %q", obj["model"], lockedModel)
			}
			meta, _ := obj["codebuff_metadata"].(map[string]any)
			if len(meta) != 6 || meta["freebuff_instance_id"] != req.Header.Get("x-freebuff-instance-id") || meta["cost_mode"] != "free" ||
				meta["freebuff_multi_session"] != "1" || meta["surface"] != "cli" {
				t.Errorf("metadata = %#v, want real session id, run id, client id, free cost mode, multi-session and cli surface", meta)
			}
			runIDs := rt.runIDs()
			if len(runIDs) == 0 || meta["run_id"] != runIDs[len(runIDs)-1] {
				t.Errorf("metadata run_id = %v, want server-issued %v", meta["run_id"], runIDs)
			}
			if clientID, _ := meta["client_id"].(string); !nativeUUIDv4Pattern.MatchString(clientID) {
				t.Errorf("metadata client_id = %q, want a UUID v4", meta["client_id"])
			}
			if opts, _ := obj["stream_options"].(map[string]any); opts["include_usage"] != true {
				t.Errorf("stream_options not preserved: %#v", obj["stream_options"])
			}
			if tools, ok := obj["tools"].([]any); !ok || len(tools) != 0 {
				t.Errorf("empty tools not preserved: %#v", obj["tools"])
			}
			return nativeChatTestJSONResponse(http.StatusOK,
				`{"id":"chatcmpl-1","object":"chat.completion","model":"`+lockedModel+`","choices":[{"index":0,"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
		default:
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
			return nil
		}
	}}
	nativeChatTestUseClient(t, rt)
	chat, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}

	body := `{"model":"freebuff-auto","stream":false,"stream_options":{"include_usage":true},"tools":[],"messages":[{"role":"user","content":"hello"}]}`
	rec := nativeSessionRecorder(func(ctx context.Context, info nativeSessionInfo) error {
		recorded++
		if !strings.HasPrefix(info.ID, "cli:") || info.Model != lockedModel || !info.ExpiresAt.Equal(expires.UTC()) {
			t.Errorf("recorded session = %+v", info)
		}
		return nil
	})
	var chunks []string
	err = chat(nativeChatTestCtx(home, key, rec), []byte(body), func(b []byte) error {
		chunks = append(chunks, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !recordCalledBeforeChat {
		t.Fatal("recordNativeSession was not called before chat")
	}
	if recorded != 1 {
		t.Fatalf("recorded = %d, want 1", recorded)
	}
	if len(chunks) != 1 {
		t.Fatalf("chunks = %v, want 1", chunks)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(chunks[0]), &got); err != nil {
		t.Fatal(err)
	}
	if got["model"] != providerAutoModel {
		t.Fatalf("response model = %v, want public alias", got["model"])
	}
	usage, _ := got["usage"].(map[string]any)
	if usage["total_tokens"] != float64(3) {
		t.Fatalf("usage = %#v", got["usage"])
	}

	// A new request resolves the account token from disk again.
	currentToken = "token-two"
	nativeChatTestWriteToken(t, filepath.Join(home, "profiles", "acct"), "token-two")
	chunks = nil
	if err := chat(nativeChatTestCtx(home, key, rec), []byte(body), func(b []byte) error {
		chunks = append(chunks, string(b))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(rt.reqs()) != 4 {
		t.Fatalf("requests = %d, want 4 (GET+POST twice)", len(rt.reqs()))
	}
	for _, r := range rt.reqs() {
		if strings.Contains(r.url, "example.test") || strings.HasPrefix(r.url, "http://") {
			t.Fatalf("unexpected URL %s", r.url)
		}
	}
}

func TestNativeProviderStreamingUsageOnlyFinalChunk(t *testing.T) {
	home, key := nativeChatTestAccount(t, "tok-stream")
	lockedModel := "fixture-bare"
	expires := time.Now().Add(30 * time.Minute)
	var gotBody map[string]any
	rt := &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		if req.Method == http.MethodGet {
			return nativeChatTestSessionResponse(req, "sess-stream", lockedModel, expires)
		}
		if req.URL.Path != "/api/v1/chat/completions" {
			t.Fatalf("unexpected path %s", req.URL.Path)
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Fatal(err)
		}
		return nativeChatTestSSEResponse(
			"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\""+lockedModel+"\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n",
			"data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"model\":\""+lockedModel+"\",\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\n",
			"data: [DONE]\n\n",
		)
	}}
	nativeChatTestUseClient(t, rt)
	chat, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	reqBody := `{"model":"freebuff-auto","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`
	var chunks []string
	if err := chat(nativeChatTestCtx(home, key, nil), []byte(reqBody), func(b []byte) error {
		chunks = append(chunks, string(b))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if opts, _ := gotBody["stream_options"].(map[string]any); opts["include_usage"] != true {
		t.Fatalf("stream_options not passed through: %#v", gotBody["stream_options"])
	}
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d (%v), want 2", len(chunks), chunks)
	}
	var first, second map[string]any
	if err := json.Unmarshal([]byte(chunks[0]), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(chunks[1]), &second); err != nil {
		t.Fatal(err)
	}
	if first["model"] != providerAutoModel || second["model"] != providerAutoModel {
		t.Fatalf("models = %v / %v, want public alias", first["model"], second["model"])
	}
	if choices, ok := second["choices"].([]any); !ok || len(choices) != 0 {
		t.Fatalf("usage-only final choices = %#v", second["choices"])
	}
	usage, _ := second["usage"].(map[string]any)
	if usage["prompt_tokens"] != float64(3) || usage["completion_tokens"] != float64(4) || usage["total_tokens"] != float64(7) {
		t.Fatalf("usage = %#v, want exact upstream values", second["usage"])
	}

	// Truncated SSE without [DONE] fails closed as a bad response.
	rt.handler = func(req *http.Request, body []byte) *http.Response {
		if req.Method == http.MethodGet {
			return nativeChatTestSessionResponse(req, "sess-stream", lockedModel, expires)
		}
		return nativeChatTestSSEResponse(
			"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n",
		)
	}
	var truncated []string
	err = chat(nativeChatTestCtx(home, key, nil), []byte(reqBody), func(b []byte) error {
		truncated = append(truncated, string(b))
		return nil
	})
	ae := nativeChatTestAPIError(t, err)
	if ae.Code != "upstream_bad_response" {
		t.Fatalf("truncated stream code = %q", ae.Code)
	}
	if len(truncated) != 1 {
		t.Fatalf("truncated chunks = %d, want 1", len(truncated))
	}
}

func TestNativeProviderValidationAndFailClosed(t *testing.T) {
	home, key := nativeChatTestAccount(t, "tok-validate")
	lockedModel := "fixture-bare"
	expires := time.Now().Add(30 * time.Minute)
	var rt *nativeChatTestRT
	newRT := func() *nativeChatTestRT {
		return &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
			if req.Method == http.MethodGet && req.URL.Path == "/api/v1/freebuff/session" {
				return nativeChatTestSessionResponse(req, "sess-v", lockedModel, expires)
			}
			return nativeChatTestJSONResponse(http.StatusOK, `{"id":"ok","object":"chat.completion","choices":[]}`)
		}}
	}
	rt = newRT()
	nativeChatTestUseClient(t, rt)
	chat, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}

	// An invalid model name is rejected before any network use.
	err = chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"bad model","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Status != http.StatusBadRequest || ae.Code != "invalid_request" {
		t.Fatalf("invalid model error = %+v", ae)
	}

	// No account context, unknown account, and missing token all fail closed.
	if err := chat(context.Background(), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil }); nativeChatTestAPIError(t, err).Code != "unauthorized" {
		t.Fatalf("no account error = %v", err)
	}
	if err := chat(nativeChatTestCtx(home, "missing", nil), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil }); nativeChatTestAPIError(t, err).Code != "unauthorized" {
		t.Fatalf("unknown account error = %v", err)
	}
	if rt.count() != 0 {
		t.Fatalf("validation made %d network requests", rt.count())
	}

	// Removing the token fails before the session probe.
	profileDir := filepath.Join(home, "profiles", "acct")
	credsPath := filepath.Join(profileDir, "credentials.json")
	if err := os.Remove(credsPath); err != nil {
		t.Fatal(err)
	}
	if err := chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil }); nativeChatTestAPIError(t, err).Code != "unauthorized" {
		t.Fatalf("missing token error = %v", err)
	}
	if rt.count() != 0 {
		t.Fatalf("missing token made %d network requests", rt.count())
	}
	nativeChatTestWriteToken(t, profileDir, "tok-validate")

	// Session probe 404 fails closed with no chat request.
	rt.handler = func(req *http.Request, body []byte) *http.Response {
		return nativeChatTestJSONResponse(http.StatusNotFound, `{"error":"none"}`)
	}
	err = chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Code != "no_active_session" {
		t.Fatalf("no active session error = %+v", ae)
	}
	if rt.count() != 1 {
		t.Fatalf("no active session requests = %d, want 1 GET", rt.count())
	}

	// A recorder failure prevents the chat call.
	rt = newRT()
	nativeChatTestUseClient(t, rt)
	chat, _, err = NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	rec := nativeSessionRecorder(func(context.Context, nativeSessionInfo) error {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "claim_unavailable"}
	})
	err = chat(nativeChatTestCtx(home, key, rec), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Code != "claim_unavailable" {
		t.Fatalf("recorder failure error = %+v", ae)
	}
	if rt.count() != 1 {
		t.Fatalf("recorder failure requests = %d, want only session GET", rt.count())
	}

	// An expired session response fails before chat.
	rt.handler = func(req *http.Request, body []byte) *http.Response {
		return nativeChatTestSessionResponse(req, "sess-old", lockedModel, time.Now().Add(-time.Minute))
	}
	err = chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Code != "session_expired" {
		t.Fatalf("expired session error = %+v", ae)
	}
	if rt.count() != 2 {
		t.Fatalf("expired session requests = %d, want 2 total", rt.count())
	}

	// Malformed JSON body is rejected before network use.
	rt = newRT()
	nativeChatTestUseClient(t, rt)
	chat, _, err = NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"freebuff-auto",`), func([]byte) error { return nil }); nativeChatTestAPIError(t, err).Code != "invalid_request" {
		t.Fatalf("invalid json error = %v", err)
	}
	if rt.count() != 0 {
		t.Fatalf("invalid json made %d network requests", rt.count())
	}

	// An explicit model is accepted only when it exactly matches the active
	// session's actual model, and never switches.
	rt = newRT()
	nativeChatTestUseClient(t, rt)
	chat, _, err = NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	err = chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"`+lockedModel+`","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil })
	if err != nil {
		t.Fatalf("explicit matching model error = %v", err)
	}
	reqs := rt.reqs()
	if len(reqs) != 2 || reqs[0].method != http.MethodGet || reqs[1].method != http.MethodPost {
		t.Fatalf("explicit matching model requests = %+v", reqs)
	}
	if !strings.Contains(string(reqs[1].body), `"model":"`+lockedModel+`"`) {
		t.Fatalf("explicit model payload = %s", reqs[1].body)
	}

	rt = newRT()
	nativeChatTestUseClient(t, rt)
	chat, _, err = NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	err = chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"other/model","messages":[{"role":"user","content":"hi"}]}`), func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Status != http.StatusBadRequest || ae.Code != "model_mismatch" {
		t.Fatalf("explicit mismatched model error = %+v", ae)
	}
	if n := rt.count(); n != 1 {
		t.Fatalf("explicit mismatch requests = %d, want only session GET", n)
	}
}

func TestNativeProviderNoRedirectsAndSanitizedErrors(t *testing.T) {
	home, key := nativeChatTestAccount(t, "tok-err")
	lockedModel := "fixture-bare"
	expires := time.Now().Add(30 * time.Minute)
	const canary = "secret-upstream-canary-42"
	var chatResp *http.Response
	rt := &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		if req.Method == http.MethodGet {
			return nativeChatTestSessionResponse(req, "sess-err", lockedModel, expires)
		}
		return chatResp
	}}
	nativeChatTestUseClient(t, rt)
	chat, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	reqBody := []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`)

	// Redirect is never followed.
	chatResp = &http.Response{
		StatusCode: http.StatusFound,
		Header:     http.Header{"Location": []string{"https://evil.example/steal"}},
		Body:       io.NopCloser(strings.NewReader("")),
	}
	err = chat(nativeChatTestCtx(home, key, nil), reqBody, func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Code != "upstream_unavailable" {
		t.Fatalf("redirect error = %+v", ae)
	}
	if rt.count() != 2 {
		t.Fatalf("requests after redirect = %d, want 2 (no follow)", rt.count())
	}
	for _, r := range rt.reqs() {
		if strings.Contains(r.url, "evil.example") {
			t.Fatalf("redirect was followed: %s", r.url)
		}
	}

	// 429 preserves only a valid Retry-After and never leaks the body.
	chatResp = &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header: http.Header{
			"Content-Type": []string{"application/json"},
			"Retry-After":  []string{"7"},
		},
		Body: io.NopCloser(strings.NewReader(`{"error":"rate_limited","message":"` + canary + `"}`)),
	}
	err = chat(nativeChatTestCtx(home, key, nil), reqBody, func([]byte) error { return nil })
	ae := nativeChatTestAPIError(t, err)
	if ae.Status != http.StatusTooManyRequests || ae.Code != "rate_limited" || ae.RetryAfter != "7" {
		t.Fatalf("429 error = %+v", ae)
	}
	if strings.Contains(ae.Error(), canary) {
		t.Fatalf("429 error leaked body: %v", ae)
	}

	chatResp = &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"not-a-delay"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":"rate_limited"}`)),
	}
	err = chat(nativeChatTestCtx(home, key, nil), reqBody, func([]byte) error { return nil })
	if ae := nativeChatTestAPIError(t, err); ae.Code != "rate_limited" || ae.RetryAfter != "" {
		t.Fatalf("invalid Retry-After error = %+v", ae)
	}

	// Gate failures map to a stable code without echoing upstream text.
	chatResp = &http.Response{
		StatusCode: http.StatusForbidden,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":"free_mode_cli_required","message":"` + canary + `"}`)),
	}
	err = chat(nativeChatTestCtx(home, key, nil), reqBody, func([]byte) error { return nil })
	ae = nativeChatTestAPIError(t, err)
	if ae.Status != http.StatusForbidden || ae.Code != "free_mode_cli_required" {
		t.Fatalf("403 error = %+v", ae)
	}
	if strings.Contains(ae.Error(), canary) {
		t.Fatalf("403 error leaked body: %v", ae)
	}

	// 503 never invents Retry-After.
	chatResp = &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     http.Header{"Retry-After": []string{"30"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":"session_expired","message":"` + canary + `"}`)),
	}
	err = chat(nativeChatTestCtx(home, key, nil), reqBody, func([]byte) error { return nil })
	ae = nativeChatTestAPIError(t, err)
	if ae.Code != "session_expired" || ae.RetryAfter != "" {
		t.Fatalf("503 error = %+v", ae)
	}
}

func TestNativeProviderSessionExpiryDuringStream(t *testing.T) {
	home, key := nativeChatTestAccount(t, "tok-expiry")
	lockedModel := "fixture-bare"
	now := time.Now()
	expires := now.Add(10 * time.Minute)
	prevNow := nativeChatNow
	nativeChatNow = func() time.Time { return now }
	t.Cleanup(func() { nativeChatNow = prevNow })

	rt := &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		if req.Method == http.MethodGet {
			return nativeChatTestSessionResponse(req, "sess-exp", lockedModel, expires)
		}
		return nativeChatTestSSEResponse(
			"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"}}]}\n\n",
			"data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"two\"}}]}\n\n",
			"data: [DONE]\n\n",
		)
	}}
	nativeChatTestUseClient(t, rt)
	chat, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	var chunks []string
	err = chat(nativeChatTestCtx(home, key, nil), []byte(`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`), func(b []byte) error {
		chunks = append(chunks, string(b))
		now = expires.Add(time.Second)
		return nil
	})
	ae := nativeChatTestAPIError(t, err)
	if ae.Code != "session_expired" {
		t.Fatalf("midstream expiry error = %+v", ae)
	}
	if len(chunks) != 1 {
		t.Fatalf("chunks after expiry = %d, want only first before expiry", len(chunks))
	}
	if rt.count() != 2 {
		t.Fatalf("requests = %d, want 2 and no replay", rt.count())
	}
}

func TestNativeChatStatusErrorUpdateRequired(t *testing.T) {
	for _, body := range []string{
		`{"error":"update_required"}`,
		`{"status":"freebuff_update_required"}`,
		`{"error":"cli_update_required"}`,
	} {
		resp := &http.Response{StatusCode: http.StatusGone, Header: http.Header{}}
		err := nativeChatStatusError(resp, []byte(body))
		var ae *APIError
		if !errors.As(err, &ae) || ae == nil || ae.Status != http.StatusGone || ae.Code != "update_required" {
			t.Errorf("body %s: error = %v, want 410 update_required", body, err)
		}
	}
	// A 410 without an update marker is not turned into update_required.
	resp := &http.Response{StatusCode: http.StatusGone, Header: http.Header{}}
	if err := nativeChatStatusError(resp, []byte(`{"status":"model_unavailable"}`)); func() bool {
		var ae *APIError
		return errors.As(err, &ae) && ae.Code == "update_required"
	}() {
		t.Errorf("plain 410 mislabelled update_required: %v", err)
	}
}

// The upstream payload must match the shape the official SDK sends: options
// the client never gave are omitted, not sent as null. Real values such as
// empty tools, false, zero, messages and metadata are kept.
func TestNativeChatBuildPayloadOmitsNullOptions(t *testing.T) {
	obj := map[string]json.RawMessage{
		"model":             json.RawMessage(`"freebuff-auto"`),
		"stream":            json.RawMessage(`false`),
		"temperature":       json.RawMessage(`0`),
		"top_p":             json.RawMessage(`null`),
		"stop":              json.RawMessage(`null`),
		"tools":             json.RawMessage(`[]`),
		"tool_choice":       json.RawMessage(`null`),
		"messages":          json.RawMessage(`[{"role":"user","content":"hello"}]`),
		"codebuff_metadata": json.RawMessage(`{"client_id":"spoofed"}`),
	}
	info := nativeSessionInfo{ID: "sess-1", Model: "locked-model", ExpiresAt: time.Now().Add(time.Hour)}
	payload, err := nativeChatBuildPayload(obj, info, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"top_p", "stop", "tool_choice"} {
		if _, ok := got[k]; ok {
			t.Errorf("null option %q not omitted: %s", k, payload)
		}
	}
	for _, k := range []string{"stream", "temperature", "tools", "messages", "codebuff_metadata", "model"} {
		if _, ok := got[k]; !ok {
			t.Errorf("value %q dropped: %s", k, payload)
		}
	}
	var tools []any
	if err := json.Unmarshal(got["tools"], &tools); err != nil || tools == nil || len(tools) != 0 {
		t.Errorf("empty tools not preserved: %s", got["tools"])
	}
	var stream bool
	if err := json.Unmarshal(got["stream"], &stream); err != nil || stream {
		t.Errorf("stream false not preserved: %s", got["stream"])
	}
	var temp float64
	if err := json.Unmarshal(got["temperature"], &temp); err != nil || temp != 0 {
		t.Errorf("zero temperature not preserved: %s", got["temperature"])
	}
	var meta map[string]string
	if err := json.Unmarshal(got["codebuff_metadata"], &meta); err != nil {
		t.Fatalf("metadata invalid: %s", got["codebuff_metadata"])
	}
	if meta["freebuff_instance_id"] != "sess-1" || meta["run_id"] != "run-1" || meta["cost_mode"] != "free" || meta["client_id"] == "spoofed" {
		t.Errorf("metadata not rebuilt from verified facts: %#v", meta)
	}
}
