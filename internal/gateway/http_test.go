package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/gateway"
)

const (
	httpTKey     = "test-secret-key-0123456789"
	httpTBaseURL = "http://127.0.0.1:8317"
	httpTValid   = `{"model":"freebuff-auto","messages":[{"role":"user","content":"hello"}]}`
)

func httpTRequest(method, target, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func httpTNoopChat(t *testing.T, called *bool) gateway.ChatFunc {
	t.Helper()
	return func(ctx context.Context, body []byte, emit func([]byte) error) error {
		if called != nil {
			*called = true
		}
		return nil
	}
}

func httpTDecodeError(t *testing.T, body []byte) (code, message, typ string) {
	t.Helper()
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Param   any    `json:"param"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("error body is not JSON: %v (%q)", err, body)
	}
	return envelope.Error.Code, envelope.Error.Message, envelope.Error.Type
}

func TestHTTPHealthHostAndOrigin(t *testing.T) {
	called := false
	handler := gateway.NewHandler("", nil, httpTNoopChat(t, &called))

	cases := []struct {
		name       string
		host       string
		origin     string
		wantStatus int
		wantCode   string
	}{
		{name: "ipv4", host: "127.0.0.1:8317", wantStatus: http.StatusOK},
		{name: "localhost", host: "localhost:8317", wantStatus: http.StatusOK},
		{name: "ipv6", host: "[::1]:8317", wantStatus: http.StatusOK},
		{name: "bad host", host: "evil.example", wantStatus: http.StatusForbidden, wantCode: "invalid_host"},
		{name: "lookalike host", host: "127.0.0.1.evil.example:8317", wantStatus: http.StatusForbidden, wantCode: "invalid_host"},
		{name: "empty host", host: "", wantStatus: http.StatusForbidden, wantCode: "invalid_host"},
		{name: "no origin", host: "127.0.0.1:8317", wantStatus: http.StatusOK},
		{name: "matching origin", host: "127.0.0.1:8317", origin: "http://127.0.0.1:8317", wantStatus: http.StatusOK},
		{name: "untrusted origin", host: "127.0.0.1:8317", origin: "https://evil.example", wantStatus: http.StatusForbidden, wantCode: "invalid_origin"},
		{name: "null origin", host: "127.0.0.1:8317", origin: "null", wantStatus: http.StatusForbidden, wantCode: "invalid_origin"},
		{name: "other local port", host: "127.0.0.1:8317", origin: "http://127.0.0.1:9999", wantStatus: http.StatusForbidden, wantCode: "invalid_origin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httpTRequest(http.MethodGet, httpTBaseURL+"/health", "")
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("unexpected permissive CORS header")
			}
			if tc.wantCode != "" {
				code, _, _ := httpTDecodeError(t, rec.Body.Bytes())
				if code != tc.wantCode {
					t.Fatalf("code = %q, want %q", code, tc.wantCode)
				}
			} else {
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
					t.Fatalf("content type = %q", ct)
				}
				var health map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || health["status"] != "ok" {
					t.Fatalf("health body = %s", rec.Body.String())
				}
			}
		})
	}
	if called {
		t.Fatalf("health or rejected request must not call upstream")
	}
}

func TestHTTPModelsAndAuth(t *testing.T) {
	called := false
	keyed := gateway.NewHandler(httpTKey, []string{"public-model"}, httpTNoopChat(t, &called))

	// Missing and wrong keys fail with JSON errors that never echo the key.
	for _, auth := range []string{"", "Bearer wrong-key", "Basic " + httpTKey, "Bearer"} {
		req := httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", "")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		keyed.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("auth %q: status = %d, want 401", auth, rec.Code)
		}
		if strings.Contains(rec.Body.String(), httpTKey) {
			t.Fatalf("error body leaked key")
		}
		code, _, typ := httpTDecodeError(t, rec.Body.Bytes())
		if code != "invalid_api_key" || typ != "authentication_error" {
			t.Fatalf("unexpected error code=%q type=%q", code, typ)
		}
	}

	req := httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", "")
	req.Header.Set("Authorization", "Bearer "+httpTKey)
	rec := httptest.NewRecorder()
	keyed.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid key: status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), httpTKey) {
		t.Fatalf("models body leaked key")
	}
	var list struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("models body invalid: %v", err)
	}
	ids := map[string]bool{}
	for _, item := range list.Data {
		ids[item.ID] = true
	}
	if list.Object != "list" || !ids["freebuff-auto"] || !ids["public-model"] || len(ids) != 2 {
		t.Fatalf("unexpected model list: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "@") {
		t.Fatalf("model list looks like it carries identity: %s", rec.Body.String())
	}

	// Keyless mode accepts requests without credentials and creates no key.
	keyless := gateway.NewHandler("", []string{"public-model"}, httpTNoopChat(t, &called))
	rec = httptest.NewRecorder()
	keyless.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("keyless models: status = %d", rec.Code)
	}

	// Wrong method and unknown route return JSON errors.
	rec = httptest.NewRecorder()
	keyed.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/models", ""))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("method not allowed: status=%d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = httptest.NewRecorder()
	keyless.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/nope", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown route: status=%d", rec.Code)
	}
	if called {
		t.Fatalf("models/host validation must not call upstream")
	}
}

func TestHTTPChatValidation(t *testing.T) {
	cases := []struct {
		name         string
		contentType  string
		body         string
		wantStatus   int
		wantCode     string
		wantContains string
		notContains  string
	}{
		{name: "missing model", body: `{"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "missing_model"},
		{name: "empty model", body: `{"model":"","messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_model"},
		{name: "unknown model", body: `{"model":"not-listed","messages":[{"role":"user","content":"hi"}]}`, wantStatus: 404, wantCode: "model_not_found"},
		{name: "invalid json", body: `{`, wantStatus: 400, wantCode: "invalid_json"},
		{name: "trailing json", body: httpTValid + `{}`, wantStatus: 400, wantCode: "invalid_json"},
		{name: "top level array", body: `[]`, wantStatus: 400, wantCode: "invalid_json"},
		{name: "unknown field", body: `{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}],"bogus":"SECRET-CANARY"}`, wantStatus: 400, wantCode: "invalid_request", notContains: "SECRET-CANARY"},
		{name: "tools", body: `{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}]}`, wantStatus: 400, wantCode: "unsupported_feature", wantContains: "Tools are not supported."},
		{name: "tool choice", body: `{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}],"tool_choice":"auto"}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "functions", body: `{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}],"functions":[]}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "tool role", body: `{"model":"freebuff-auto","messages":[{"role":"tool","content":"x","tool_call_id":"1"}]}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "assistant tool calls", body: `{"model":"freebuff-auto","messages":[{"role":"assistant","content":"","tool_calls":[{"id":"1"}]}]}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "image part", body: `{"model":"freebuff-auto","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"http://x"}}]}]}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "empty messages", body: `{"model":"freebuff-auto","messages":[]}`, wantStatus: 400, wantCode: "invalid_messages"},
		{name: "missing messages", body: `{"model":"freebuff-auto"}`, wantStatus: 400, wantCode: "missing_messages"},
		{name: "messages not array", body: `{"model":"freebuff-auto","messages":"hi"}`, wantStatus: 400, wantCode: "invalid_messages"},
		{name: "bad role", body: `{"model":"freebuff-auto","messages":[{"role":"wizard","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_messages"},
		{name: "null content", body: `{"model":"freebuff-auto","messages":[{"role":"user","content":null}]}`, wantStatus: 400, wantCode: "invalid_messages"},
		{name: "stream not bool", body: `{"model":"freebuff-auto","stream":"yes","messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "n two", body: `{"model":"freebuff-auto","n":2,"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "logprobs true", body: `{"model":"freebuff-auto","logprobs":true,"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "unsupported_feature"},
		{name: "include usage not boolean", body: `{"model":"freebuff-auto","stream":true,"stream_options":{"include_usage":"yes"},"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "include usage without stream", body: `{"model":"freebuff-auto","stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "include usage stream false", body: `{"model":"freebuff-auto","stream":false,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "temperature out of range", body: `{"model":"freebuff-auto","temperature":3,"messages":[{"role":"user","content":"hi"}]}`, wantStatus: 400, wantCode: "invalid_request"},
		{name: "content type text", contentType: "text/plain", body: httpTValid, wantStatus: 415, wantCode: "unsupported_media_type"},
		{name: "content type missing", contentType: "none", body: httpTValid, wantStatus: 415, wantCode: "unsupported_media_type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			handler := gateway.NewHandler("", nil, httpTNoopChat(t, &called))
			req := httptest.NewRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", strings.NewReader(tc.body))
			switch tc.contentType {
			case "none":
			case "":
				req.Header.Set("Content-Type", "application/json")
			default:
				req.Header.Set("Content-Type", tc.contentType)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			code, message, _ := httpTDecodeError(t, rec.Body.Bytes())
			if code != tc.wantCode {
				t.Fatalf("code = %q, want %q (body=%s)", code, tc.wantCode, rec.Body.String())
			}
			if tc.wantContains != "" && !strings.Contains(message, tc.wantContains) {
				t.Fatalf("message = %q, want contains %q", message, tc.wantContains)
			}
			if tc.notContains != "" && strings.Contains(rec.Body.String(), tc.notContains) {
				t.Fatalf("response leaked %q: %s", tc.notContains, rec.Body.String())
			}
			if called {
				t.Fatalf("rejected request must not call upstream")
			}
		})
	}
}

func TestHTTPChatRejectsOversizedAndTooManyMessages(t *testing.T) {
	called := false
	handler := gateway.NewHandler("", nil, httpTNoopChat(t, &called))

	big := `{"model":"freebuff-auto","messages":[{"role":"user","content":"` + strings.Repeat("a", 1<<20+10) + `"}]}`
	req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", big)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if code, _, _ := httpTDecodeError(t, rec.Body.Bytes()); code != "request_too_large" {
		t.Fatalf("oversized code=%q", code)
	}

	parts := make([]string, 129)
	for i := range parts {
		parts[i] = `{"role":"user","content":"hi"}`
	}
	many := `{"model":"freebuff-auto","messages":[` + strings.Join(parts, ",") + `]}`
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", many))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("too many messages: status=%d", rec.Code)
	}
	if code, _, _ := httpTDecodeError(t, rec.Body.Bytes()); code != "too_many_messages" {
		t.Fatalf("too many messages code=%q", code)
	}
	if called {
		t.Fatalf("rejected request must not call upstream")
	}
}

func TestHTTPChatNonStreaming(t *testing.T) {
	response := `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"freebuff-auto","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`
	var received []byte
	calls := 0
	handler := gateway.NewHandler(httpTKey, nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		calls++
		received = append([]byte(nil), body...)
		return emit([]byte(response))
	})

	req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid)
	req.Header.Set("Authorization", "Bearer "+httpTKey)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type=%q", ct)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unexpected CORS header")
	}
	if string(received) != httpTValid {
		t.Fatalf("upstream body = %q, want %q", received, httpTValid)
	}
	if strings.TrimSpace(rec.Body.String()) != response {
		t.Fatalf("response body = %q", rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	// Upstream errors before any response become JSON errors with status and code.
	responses := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		retryAfter string
		notContain string
	}{
		{name: "rate limit", err: &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "120"}, wantStatus: 429, wantCode: "rate_limit_exceeded", retryAfter: "120"},
		{name: "invalid retry after", err: &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "soon"}, wantStatus: 429, wantCode: "rate_limit_exceeded"},
		{name: "model mismatch", err: &gateway.APIError{Status: 400, Code: "model_mismatch"}, wantStatus: 400, wantCode: "model_mismatch"},
		{name: "unavailable", err: &gateway.APIError{Status: 503, Code: "upstream_unavailable"}, wantStatus: 503, wantCode: "upstream_unavailable"},
		{name: "bad status", err: &gateway.APIError{Status: 302, Code: "weird"}, wantStatus: 503, wantCode: "weird"},
		{name: "bad code", err: &gateway.APIError{Status: 400, Code: "Bad Code!"}, wantStatus: 400, wantCode: "invalid_request"},
		{name: "raw error redacted", err: errors.New("token=SECRET-TOKEN path=/home/alice"), wantStatus: 503, wantCode: "upstream_unavailable", notContain: "SECRET-TOKEN"},
	}
	for _, tc := range responses {
		t.Run(tc.name, func(t *testing.T) {
			h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
				return tc.err
			})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			code, _, _ := httpTDecodeError(t, rec.Body.Bytes())
			if code != tc.wantCode {
				t.Fatalf("code=%q want=%q", code, tc.wantCode)
			}
			if gotRetry := rec.Header().Get("Retry-After"); gotRetry != tc.retryAfter {
				t.Fatalf("Retry-After=%q want=%q", gotRetry, tc.retryAfter)
			}
			if tc.notContain != "" && strings.Contains(rec.Body.String(), tc.notContain) {
				t.Fatalf("body leaked %q", tc.notContain)
			}
			if tc.name == "unavailable" && rec.Header().Get("Retry-After") != "" {
				t.Fatalf("503 must not invent Retry-After")
			}
		})
	}

	// Valid HTTP-date Retry-After is preserved.
	date := time.Now().UTC().Add(2 * time.Minute).Format(http.TimeFormat)
	h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: date}
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid))
	if rec.Code != 429 || rec.Header().Get("Retry-After") != date {
		t.Fatalf("date retry-after: status=%d header=%q", rec.Code, rec.Header().Get("Retry-After"))
	}

	// Invalid or absent upstream response bodies become 503 JSON errors.
	badEmit := []struct {
		name string
		chat gateway.ChatFunc
	}{
		{name: "no response", chat: func(ctx context.Context, body []byte, emit func([]byte) error) error { return nil }},
		{name: "invalid json", chat: func(ctx context.Context, body []byte, emit func([]byte) error) error { return emit([]byte("not json")) }},
		{name: "array json", chat: func(ctx context.Context, body []byte, emit func([]byte) error) error { return emit([]byte("[]")) }},
		{name: "emit twice", chat: func(ctx context.Context, body []byte, emit func([]byte) error) error {
			if err := emit([]byte(`{"id":"a"}`)); err != nil {
				return err
			}
			return emit([]byte(`{"id":"b"}`))
		}},
	}
	for _, tc := range badEmit {
		t.Run(tc.name, func(t *testing.T) {
			h := gateway.NewHandler("", nil, tc.chat)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid))
			if rec.Code != 503 {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if code, _, _ := httpTDecodeError(t, rec.Body.Bytes()); code != "upstream_bad_response" && code != "upstream_unavailable" {
				t.Fatalf("unexpected code=%q", code)
			}
		})
	}

	// APIError implements error on the pointer receiver.
	var apiErr error = &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "12"}
	if !strings.Contains(apiErr.Error(), "429") || !strings.Contains(apiErr.Error(), "rate_limit_exceeded") {
		t.Fatalf("APIError.Error()=%q", apiErr.Error())
	}
}

