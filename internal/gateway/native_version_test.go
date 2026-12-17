package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseSemver(t *testing.T) {
	cases := map[string]string{
		"0.2.38\n":                  "0.2.38",
		"v1.2.3\n":                  "1.2.3",
		"freebuff 1.2.3-beta.1+b\n": "1.2.3-beta.1+b",
		"1.2":                       "",
		"version abc":               "",
		"":                          "",
		"1.2.3.4":                   "",
		"1.2.3 junk 2.0.0":          "1.2.3",
	}
	for in, want := range cases {
		if got := parseSemver(in); got != want {
			t.Errorf("parseSemver(%q) = %q, want %q", in, got, want)
		}
	}
}

func healthField(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8317/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("health body not JSON: %v", err)
	}
	return body
}

func TestHealthLocalCLIVersionNativeOnlyAndStartupResolved(t *testing.T) {
	calls := 0
	orig := localCLIVersionResolver
	localCLIVersionResolver = func() string { calls++; return "1.9.0" }
	defer func() { localCLIVersionResolver = orig }()

	native := NewHandler("", nil, func(context.Context, []byte, func([]byte) error) error { return nil },
		func(ctx context.Context) (map[string]float64, string) { return map[string]float64{}, "" })
	if calls != 1 {
		t.Fatalf("resolver calls after NewHandler = %d, want 1", calls)
	}
	for i := 0; i < 3; i++ {
		body := healthField(t, native)
		if body["local_cli_version"] != "1.9.0" {
			t.Fatalf("native health = %v", body)
		}
	}
	if calls != 1 {
		t.Fatalf("resolver called per request: %d", calls)
	}

	external := NewHandler("", nil, func(context.Context, []byte, func([]byte) error) error { return nil })
	if got := healthField(t, external); got["local_cli_version"] != nil {
		t.Fatalf("external health must omit local_cli_version: %v", got)
	}
	if calls != 1 {
		t.Fatalf("external resolver calls = %d, want 1", calls)
	}
}

func TestHealthOmitsLocalCLIVersionWhenResolverEmpty(t *testing.T) {
	orig := localCLIVersionResolver
	localCLIVersionResolver = func() string { return "" }
	defer func() { localCLIVersionResolver = orig }()

	h := NewHandler("", nil, func(context.Context, []byte, func([]byte) error) error { return nil },
		func(ctx context.Context) (map[string]float64, string) { return map[string]float64{}, "" })
	body := healthField(t, h)
	if _, ok := body["local_cli_version"]; ok {
		t.Fatalf("health contains empty local_cli_version: %v", body)
	}
	if body["status"] != "ok" {
		t.Fatalf("status = %v", body["status"])
	}
}
