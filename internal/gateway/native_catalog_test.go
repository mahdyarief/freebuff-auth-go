package gateway

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// catalogFixture builds a valid v1 catalog body. issuedAt/refreshAt are Unix ms;
// the fixture clock is far in the future so refreshAt is never stale.
const catalogFixtureNow = int64(1_800_000_000_000)

func catalogJSON(protocol int, extra string) string {
	return `{"protocol":` + strconv.Itoa(protocol) + `,"version":"v-42","issuedAt":` +
		strconv.FormatInt(catalogFixtureNow, 10) + `,"refreshAt":` +
		strconv.FormatInt(catalogFixtureNow+3_600_000, 10) + extra + `}`
}

func TestParseCatalog_OpenReleasedOnlyAndKeyNotHandle(t *testing.T) {
	body := []byte(catalogJSON(1, `,"rows":[`+
		`{"key":"model-a","handle":"fbm1.aaaaaaaaaaaaaaaa","access":"open"},`+
		`{"key":"model-b","handle":"fbm1.bbbbbbbbbbbbbbbb","access":"locked"},`+
		`{"key":"fbm1.leakedhandle","access":"open"},`+
		`{"key":"model-c","access":"open","opensAt":`+strconv.FormatInt(catalogFixtureNow+1, 10)+`},`+
		`{"key":"model-d","access":"open","opensAt":`+strconv.FormatInt(catalogFixtureNow-1, 10)+`},`+
		`{"key":"has space","access":"open"},`+
		`{"key":"","access":"open"}`+
		`]`))
	got := parseCatalog(body, catalogFixtureNow)
	if got == nil {
		t.Fatal("expected a catalog map")
	}
	want := map[string]bool{"model-a": true, "model-d": true}
	if len(got) != len(want) {
		t.Fatalf("keys = %v, want %v", keysOf(got), want)
	}
	for k := range want {
		if _, ok := got[k]; !ok {
			t.Fatalf("missing %q in %v", k, keysOf(got))
		}
	}
	for k := range got {
		if strings.HasPrefix(k, "fbm1.") {
			t.Fatalf("handle leaked as key: %q", k)
		}
	}
}

func TestParseCatalogEntries_ListsAllWithNamesAndState(t *testing.T) {
	body := []byte(catalogJSON(1, `,"rows":[`+
		`{"key":"m-b","displayName":"Bravo","access":"open"},`+
		`{"key":"m-a","access":"locked"},`+
		`{"key":"fbm1.leaked","displayName":"x","access":"open"},`+
		`{"key":"m-c","displayName":" Charlie ","access":"open","opensAt":`+strconv.FormatInt(catalogFixtureNow+1, 10)+`}`+
		`]`))
	got := parseCatalogEntries(body, catalogFixtureNow)
	if len(got) != 2 {
		t.Fatalf("entries = %#v, want 2", got)
	}
	if got[0].Key != "m-a" || got[1].Key != "m-b" {
		t.Fatalf("not sorted by key: %#v", got)
	}
	if got[0].Open || got[0].Name != "m-a" || got[0].Access != "locked" {
		t.Fatalf("locked row wrong: %#v", got[0])
	}
	if !got[1].Open || got[1].Name != "Bravo" || got[1].Access != "open" {
		t.Fatalf("open row wrong: %#v", got[1])
	}
	if parseCatalogEntries(body, catalogFixtureNow+3_600_001) != nil {
		t.Fatal("stale catalog must return nil")
	}
}

func TestParseCatalog_RejectsProtocolMismatchAndMissingTimes(t *testing.T) {
	cases := map[string]string{
		"protocol-2":   `{"protocol":2,"version":"v","issuedAt":1,"refreshAt":2,"rows":[]}`,
		"no-issuedAt":  `{"protocol":1,"version":"v","refreshAt":2,"rows":[]}`,
		"no-refreshAt": `{"protocol":1,"version":"v","issuedAt":1,"rows":[]}`,
		"bad-json":     `{`,
		"protocol-str": `{"protocol":"1","version":"v","issuedAt":1,"refreshAt":2,"rows":[]}`,
	}
	for name, body := range cases {
		if got := parseCatalog([]byte(body), catalogFixtureNow); got != nil {
			t.Errorf("%s: expected nil, got %v", name, got)
		}
	}
}

func TestParseCatalog_RejectsStaleRefresh(t *testing.T) {
	body := []byte(catalogJSON(1, `,"rows":[{"key":"m","access":"open"}]`))
	if got := parseCatalog(body, catalogFixtureNow+3_600_001); got != nil {
		t.Fatalf("stale refreshAt must return nil, got %v", got)
	}
	if got := parseCatalog(body, catalogFixtureNow); got == nil || len(got) != 1 {
		t.Fatalf("fresh catalog must parse, got %v", got)
	}
}

func TestParseCatalog_HideModelPickerListsOnlyReleasedOpenRows(t *testing.T) {
	body := []byte(catalogJSON(1, `,"hideModelPicker":true,"rows":[{"key":"m","access":"open"},{"key":"x","access":"locked"},{"key":"y","access":"open","opensAt":9999999999999}]`))
	got := parseCatalog(body, catalogFixtureNow)
	if _, ok := got["m"]; !ok || len(got) != 1 {
		t.Fatalf("hideModelPicker must retain only released open models, got %v", got)
	}
}