func TestHTTPChatStreaming(t *testing.T) {
	handler := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		if err := emit([]byte("{\"id\":\"a\",\n\"object\":\"chat.completion.chunk\"}")); err != nil {
			return err
		}
		return emit([]byte(`{"id":"b","object":"chat.completion.chunk"}`))
	})
	req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type=%q", ct)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("cache control=%q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unexpected CORS header")
	}
	want := "data: {\"id\":\"a\",\"object\":\"chat.completion.chunk\"}\n\n" +
		"data: {\"id\":\"b\",\"object\":\"chat.completion.chunk\"}\n\n" +
		"data: [DONE]\n\n"
	if rec.Body.String() != want {
		t.Fatalf("stream body=\n%q\nwant\n%q", rec.Body.String(), want)
	}

	// Empty upstream stream still starts SSE and ends with [DONE].
	h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error { return nil })
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusOK || rec.Body.String() != "data: [DONE]\n\n" {
		t.Fatalf("empty stream status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestHTTPChatStreamingErrors(t *testing.T) {
	// Error before the first frame uses JSON status and preserves Retry-After.
	h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "7"}
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "7" {
		t.Fatalf("pre-stream error status=%d retry=%q body=%s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("pre-stream content type=%q", ct)
	}
	if code, _, _ := httpTDecodeError(t, rec.Body.Bytes()); code != "rate_limit_exceeded" {
		t.Fatalf("pre-stream code=%q", code)
	}

	// Midstream error ends the stream after the first frame with no replay and no [DONE].
	calls := 0
	h = gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		calls++
		if err := emit([]byte(`{"id":"a","object":"chat.completion.chunk"}`)); err != nil {
			return err
		}
		return errors.New("SECRET-UPSTREAM raw failure")
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("midstream status=%d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, "data: {\"id\":\"a\",\"object\":\"chat.completion.chunk\"}\n\n") {
		t.Fatalf("first frame missing: %q", body)
	}
	if strings.Contains(body, "[DONE]") {
		t.Fatalf("midstream failure must not send [DONE]: %q", body)
	}
	if strings.Contains(body, "SECRET-UPSTREAM") {
		t.Fatalf("midstream error leaked raw detail: %q", body)
	}
	frames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
	if len(frames) != 2 || !strings.HasPrefix(frames[1], "data: {\"error\":") {
		t.Fatalf("expected first frame plus sanitized error frame, got %q", body)
	}
	code, _, typ := httpTDecodeError(t, []byte(strings.TrimPrefix(frames[1], "data: ")))
	if code != "upstream_unavailable" || typ != "server_error" {
		t.Fatalf("midstream error code=%q type=%q", code, typ)
	}
	if calls != 1 {
		t.Fatalf("stream replayed: calls=%d", calls)
	}
}

func TestHTTPChatStreamingCancellation(t *testing.T) {
	// Client cancellation stops upstream work and emits no error frame or [DONE].
	ctx, cancel := context.WithCancel(context.Background())
	sawCanceled := false
	h := gateway.NewHandler("", nil, func(upCtx context.Context, body []byte, emit func([]byte) error) error {
		if err := emit([]byte(`{"id":"a","object":"chat.completion.chunk"}`)); err != nil {
			return err
		}
		cancel()
		select {
		case <-upCtx.Done():
			sawCanceled = true
		case <-time.After(time.Second):
		}
		return upCtx.Err()
	})
	req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !sawCanceled {
		t.Fatalf("upstream context was not canceled")
	}
	body := rec.Body.String()
	if body != "data: {\"id\":\"a\",\"object\":\"chat.completion.chunk\"}\n\n" {
		t.Fatalf("canceled stream body=%q", body)
	}
	if strings.Contains(body, "[DONE]") || strings.Contains(body, "\"error\"") {
		t.Fatalf("canceled stream must end silently: %q", body)
	}

	// A failed stream write cancels the upstream context.
	failing := &httpTFailWriter{header: make(http.Header)}
	canceled := false
	h = gateway.NewHandler("", nil, func(upCtx context.Context, body []byte, emit func([]byte) error) error {
		if err := emit([]byte(`{"id":"a","object":"chat.completion.chunk"}`)); err == nil {
			t.Errorf("expected write error")
		}
		select {
		case <-upCtx.Done():
			canceled = true
		case <-time.After(time.Second):
		}
		return upCtx.Err()
	})
	h.ServeHTTP(failing, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if !canceled {
		t.Fatalf("upstream context was not canceled after stream write failure")
	}
}

type httpTFailWriter struct {
	header http.Header
}

func (w *httpTFailWriter) Header() http.Header       { return w.header }
func (w *httpTFailWriter) WriteHeader(int)           {}
func (w *httpTFailWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestHTTPChatIsolationBetweenRequests(t *testing.T) {
	var seen [][]byte
	h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		seen = append(seen, append([]byte(nil), body...))
		// Echo only what this request supplied; the handler holds no history.
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{
			"id":      "chatcmpl",
			"object":  "chat.completion",
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": req.Messages[0].Content}}},
		})
		return emit(payload)
	})

	first := `{"model":"freebuff-auto","messages":[{"role":"user","content":"canary-one"}]}`
	second := `{"model":"freebuff-auto","messages":[{"role":"user","content":"canary-two"}]}`
	for i, body := range []string{first, second} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", body))
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d status=%d", i, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), []string{"canary-one", "canary-two"}[i]) {
			t.Fatalf("request %d response=%s", i, rec.Body.String())
		}
		if i == 1 && strings.Contains(rec.Body.String(), "canary-one") {
			t.Fatalf("second response reused first request context: %s", rec.Body.String())
		}
		if rec.Header().Get("Set-Cookie") != "" {
			t.Fatalf("handler must not keep session state via cookies")
		}
	}
	if len(seen) != 2 || !bytes.Equal(seen[0], []byte(first)) || !bytes.Equal(seen[1], []byte(second)) {
		t.Fatalf("upstream bodies were not isolated per request: %q", seen)
	}
}

func httpTCaptureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	func() {
		defer func() { os.Stderr = old }()
		fn()
		_ = w.Close()
	}()
	out := <-done
	_ = r.Close()
	return out
}

func httpTParseDiagLines(t *testing.T, output string) []map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	events := make([]map[string]any, 0, len(lines))
	allowed := map[string]bool{
		"request_id": true, "model": true, "phase": true,
		"status": true, "latency_ms": true, "error_code": true, "retry_count": true,
	}
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("diagnostics line is not JSON: %v (%q)", err, line)
		}
		for key := range event {
			if !allowed[key] {
				t.Fatalf("diagnostics key %q is not allowlisted: %q", key, line)
			}
		}
		events = append(events, event)
	}
	return events
}

func TestHTTPRequestIDAndModelIDs(t *testing.T) {
	called := false
	handler := gateway.NewHandler("", []string{"vendor/model-name"}, httpTNoopChat(t, &called))

	req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/models", "")
	req.Header.Set("X-Request-ID", "user-supplied-id")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unexpected status %d", rec.Code)
	}
	id := rec.Header().Get("X-Request-ID")
	if !strings.HasPrefix(id, "req_") || len(id) != 4+32 || id == "user-supplied-id" {
		t.Fatalf("generated request id = %q", id)
	}
	for _, c := range id[4:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Fatalf("request id is not opaque hex: %q", id)
		}
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/health", ""))
	if rec.Header().Get("X-Request-ID") == id {
		t.Fatalf("request ids must differ per request")
	}

	// vendor/name model IDs are exposed and accepted consistently with provider.go.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", ""))
	if !strings.Contains(rec.Body.String(), `"vendor/model-name"`) || !strings.Contains(rec.Body.String(), `"freebuff-auto"`) {
		t.Fatalf("vendor/name model missing from catalog: %s", rec.Body.String())
	}
	called = false
	handler = gateway.NewHandler("", []string{"vendor/model-name"}, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		called = true
		return emit([]byte(`{"id":"x","object":"chat.completion","choices":[]}`))
	})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"vendor/model-name","messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("vendor/name chat: status=%d called=%v body=%s", rec.Code, called, rec.Body.String())
	}
}

