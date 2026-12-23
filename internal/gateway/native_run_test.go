package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type nativeRunRT struct {
	mu         sync.Mutex
	reqs       []nativeRunReq
	status     int
	body       string
	respErr    error
	redirect   bool
	retryAfter string
}

type nativeRunReq struct {
	method string
	url    string
	auth   string
	ctype  string
	body   []byte
}

func (rt *nativeRunRT) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
	}
	rt.mu.Lock()
	rt.reqs = append(rt.reqs, nativeRunReq{
		method: req.Method,
		url:    req.URL.String(),
		auth:   req.Header.Get("Authorization"),
		ctype:  req.Header.Get("Content-Type"),
		body:   append([]byte(nil), body...),
	})
	rt.mu.Unlock()
	if req.URL.Scheme != "https" || req.URL.Host != "www.codebuff.com" || req.URL.Path != nativeRunPath {
		return nil, errors.New("unexpected native run URL")
	}
	if rt.respErr != nil {
		return nil, rt.respErr
	}
	status := rt.status
	if status == 0 {
		status = http.StatusOK
	}
	bodyStr := rt.body
	if rt.redirect {
		status = http.StatusFound
		bodyStr = ""
	}
	header := http.Header{
		"Content-Type": []string{"application/json"},
		"Location":     []string{"https://evil.example/steal"},
	}
	if rt.retryAfter != "" {
		header.Set("Retry-After", rt.retryAfter)
	}
	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:    io.NopCloser(strings.NewReader(bodyStr)),
		Request: req,
	}, nil
}

func (rt *nativeRunRT) count() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.reqs)
}

func (rt *nativeRunRT) reqList() []nativeRunReq {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]nativeRunReq(nil), rt.reqs...)
}

func nativeRunClient(rt *nativeRunRT) *http.Client {
	return &http.Client{Transport: rt}
}

func TestNativeRunStartSendsFixedRequest(t *testing.T) {
	rt := &nativeRunRT{body: `{"runId":"run-123"}`}
	id, err := startNativeRun(context.Background(), nativeRunClient(rt), "tok-abc")
	if err != nil {
		t.Fatalf("startNativeRun error: %v", err)
	}
	if id != "run-123" {
		t.Fatalf("runID = %q, want run-123", id)
	}
	reqs := rt.reqList()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	r := reqs[0]
	if r.method != http.MethodPost {
		t.Fatalf("method = %q", r.method)
	}
	if r.url != nativeBaseURL+"/api/v1/agent-runs" {
		t.Fatalf("url = %q", r.url)
	}
	if r.auth != "Bearer tok-abc" {
		t.Fatalf("auth = %q", r.auth)
	}
	if r.ctype != "application/json" {
		t.Fatalf("content-type = %q", r.ctype)
	}
	var got map[string]any
	if err := json.Unmarshal(r.body, &got); err != nil {
		t.Fatalf("body JSON: %v", err)
	}
	if got["action"] != "START" || got["agentId"] != "base3-free-catalog" {
		t.Fatalf("body = %s", r.body)
	}
	anc, ok := got["ancestorRunIds"].([]any)
	if !ok || len(anc) != 0 {
		t.Fatalf("ancestorRunIds = %v, want empty array", got["ancestorRunIds"])
	}
	if len(got) != 3 {
		t.Fatalf("unexpected extra fields: %s", r.body)
	}
}

func TestNativeRunStartRejectsBadRunID(t *testing.T) {
	cases := []string{
		`{}`,
		`{"runId":""}`,
		`{"runId":" run-1"}`,
		`{"runId":"run 1"}`,
		`{"runId":"` + strings.Repeat("a", nativeRunIDMaxLen+1) + `"}`,
		`not json`,
	}
	for _, body := range cases {
		rt := &nativeRunRT{body: body}
		id, err := startNativeRun(context.Background(), nativeRunClient(rt), "tok")
		if err == nil {
			t.Fatalf("body %q: got id %q, want error", body, id)
		}
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_run_failed" {
			t.Fatalf("body %q: err = %v, want 503 upstream_run_failed", body, err)
		}
	}
}

func TestNativeRunStartSanitizesErrorsAndNoRetry(t *testing.T) {
	rt := &nativeRunRT{status: http.StatusInternalServerError, body: `secret upstream detail`}
	_, err := startNativeRun(context.Background(), nativeRunClient(rt), "tok")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_run_failed" {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaked upstream text: %v", err)
	}
	if rt.count() != 1 {
		t.Fatalf("requests = %d, want exactly 1", rt.count())
	}

	rt2 := &nativeRunRT{respErr: errors.New("dial fail")}
	_, err = startNativeRun(context.Background(), nativeRunClient(rt2), "tok")
	ae = nil
	if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_run_failed" {
		t.Fatalf("transport err = %v", err)
	}
	if rt2.count() != 1 {
		t.Fatalf("requests = %d, want exactly 1", rt2.count())
	}
}