func TestFetchCatalog_RequestShapeNoRedirectAndBound(t *testing.T) {
	var calls int32
	var sawProtocol, sawAuth, sawPath bool
	client := nativeClient(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		if r.URL.Scheme != "https" || r.URL.Host != "www.codebuff.com" || r.URL.Path != "/api/v1/freebuff/models" {
			t.Errorf("unexpected URL %s", r.URL.String())
		}
		sawPath = true
		if r.Header.Get("x-freebuff-catalog-protocol") == "1" {
			sawProtocol = true
		}
		if r.Header.Get("Authorization") == "Bearer tok" {
			sawAuth = true
		}
		for _, h := range []string{"x-freebuff-catalog-fetch", "x-freebuff-model", "x-freebuff-takeover-instance-id", "x-freebuff-wallet-spend-limit"} {
			if r.Header.Get(h) != "" {
				t.Errorf("unexpected spoofed header %s=%q", h, r.Header.Get(h))
			}
		}
		return nativeResp(200, catalogJSON(1, `,"rows":[{"key":"model-a","access":"open"}]`), nil), nil
	})
	nativeCatalogNowPrev := nativeCatalogNow
	nativeCatalogNow = func() time.Time { return time.UnixMilli(catalogFixtureNow) }
	t.Cleanup(func() { nativeCatalogNow = nativeCatalogNowPrev })

	got := fetchCatalog(context.Background(), client, "tok")
	if !sawPath || !sawProtocol || !sawAuth {
		t.Fatalf("shape: path=%v protocol=%v auth=%v", sawPath, sawProtocol, sawAuth)
	}
	if got == nil || len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	if _, ok := got["model-a"]; !ok {
		t.Fatalf("missing model-a: %v", got)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}

	// Redirect must not be followed.
	var redirects int32
	redir := nativeClient(func(*http.Request) (*http.Response, error) {
		atomic.AddInt32(&redirects, 1)
		return nativeResp(302, ``, map[string]string{"Location": "https://evil.invalid/x"}), nil
	})
	if got := fetchCatalog(context.Background(), redir, "tok"); got != nil {
		t.Fatalf("redirect must fail, got %v", got)
	}
	if redirects != 1 {
		t.Fatalf("redirect followed: calls=%d", redirects)
	}
}

func TestFetchCatalog_Non200AndEmptyTokenReturnNil(t *testing.T) {
	client := nativeClient(func(*http.Request) (*http.Response, error) {
		return nativeResp(500, `{}`, nil), nil
	})
	if got := fetchCatalog(context.Background(), client, "tok"); got != nil {
		t.Fatalf("500 should return nil, got %v", got)
	}
	var zero int32
	never := nativeClient(func(*http.Request) (*http.Response, error) {
		atomic.AddInt32(&zero, 1)
		return nativeResp(200, catalogJSON(1, `,"rows":[]`), nil), nil
	})
	if got := fetchCatalog(context.Background(), never, "  "); got != nil {
		t.Fatalf("empty token should return nil, got %v", got)
	}
	if zero != 0 {
		t.Fatalf("empty token made a request")
	}
}

func TestNativeModels_RequiresNativeAndPinsActive(t *testing.T) {
	// Non-native scheduler reports not_found without network.
	plain := newCLIScheduler(schedSetupHome(t), nil, false)
	if _, _, err := plain.nativeModels(context.Background()); err == nil {
		t.Fatal("non-native scheduler must fail")
	} else {
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != "not_found" {
			t.Fatalf("got %v", err)
		}
	}

	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	s := NewNativeScheduler(home, func(context.Context, []byte, func([]byte) error) error { return nil })

	prev := nativeHTTPClientFactory
	nativeHTTPClientFactory = func() (*http.Client, error) {
		return nativeClient(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v1/freebuff/models":
				return nativeResp(200, catalogJSON(1, `,"rows":[{"key":"model-a","access":"open"}]`), nil), nil
			case "/api/v1/freebuff/session":
				if r.Header.Get("Authorization") != "Bearer tok" {
					t.Errorf("session probe used wrong token %q", r.Header.Get("Authorization"))
				}
				return nativeResp(404, ``, nil), nil
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
				return nativeResp(500, `{}`, nil), nil
			}
		}), nil
	}
	prevNow := nativeCatalogNow
	nativeCatalogNow = func() time.Time { return time.UnixMilli(catalogFixtureNow) }
	t.Cleanup(func() {
		nativeHTTPClientFactory = prev
		nativeCatalogNow = prevNow
	})

	models, active, err := s.nativeModels(context.Background())
	if err == nil {
		t.Fatal("no active session must surface no_active_session")
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "no_active_session" {
		t.Fatalf("got %v", err)
	}
	if active != "" {
		t.Fatalf("active = %q", active)
	}
	if _, ok := models["model-a"]; !ok {
		t.Fatalf("catalog keys missing despite probe error: %v", models)
	}
}

func TestNativeModels_CatalogUnavailablePreservesNil(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	s := NewNativeScheduler(home, func(context.Context, []byte, func([]byte) error) error { return nil })

	prev := nativeHTTPClientFactory
	nativeHTTPClientFactory = func() (*http.Client, error) {
		return nativeClient(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v1/freebuff/models":
				return nativeResp(500, `{}`, nil), nil
			case "/api/v1/freebuff/session":
				return nativeResp(404, ``, nil), nil
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
				return nativeResp(500, `{}`, nil), nil
			}
		}), nil
	}
	t.Cleanup(func() { nativeHTTPClientFactory = prev })

	models, active, err := s.nativeModels(context.Background())
	if err == nil {
		t.Fatal("no active session must fail")
	}
	if models != nil {
		t.Fatalf("unavailable catalog must stay nil, got %v", models)
	}
	if active != "" {
		t.Fatalf("active = %q", active)
	}
	pub, _ := s.NativeModels(context.Background())
	if pub != nil {
		t.Fatalf("NativeModels must keep nil catalog, got %v", pub)
	}
}

func keysOf(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