func TestHTTPChatIncludeUsageAndEmptyTools(t *testing.T) {
	usageChunk := `{"id":"chatcmpl-2","object":"chat.completion.chunk","created":1,"model":"freebuff-auto","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`
	requestBody := `{"model":"freebuff-auto","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}],"tools":[]}`
	var forwarded []byte
	calls := 0
	handler := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		calls++
		forwarded = append([]byte(nil), body...)
		if err := emit([]byte(`{"id":"chatcmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"}}]}`)); err != nil {
			return err
		}
		return emit([]byte(usageChunk))
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", requestBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
	if !bytes.Equal(forwarded, []byte(requestBody)) {
		t.Fatalf("request body was not passed through: %q", forwarded)
	}
	body := rec.Body.String()
	wantFrames := "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: " + usageChunk + "\n\ndata: [DONE]\n\n"
	if body != wantFrames {
		t.Fatalf("stream body=\n%q\nwant\n%q", body, wantFrames)
	}
	if !strings.Contains(body, `"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}`) {
		t.Fatalf("upstream usage chunk not preserved verbatim: %s", body)
	}

	// Without an upstream usage chunk, the gateway must not invent usage.
	noUsage := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"chatcmpl-3","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"}}]}`))
	})
	rec = httptest.NewRecorder()
	noUsage.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("no-usage status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"usage"`) {
		t.Fatalf("gateway invented usage: %s", rec.Body.String())
	}

	// include_usage=false is accepted with stream=true.
	rec = httptest.NewRecorder()
	noUsage.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","stream":true,"stream_options":{"include_usage":false},"messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("include_usage=false status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Empty tools array (and null) is accepted as "no tools"; non-empty is rejected.
	for _, toolsValue := range []string{"[]", "null"} {
		called := false
		empty := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
			called = true
			return emit([]byte(`{"id":"x","object":"chat.completion","choices":[]}`))
		})
		rec = httptest.NewRecorder()
		body := `{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}],"tools":` + toolsValue + `}`
		empty.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", body))
		if rec.Code != http.StatusOK || !called {
			t.Fatalf("tools=%s status=%d called=%v body=%s", toolsValue, rec.Code, called, rec.Body.String())
		}
	}
	called := false
	rejected := gateway.NewHandler("", nil, httpTNoopChat(t, &called))
	rec = httptest.NewRecorder()
	rejected.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function"}]}`))
	if rec.Code != http.StatusBadRequest || called {
		t.Fatalf("non-empty tools status=%d called=%v", rec.Code, called)
	}
	if code, _, _ := httpTDecodeError(t, rec.Body.Bytes()); code != "unsupported_feature" {
		t.Fatalf("non-empty tools code=%q", code)
	}
}

