package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestCatalogModelInference(t *testing.T) {
	const key = "m-synthetic"
	f := newNativeSelectionFixture(t, `{"key":"m-synthetic","access":"open","handle":"private-test"}`)
	f.session.Store(key)
	base := f.rt.handler
	sent := 0
	f.rt.handler = func(r *http.Request, b []byte) *http.Response {
		switch r.URL.Path {
		case nativeCatalogPath:
			now := time.Now().UnixMilli()
			return nativeChatTestJSONResponse(200, fmt.Sprintf(`{"protocol":1,"issuedAt":%d,"refreshAt":%d,"fetchId":"fixture","rows":[{"key":"m-synthetic","access":"open","handle":"private-%d"}]}`, now, now+60000, sent))
		case nativeChatPath:
			var payload struct{ Model string }
			if json.Unmarshal(b, &payload) != nil || payload.Model != fmt.Sprintf("private-%d", sent) || r.Header.Get("x-freebuff-catalog-protocol") != "1" || r.Header.Get("x-freebuff-catalog-fetch") != "fixture" {
				t.Error("catalog inference mismatch")
			}
			sent++
		}
		return base(r, b)
	}
	for i := 0; i < 2; i++ {
		if err := f.chat(key); err != nil {
			t.Fatal(err)
		}
	}
	if sent != 2 {
		t.Fatal("expected two independent turns")
	}
}
func TestCatalogInferenceNoHandle(t *testing.T) {
	f := newNativeSelectionFixture(t, `{"key":"m-synthetic","access":"open"}`)
	f.session.Store("m-synthetic")
	if f.chat("m-synthetic") == nil || f.upstream.Load() != 0 {
		t.Fatal("missing handle must block chat")
	}
}

func TestGlyphLegacyInference(t *testing.T) {
	const id = "fixture/glyph-cluster"
	const row = `{"key":"m-glyph","handle":"private-glyph","access":"open","legacyDigests":["0e606cef8e7ced6e"]}`
	for _, rows := range []string{row, row + "," + row, `{"key":"m-glyph","access":"locked","legacyDigests":["0e606cef8e7ced6e"]}`, `{"key":"m-other","access":"open","handle":"wrong"}`} {
		f := newNativeSelectionFixture(t, rows)
		f.session.Store(id)
		err := f.chat(id)
		if rows != row {
			if err == nil || f.upstream.Load() != 0 {
				t.Fatal("invalid mapping allowed")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var payload struct{ Model string }
		if f.upstream.Load() != 1 || json.Unmarshal(<-f.bodies, &payload) != nil || payload.Model != "private-glyph" {
			t.Fatal("wrong Glyph resolution")
		}
	}
}
