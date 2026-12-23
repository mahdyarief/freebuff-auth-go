package gateway

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestOwnerActivation(t *testing.T) {
	for _, m := range []string{"model-a", "freebuff-auto"} {
		t.Run(m, func(t *testing.T) {
			f := newNativeSelectionFixture(t, `{"key":"model-a","access":"open","handle":"fixture-private","multiplier":1}`)
			var starts, asks atomic.Int32
			base := f.rt.handler
			f.rt.handler = func(r *http.Request, b []byte) *http.Response {
				if r.URL.Path == "/api/v1/freebuff/session/admission" {
					if r.Method != "POST" || r.URL.Host != "www.codebuff.com" || len(b) > 0 || starts.Add(1) != 1 || asks.Load() != 1 || f.fetches.Load() < 1 {
						t.Error("unsafe admission")
					}
					if m == "model-a" && r.Header.Get("x-freebuff-model") != "fixture-private" {
						t.Error("wrong selection")
					}
					if r.Header.Get("x-freebuff-catalog-protocol") != "1" || (m == "freebuff-auto" && r.Header.Get("x-freebuff-model") != "") {
						t.Error("incorrect catalog protocol or auto model")
					}
					f.session.Store("model-a")
					return nativeChatTestSessionResponse(r, "sess-1", "model-a", time.Now().Add(time.Hour))
				}
				return base(r, b)
			}
			ctx := WithSessionConsent(context.Background(), func(_ context.Context, model string) bool {
				asks.Add(1)
				return true
			})
			f.s.NativeModels(ctx)
			if asks.Load() != 0 || starts.Load() != 0 {
				t.Fatal("admitted on listing")
			}
			for i := 0; i < 2; i++ {
				if e := f.s.Chat(ctx, schedBody(m), func([]byte) error { return nil }); e != nil {
					t.Fatal(e)
				}
			}
			if starts.Load() != 1 || asks.Load() != 1 || f.upstream.Load() != 2 {
				t.Fatalf("starts %v asks %v turns %v", starts.Load(), asks.Load(), f.upstream.Load())
			}
		})
	}
}

func TestOwnerActivationDenied(t *testing.T) {
	f := newNativeSelectionFixture(t, `{"key":"model-a","access":"open","handle":"fixture-private"}`)
	ctx := WithSessionConsent(context.Background(), func(context.Context, string) bool { return false })
	if err := f.s.Chat(ctx, schedBody("model-a"), func([]byte) error { return nil }); err == nil {
		t.Fatal("consent denied")
	}
	for _, r := range f.rt.reqs() {
		if r.method == "POST" {
			t.Fatal("unexpected spend")
		}
	}
	if claims, e := f.s.store().List(); e != nil || len(claims) != 0 {
		t.Fatal("claim retained")
	}
}

func TestAdmissionSelection(t *testing.T) {
	for _, row := range []string{`{"key":"m","access":"open"}`, `{"key":"m","access":"locked","handle":"fake"}`, `{"key":"m","access":"open","handle":"a"},{"key":"m","access":"open","handle":"b"}`} {
		b := []byte(catalogJSON(1, `,"rows":[`+row+`]`))
		if _, _, err := admissionSelection(b, "m"); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
}