func TestHTTPDiagnosticsOffByDefault(t *testing.T) {
	t.Setenv("FREEBUFF_GATEWAY_DIAGNOSTICS", "")
	handler := gateway.NewHandler(httpTKey, nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "5"}
	})
	out := httpTCaptureStderr(t, func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/health", ""))
		rec = httptest.NewRecorder()
		req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid)
		req.Header.Set("Authorization", "Bearer "+httpTKey)
		handler.ServeHTTP(rec, req)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", ""))
	})
	if out != "" {
		t.Fatalf("diagnostics must be off by default, got %q", out)
	}
}

func TestHTTPDiagnosticsRedaction(t *testing.T) {
	t.Setenv("FREEBUFF_GATEWAY_DIAGNOSTICS", "1")
	key := "diag-secret-key"
	handler := gateway.NewHandler(key, []string{"public-model", "vendor/model-name"}, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"x","object":"chat.completion","choices":[]}`))
	})

	// Success: allowlisted fields only, no path/header/body/credential canaries.
	var rec *httptest.ResponseRecorder
	out := httpTCaptureStderr(t, func() {
		req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
			`{"model":"vendor/model-name","messages":[{"role":"user","content":"CANARY-BODY"}]}`)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("User-Agent", "CANARY-AGENT")
		req.Header.Set("X-Custom", "CANARY-HEADER")
		// Keep the protocol version and Content-Type while replacing the body
		// above with the canary message.
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("success status=%d body=%s", rec.Code, rec.Body.String())
	}
	events := httpTParseDiagLines(t, out)
	if len(events) != 1 {
		t.Fatalf("want 1 diagnostic line, got %d: %q", len(events), out)
	}
	event := events[0]
	if event["request_id"] != rec.Header().Get("X-Request-ID") {
		t.Fatalf("request_id %v does not match header %q", event["request_id"], rec.Header().Get("X-Request-ID"))
	}
	if event["model"] != "vendor/model-name" || event["phase"] != "complete" || event["status"] != float64(200) {
		t.Fatalf("unexpected diagnostic event: %v", event)
	}
	if _, ok := event["latency_ms"]; !ok {
		t.Fatalf("latency_ms missing: %v", event)
	}
	if _, ok := event["error_code"]; ok {
		t.Fatalf("success must not carry error_code: %v", event)
	}
	for _, canary := range []string{key, "CANARY-BODY", "CANARY-AGENT", "CANARY-HEADER", "/v1/chat/completions", "Bearer", "Authorization"} {
		if strings.Contains(out, canary) {
			t.Fatalf("diagnostics leaked %q: %q", canary, out)
		}
	}

	// Validation error with an unknown model canary: model must not be logged.
	out = httpTCaptureStderr(t, func() {
		req := httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
			`{"model":"CANARY-MODEL","messages":[{"role":"user","content":"CANARY-BODY"}]}`)
		req.Header.Set("Authorization", "Bearer "+key)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	})
	events = httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["error_code"] != "model_not_found" || events[0]["phase"] != "validation" || events[0]["status"] != float64(404) {
		t.Fatalf("unexpected validation diagnostic: %q", out)
	}
	if _, ok := events[0]["model"]; ok || strings.Contains(out, "CANARY") {
		t.Fatalf("unknown model input leaked: %q", out)
	}

	// Auth error logs only the auth phase and stable code.
	out = httpTCaptureStderr(t, func() {
		req := httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", "")
		req.Header.Set("Authorization", "Bearer CANARY-WRONG-KEY")
		handler.ServeHTTP(httptest.NewRecorder(), req)
	})
	events = httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["error_code"] != "invalid_api_key" || events[0]["phase"] != "auth" || events[0]["status"] != float64(401) {
		t.Fatalf("unexpected auth diagnostic: %q", out)
	}
	if strings.Contains(out, "CANARY") || strings.Contains(out, key) {
		t.Fatalf("auth diagnostic leaked credentials: %q", out)
	}

	// Failed host check logs only the stable code, never the Host header.
	out = httpTCaptureStderr(t, func() {
		req := httpTRequest(http.MethodGet, httpTBaseURL+"/health", "")
		req.Host = "CANARY-HOST.example"
		handler.ServeHTTP(httptest.NewRecorder(), req)
	})
	events = httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["error_code"] != "invalid_host" || events[0]["status"] != float64(403) {
		t.Fatalf("unexpected host diagnostic: %q", out)
	}
	if strings.Contains(out, "CANARY") {
		t.Fatalf("host diagnostic leaked Host header: %q", out)
	}

	// Unknown route path is never logged.
	out = httpTCaptureStderr(t, func() {
		handler.ServeHTTP(httptest.NewRecorder(), httpTRequest(http.MethodGet, httpTBaseURL+"/CANARY-PATH", ""))
	})
	events = httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["error_code"] != "not_found" || events[0]["status"] != float64(404) {
		t.Fatalf("unexpected route diagnostic: %q", out)
	}
	if strings.Contains(out, "CANARY") || strings.Contains(out, "/CANARY-PATH") {
		t.Fatalf("diagnostics leaked raw path: %q", out)
	}

	// Upstream failure logs its stable code only, never the raw error.
	failing := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return &gateway.APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "3"}
	})
	out = httpTCaptureStderr(t, func() {
		failing.ServeHTTP(httptest.NewRecorder(), httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid))
	})
	events = httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["error_code"] != "rate_limit_exceeded" || events[0]["phase"] != "upstream" || events[0]["status"] != float64(429) || events[0]["model"] != "freebuff-auto" {
		t.Fatalf("unexpected upstream diagnostic: %q", out)
	}
}

func TestHTTPDiagnosticsStreaming(t *testing.T) {
	t.Setenv("FREEBUFF_GATEWAY_DIAGNOSTICS", "1")

	// Successful stream still flushes, carries X-Request-ID, and logs one line.
	handler := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"a","object":"chat.completion.chunk"}`))
	})
	var rec *httptest.ResponseRecorder
	out := httpTCaptureStderr(t, func() {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
			`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"CANARY-STREAM"}]}`))
	})
	if rec.Code != http.StatusOK || !rec.Flushed {
		t.Fatalf("stream status=%d flushed=%v", rec.Code, rec.Flushed)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("stream response missing X-Request-ID")
	}
	if !strings.Contains(rec.Body.String(), "data: [DONE]") {
		t.Fatalf("stream body=%q", rec.Body.String())
	}
	events := httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["phase"] != "complete" || events[0]["status"] != float64(200) || events[0]["model"] != "freebuff-auto" {
		t.Fatalf("unexpected stream diagnostic: %q", out)
	}
	if strings.Contains(out, "CANARY") {
		t.Fatalf("stream diagnostic leaked body: %q", out)
	}

	// Midstream failure logs the stream phase and sanitized error code.
	bad := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		if err := emit([]byte(`{"id":"a","object":"chat.completion.chunk"}`)); err != nil {
			return err
		}
		return errors.New("CANARY-RAW stream error")
	})
	out = httpTCaptureStderr(t, func() {
		bad.ServeHTTP(httptest.NewRecorder(), httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
			`{"model":"freebuff-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	})
	events = httpTParseDiagLines(t, out)
	if len(events) != 1 || events[0]["phase"] != "stream" || events[0]["status"] != float64(200) || events[0]["error_code"] != "upstream_unavailable" {
		t.Fatalf("unexpected stream error diagnostic: %q", out)
	}
	if strings.Contains(out, "CANARY") {
		t.Fatalf("stream error diagnostic leaked raw error: %q", out)
	}
}
