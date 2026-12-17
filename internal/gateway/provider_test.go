package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func providerSetEnv(t *testing.T, baseURL, key, model string) {
	t.Helper()
	t.Setenv(envUpstreamURL, baseURL)
	t.Setenv(envUpstreamKey, key)
	t.Setenv(envUpstreamModel, model)
}

func providerAPIError(t *testing.T, err error) *APIError {
	t.Helper()
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *APIError, got %T (%v)", err, err)
	}
	return ae
}

func TestProviderNotConfigured(t *testing.T) {
	t.Setenv(envUpstreamURL, "")
	t.Setenv(envUpstreamKey, "")
	t.Setenv(envUpstreamModel, "")
	if _, _, err := NewProvider(t.TempDir()); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected clear not-configured error, got %v", err)
	}
}

func TestProviderIncompleteConfig(t *testing.T) {
	providerSetEnv(t, "https://example.com/v1", "", "m")
	if _, _, err := NewProvider(t.TempDir()); err == nil || !strings.Contains(err.Error(), envUpstreamKey) {
		t.Fatalf("expected missing key error, got %v", err)
	}
	providerSetEnv(t, "https://example.com/v1", "k", "")
	if _, _, err := NewProvider(t.TempDir()); err == nil || !strings.Contains(err.Error(), envUpstreamModel) {
		t.Fatalf("expected missing model error, got %v", err)
	}
}

func TestProviderURLValidation(t *testing.T) {
	bad := []string{
		"http://example.com/v1",
		"ftp://127.0.0.1/v1",
		"https://example.com",
		"https://example.com/v2",
		"https://example.com/v1?x=1",
		"https://example.com/v1#frag",
		"https://user:pass@example.com/v1",
		"https://example.com/v1/../v1",
	}
	for _, raw := range bad {
		providerSetEnv(t, raw, "key", "model")
		if _, _, err := NewProvider(t.TempDir()); err == nil {
			t.Errorf("%s: expected rejection", raw)
		}
	}
	good := []string{
		"https://api.example.com/v1",
		"https://api.example.com/openai/v1/",
		"http://127.0.0.1:12345/v1",
		"http://[::1]:12345/v1",
		"http://localhost:12345/v1",
	}
	for _, raw := range good {
		providerSetEnv(t, raw, "key", "model")
		if _, _, err := NewProvider(t.TempDir()); err != nil {
			t.Errorf("%s: unexpected error %v", raw, err)
		}
	}
}

func TestProviderModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	_, models, err := NewProvider(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0] != providerAutoModel || models[1] != "model-a" {
		t.Fatalf("models = %v", models)
	}
	providerSetEnv(t, server.URL+"/v1", "key", providerAutoModel)
	_, models, err = NewProvider(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0] != providerAutoModel {
		t.Fatalf("models = %v, want only auto", models)
	}
}

func TestProviderJSONRequestAndResponse(t *testing.T) {
	var gotAuth, gotPath, gotCT string
	var gotBody map[string]any
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"hi"}}]}`)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "upstream-secret", "model-a")
	chat, _, err := NewProvider(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	err = chat(context.Background(), []byte(`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer upstream-secret" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path = %q", gotPath)
	}
	if !strings.HasPrefix(gotCT, "application/json") {
		t.Fatalf("content-type = %q", gotCT)
	}
	if gotBody["model"] != "model-a" {
		t.Fatalf("upstream model = %v", gotBody["model"])
	}
	if len(got) != 1 || !json.Valid([]byte(got[0])) {
		t.Fatalf("emitted = %v", got)
	}
	var emitted map[string]any
	if err := json.Unmarshal([]byte(got[0]), &emitted); err != nil {
		t.Fatalf("emitted json: %v", err)
	}
	if emitted["model"] != providerAutoModel {
		t.Fatalf("response model = %v, want requested public alias %q", emitted["model"], providerAutoModel)
	}
	// Explicit supported model passes through.
	if err := chat(context.Background(), []byte(`{"model":"model-a","messages":[]}`), func([]byte) error { return nil }); err != nil {
		t.Fatalf("explicit configured model: %v", err)
	}
	// Unsupported explicit model is rejected before upstream spend.
	before := atomic.LoadInt32(&calls)
	err = chat(context.Background(), []byte(`{"model":"other-model","messages":[]}`), func([]byte) error { return nil })
	ae := providerAPIError(t, err)
	if ae.Status != 400 || ae.Code != "model_mismatch" {
		t.Fatalf("model mismatch error = %+v", ae)
	}
	if atomic.LoadInt32(&calls) != before {
		t.Fatalf("unsupported model reached upstream")
	}
	// Invalid JSON is rejected locally.
	err = chat(context.Background(), []byte(`{bad`), func([]byte) error { return nil })
	if ae := providerAPIError(t, err); ae.Status != 400 {
		t.Fatalf("invalid json status = %d", ae.Status)
	}
}

