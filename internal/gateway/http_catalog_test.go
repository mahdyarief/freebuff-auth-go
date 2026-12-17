package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/gateway"
)

type httpCatItem struct {
	ID                  string   `json:"id"`
	Active              bool     `json:"active"`
	FreebucksMultiplier *float64 `json:"freebucks_multiplier"`
}

func httpCatGet(t *testing.T, h http.Handler) []httpCatItem {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodGet, httpTBaseURL+"/v1/models", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("models status = %d body=%s", rec.Code, rec.Body.String())
	}
	var list struct {
		Data []httpCatItem `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("models body invalid: %v", err)
	}
	return list.Data
}

func TestHTTPCatalogModelsSortedAndActive(t *testing.T) {
	called := false
	catalog := func(context.Context) (map[string]float64, string) {
		return map[string]float64{"zeta/model": 0, "alpha/model": 3, "bad model": 1}, "mid/model"
	}
	h := gateway.NewHandler("", []string{"vendor/name"}, httpTNoopChat(t, &called), catalog)
	data := httpCatGet(t, h)
	if len(data) != 5 {
		t.Fatalf("got %d models: %+v", len(data), data)
	}
	if data[0].ID != "freebuff-auto" {
		t.Fatalf("first model = %q, want freebuff-auto", data[0].ID)
	}
	want := []string{"alpha/model", "mid/model", "vendor/name", "zeta/model"}
	for i, id := range want {
		if data[i+1].ID != id {
			t.Fatalf("model[%d] = %q, want %q (all=%+v)", i+1, data[i+1].ID, id, data)
		}
	}
	byID := map[string]httpCatItem{}
	for _, item := range data {
		byID[item.ID] = item
	}
	if byID["alpha/model"].FreebucksMultiplier == nil || *byID["alpha/model"].FreebucksMultiplier != 3 {
		t.Fatalf("alpha multiplier = %v, want 3", byID["alpha/model"].FreebucksMultiplier)
	}
	if byID["zeta/model"].FreebucksMultiplier != nil {
		t.Fatalf("unknown multiplier must be omitted: %+v", byID["zeta/model"])
	}
	if !byID["mid/model"].Active {
		t.Fatalf("active model not flagged: %+v", byID["mid/model"])
	}
	if byID["freebuff-auto"].Active || byID["alpha/model"].Active {
		t.Fatalf("only active model flagged: %+v", data)
	}
}

func TestHTTPCatalogUnavailableStillListsActive(t *testing.T) {
	called := false
	catalog := func(context.Context) (map[string]float64, string) {
		return nil, "solo-model"
	}
	h := gateway.NewHandler("", nil, httpTNoopChat(t, &called), catalog)
	data := httpCatGet(t, h)
	if len(data) != 2 || data[0].ID != "freebuff-auto" || data[1].ID != "solo-model" || !data[1].Active {
		t.Fatalf("unexpected models with unavailable catalog: %+v", data)
	}
}

func TestHTTPChatAcceptsCatalogAndActiveModels(t *testing.T) {
	catalog := func(context.Context) (map[string]float64, string) {
		return map[string]float64{"alpha/model": 3}, "active/model"
	}
	for _, model := range []string{"alpha/model", "active/model"} {
		var got string
		h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
			got = string(body)
			return emit([]byte(`{"id":"r1"}`))
		}, catalog)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
			`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d body=%s", model, rec.Code, rec.Body.String())
		}
		if !strings.Contains(got, model) {
			t.Fatalf("%s: upstream body did not carry model: %s", model, got)
		}
	}
	h := gateway.NewHandler("", nil, httpTNoopChat(t, nil), catalog)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"other/model","messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unlisted model: status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHTTPChatCatalogUnavailableIs503(t *testing.T) {
	catalog := func(context.Context) (map[string]float64, string) {
		return nil, ""
	}
	called := false
	h := gateway.NewHandler("", nil, httpTNoopChat(t, &called), catalog)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"alpha/model","messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	code, _, _ := httpTDecodeError(t, rec.Body.Bytes())
	if code != "catalog_unavailable" {
		t.Fatalf("code = %q", code)
	}
	if called {
		t.Fatal("catalog-unavailable request must not reach upstream")
	}
}

func TestHTTPChatCatalogUnavailableKeepsActiveFallback(t *testing.T) {
	catalog := func(context.Context) (map[string]float64, string) {
		return nil, "active/model"
	}
	var got string
	h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		got = string(body)
		return emit([]byte(`{"id":"r1"}`))
	}, catalog)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions",
		`{"model":"active/model","messages":[{"role":"user","content":"hi"}]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(got, "active/model") {
		t.Fatalf("upstream body missing model: %s", got)
	}
}

func TestHTTPModelsCacheCoalescesAndSkipsUnavailable(t *testing.T) {
	var calls int
	dyn := map[string]float64{"alpha/model": 0}
	active := "mid/model"
	catalog := func(context.Context) (map[string]float64, string) {
		calls++
		return dyn, active
	}
	h := gateway.NewHandler("", nil, httpTNoopChat(t, nil), catalog)
	httpCatGet(t, h)
	httpCatGet(t, h)
	if calls != 1 {
		t.Fatalf("catalog calls = %d, want 1 within cache window", calls)
	}

	var nilCalls int
	nilCatalog := func(context.Context) (map[string]float64, string) {
		nilCalls++
		return nil, ""
	}
	hn := gateway.NewHandler("", nil, httpTNoopChat(t, nil), nilCatalog)
	httpCatGet(t, hn)
	httpCatGet(t, hn)
	if nilCalls != 2 {
		t.Fatalf("unavailable catalog cached: calls = %d", nilCalls)
	}
}

func TestHTTPErrorMessagesSessionStartAndModelMismatch(t *testing.T) {
	cases := []struct {
		err     *gateway.APIError
		status  int
		code    string
		message string
	}{
		{
			err:     &gateway.APIError{Status: 409, Code: "session_start_required"},
			status:  http.StatusConflict,
			code:    "session_start_required",
			message: "Start the official Freebuff CLI with the chosen model, then resend the message.",
		},
		{
			err:     &gateway.APIError{Status: 400, Code: "model_mismatch"},
			status:  http.StatusBadRequest,
			code:    "model_mismatch",
			message: "does not match the active session model",
		},
	}
	for _, tc := range cases {
		h := gateway.NewHandler("", nil, func(ctx context.Context, body []byte, emit func([]byte) error) error {
			return tc.err
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httpTRequest(http.MethodPost, httpTBaseURL+"/v1/chat/completions", httpTValid))
		if rec.Code != tc.status {
			t.Fatalf("%s: status = %d, want %d", tc.code, rec.Code, tc.status)
		}
		code, _, _ := httpTDecodeError(t, rec.Body.Bytes())
		if code != tc.code {
			t.Fatalf("code = %q, want %q", code, tc.code)
		}
		if !strings.Contains(rec.Body.String(), tc.message) {
			t.Fatalf("%s: body missing %q: %s", tc.code, tc.message, rec.Body.String())
		}
	}
}