func TestNativeRunStartNoRedirect(t *testing.T) {
	rt := &nativeRunRT{redirect: true}
	_, err := startNativeRun(context.Background(), nativeRunClient(rt), "tok")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || ae.Code != "upstream_run_failed" {
		t.Fatalf("err = %v", err)
	}
	if rt.count() != 1 {
		t.Fatalf("requests = %d, want 1 (redirect not followed)", rt.count())
	}
}

func TestNativeRunStartRejectsBadToken(t *testing.T) {
	for _, tok := range []string{"", "  ", "tok\r\nX-Evil: 1"} {
		rt := &nativeRunRT{body: `{"runId":"run-1"}`}
		_, err := startNativeRun(context.Background(), nativeRunClient(rt), tok)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusUnauthorized || ae.Code != "unauthorized" {
			t.Fatalf("token %q: err = %v", tok, err)
		}
		if rt.count() != 0 {
			t.Fatalf("token %q: request sent", tok)
		}
	}
}

func TestNativeRunFinishBestEffort(t *testing.T) {
	cases := []struct {
		success bool
		status  string
		steps   int
	}{
		{true, "completed", 1},
		{false, "failed", 0},
	}
	for _, tc := range cases {
		rt := &nativeRunRT{body: `{}`}
		finishNativeRun(nativeRunClient(rt), "tok-fin", "run-9", tc.success)
		reqs := rt.reqList()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d, want 1", len(reqs))
		}
		r := reqs[0]
		if r.url != nativeBaseURL+"/api/v1/agent-runs" || r.auth != "Bearer tok-fin" {
			t.Fatalf("req = %+v", r)
		}
		var got map[string]any
		if err := json.Unmarshal(r.body, &got); err != nil {
			t.Fatalf("body JSON: %v", err)
		}
		if got["action"] != "FINISH" || got["runId"] != "run-9" || got["status"] != tc.status {
			t.Fatalf("body = %s", r.body)
		}
		if int(got["totalSteps"].(float64)) != tc.steps {
			t.Fatalf("totalSteps = %v, want %d", got["totalSteps"], tc.steps)
		}
		for _, k := range []string{"directCredits", "totalCredits"} {
			v, ok := got[k]
			if !ok {
				t.Fatalf("missing %s: %s", k, r.body)
			}
			if f, ok := v.(float64); !ok || f != 0 {
				t.Fatalf("%s = %v, want JSON number 0", k, v)
			}
		}
		if len(got) != 6 {
			t.Fatalf("unexpected extra fields: %s", r.body)
		}
	}
}

func TestNativeRunFinishSwallowsFailures(t *testing.T) {
	rt := &nativeRunRT{respErr: errors.New("boom")}
	finishNativeRun(nativeRunClient(rt), "tok", "run-9", true)
	if rt.count() != 1 {
		t.Fatalf("requests = %d, want 1", rt.count())
	}
	// Invalid run IDs and tokens must not attempt a request.
	rt2 := &nativeRunRT{body: `{}`}
	finishNativeRun(nativeRunClient(rt2), "tok", "", true)
	finishNativeRun(nativeRunClient(rt2), "", "run-9", true)
	finishNativeRun(nil, "tok", "run-9", true)
	if rt2.count() != 0 {
		t.Fatalf("invalid finish sent %d requests, want 0", rt2.count())
	}
}

func TestNativeRunStartSanitizes429RetryAfter(t *testing.T) {
	rt := &nativeRunRT{status: http.StatusTooManyRequests, body: `{"error":"secret upstream"}`}
	rt.retryAfter = "12"
	_, err := startNativeRun(context.Background(), nativeRunClient(rt), "tok")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests || ae.Code != "rate_limit_exceeded" || ae.RetryAfter != "12" {
		t.Fatalf("err = %v, want 429 rate_limit_exceeded retry-after 12", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaked upstream text: %v", err)
	}
}

func TestNativeRunStartCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rt := &nativeRunRT{body: `{"runId":"run-1"}`}
	_, err := startNativeRun(ctx, nativeRunClient(rt), "tok")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || ae.Code != "request_cancelled" {
		t.Fatalf("err = %v, want 503 request_cancelled", err)
	}
	if rt.count() != 0 {
		t.Fatalf("requests = %d, want 0", rt.count())
	}
}

func TestNativeRunFinishBoundedTimeout(t *testing.T) {
	if nativeRunFinishTimeout != 5*time.Second {
		t.Fatalf("finish timeout = %v, want 5s", nativeRunFinishTimeout)
	}
}