func TestProviderSSEParsing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, ": keep-alive\n\n")
		_, _ = io.WriteString(w, "event: chunk\ndata: {\"model\":\"upstream-model\",\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"model\":\"upstream-model\",\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, err := NewProvider(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	err = chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true,"messages":[]}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d chunks: %v", len(got), got)
	}
	for _, chunk := range got {
		if !json.Valid([]byte(chunk)) || strings.Contains(chunk, "data:") || strings.Contains(chunk, "[DONE]") {
			t.Fatalf("bad chunk %q", chunk)
		}
	}
	if !strings.Contains(got[0], `"a"`) || !strings.Contains(got[1], `"b"`) {
		t.Fatalf("chunks = %v", got)
	}
	for _, chunk := range got {
		var obj map[string]any
		if err := json.Unmarshal([]byte(chunk), &obj); err != nil {
			t.Fatal(err)
		}
		if obj["model"] != providerAutoModel {
			t.Fatalf("chunk model = %v, want %q", obj["model"], providerAutoModel)
		}
	}
}

func TestProviderSSETruncatedFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		// no data: [DONE] marker; connection ends here
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_bad_response" {
		t.Fatalf("truncated stream error = %+v", ae)
	}
	if len(got) != 1 {
		t.Fatalf("partial chunk should be emitted once before failure, got %v", got)
	}
}

func TestProviderSSEWithoutTrailingBlankLine(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]")
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	if err != nil {
		t.Fatalf("explicit DONE without trailing blank line should succeed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("chunks = %v", got)
	}
}

func TestProviderHeaderTimeout(t *testing.T) {
	old := providerHeaderTimeout
	providerHeaderTimeout = 50 * time.Millisecond
	defer func() { providerHeaderTimeout = old }()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	start := time.Now()
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto"}`), func([]byte) error { return nil })
	if time.Since(start) > 2*time.Second {
		t.Fatalf("header timeout was not enforced")
	}
	if ae := providerAPIError(t, err); ae.Status != http.StatusServiceUnavailable {
		t.Fatalf("timeout error = %+v", ae)
	}
}

func TestProviderSSEEmitErrorStops(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"a\":1}\n\ndata: {\"a\":2}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	boom := errors.New("client canceled")
	n := 0
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func([]byte) error {
		n++
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want emit error", err)
	}
	if n != 1 {
		t.Fatalf("emit called %d times", n)
	}
}

func TestProviderRateLimitRetryAfter(t *testing.T) {
	var retryHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", retryHeader)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":"secret upstream detail"}`)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "upstream-key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())

	for _, tc := range []struct {
		header string
		want   string
	}{
		{"7", "7"},
		{"Wed, 21 Oct 2015 07:28:00 GMT", "Wed, 21 Oct 2015 07:28:00 GMT"},
		{"soon", ""},
		{"", ""},
		{"-1", ""},
	} {
		retryHeader = tc.header
		err := chat(context.Background(), []byte(`{"model":"freebuff-auto"}`), func([]byte) error { return nil })
		ae := providerAPIError(t, err)
		if ae.Status != http.StatusTooManyRequests || ae.Code != "rate_limit_exceeded" {
			t.Fatalf("header %q: error = %+v", tc.header, ae)
		}
		if ae.RetryAfter != tc.want {
			t.Fatalf("header %q: RetryAfter = %q, want %q", tc.header, ae.RetryAfter, tc.want)
		}
		if strings.Contains(ae.Error(), "secret") {
			t.Fatalf("raw upstream body leaked in error: %q", ae.Error())
		}
	}
}

func TestProviderUpstreamUnavailableSanitized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"internal secret provider stack trace"}`)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "upstream-key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto"}`), func([]byte) error { return nil })
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_unavailable" || ae.RetryAfter != "" {
		t.Fatalf("error = %+v", ae)
	}
	if strings.Contains(ae.Error(), "secret") || strings.Contains(ae.Error(), "stack") {
		t.Fatalf("raw upstream error leaked: %q", ae.Error())
	}
}

func TestProviderNoRedirects(t *testing.T) {
	var targetHits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"redirected"}`)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1/chat/completions", http.StatusFound)
	}))
	defer redirect.Close()
	providerSetEnv(t, redirect.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto"}`), func([]byte) error { return nil })
	if err == nil {
		t.Fatal("expected redirect refusal error")
	}
	if atomic.LoadInt32(&targetHits) != 0 {
		t.Fatal("redirect target was followed")
	}
	if ae := providerAPIError(t, err); ae.Status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", ae.Status)
	}
}

func TestProviderMalformedUpstreamJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `not json`)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto"}`), func([]byte) error { return nil })
	if ae := providerAPIError(t, err); ae.Status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", ae.Status)
	}
}

func TestProviderJSONTopLevelErrorRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"error":{"message":"secret sk-live-123456","type":"authentication_error"}}`)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "upstream-key-secret", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","messages":[]}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_bad_response" {
		t.Fatalf("error = %+v", ae)
	}
	if len(got) != 0 {
		t.Fatalf("top-level error response was forwarded: %v", got)
	}
	msg := ae.Error()
	for _, secret := range []string{"sk-live", "authentication_error", "upstream-key-secret"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error leaked %q: %q", secret, msg)
		}
	}
}

func TestProviderSSETopLevelErrorRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"secret sk-live-987654\",\"code\":\"invalid_api_key\"}}\n\n")
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "upstream-key-secret", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_bad_response" {
		t.Fatalf("error = %+v", ae)
	}
	if len(got) != 0 {
		t.Fatalf("error event was forwarded: %v", got)
	}
	msg := ae.Error()
	for _, secret := range []string{"sk-live", "invalid_api_key", "upstream-key-secret"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error leaked %q: %q", secret, msg)
		}
	}
}

func TestProviderSSEErrorAfterChunkStopsWithoutDone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"secret sk-live-555\"}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_bad_response" {
		t.Fatalf("error = %+v", ae)
	}
	if len(got) != 1 || strings.Contains(strings.Join(got, ""), "sk-live") {
		t.Fatalf("emitted = %v", got)
	}
	if strings.Contains(ae.Error(), "sk-live") {
		t.Fatalf("error leaked secret: %q", ae.Error())
	}
}

func TestProviderSSELineLimit(t *testing.T) {
	old := providerMaxSSELineBytes
	providerMaxSSELineBytes = 64
	defer func() { providerMaxSSELineBytes = old }()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+strings.Repeat("x", 200)+"\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_bad_response" {
		t.Fatalf("error = %+v", ae)
	}
	if len(got) != 0 {
		t.Fatalf("oversized line was forwarded: %v", got)
	}
}

func TestProviderStreamJSONFallbackRejectsNonChunk(t *testing.T) {
	full := `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, full)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true,"messages":[]}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_bad_response" {
		t.Fatalf("error = %+v", ae)
	}
	if len(got) != 0 {
		t.Fatalf("non-chunk JSON fallback was forwarded: %v", got)
	}
}

func TestProviderStreamJSONFallbackAcceptsValidChunk(t *testing.T) {
	chunk := `{"id":"c1","object":"chat.completion.chunk","model":"upstream-model","choices":[{"index":0,"delta":{"content":"hi"}}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, chunk)
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true,"messages":[]}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("chunks = %v", got)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(got[0]), &obj); err != nil {
		t.Fatal(err)
	}
	if obj["model"] != providerAutoModel {
		t.Fatalf("model = %v, want %q", obj["model"], providerAutoModel)
	}
}

func TestProviderHealthyStreamContinuesPastIdleInterval(t *testing.T) {
	old := providerBodyIdleTimeout
	providerBodyIdleTimeout = 250 * time.Millisecond
	defer func() { providerBodyIdleTimeout = old }()

	const chunks = 8
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for i := 0; i < chunks; i++ {
			_, _ = io.WriteString(w, `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"x"}}]}`+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(50 * time.Millisecond)
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	start := time.Now()
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	if err != nil {
		t.Fatalf("healthy stream was cut off: %v", err)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Fatalf("stream finished before the idle interval elapsed; test did not exercise reset")
	}
	if len(got) != chunks {
		t.Fatalf("got %d chunks, want %d", len(got), chunks)
	}
}

func TestProviderStalledStreamCancelledByIdleTimeout(t *testing.T) {
	old := providerBodyIdleTimeout
	providerBodyIdleTimeout = 60 * time.Millisecond
	defer func() { providerBodyIdleTimeout = old }()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"first"}}]}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// Stall without sending [DONE]; client must cancel via idle timeout.
		<-r.Context().Done()
	}))
	defer server.Close()
	providerSetEnv(t, server.URL+"/v1", "key", "model-a")
	chat, _, _ := NewProvider(t.TempDir())
	start := time.Now()
	var got []string
	err := chat(context.Background(), []byte(`{"model":"freebuff-auto","stream":true}`), func(b []byte) error {
		got = append(got, string(b))
		return nil
	})
	if err == nil {
		t.Fatal("stalled stream should fail")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("stalled stream was not cancelled promptly: %v", time.Since(start))
	}
	ae := providerAPIError(t, err)
	if ae.Status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", ae.Status)
	}
	if len(got) != 1 {
		t.Fatalf("got %d chunks before stall, want 1", len(got))
	}
}
