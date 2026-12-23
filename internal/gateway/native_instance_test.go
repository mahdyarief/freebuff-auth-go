package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeInstanceForPersistsPerAccount(t *testing.T) {
	home := t.TempDir()
	first := nativeInstanceFor(home, "acct-a")
	if !nativeValidInstance(first) {
		t.Fatalf("instance = %q, want a cli: instance", first)
	}
	// A later call (as a new process would) resumes the saved instance.
	again := nativeInstanceFor(home, "acct-a")
	if again != first {
		t.Fatalf("second call = %q, want persisted %q", again, first)
	}
	other := nativeInstanceFor(home, "acct-b")
	if other == first || !nativeValidInstance(other) {
		t.Fatalf("other account instance = %q, want a distinct cli: instance", other)
	}

	raw, err := os.ReadFile(filepath.Join(home, nativeInstanceFile))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]string
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved["acct-a"] != first || saved["acct-b"] != other {
		t.Fatalf("saved = %v, want acct-a=%s acct-b=%s", saved, first, other)
	}
}

func TestNativeInstanceForReplacesInvalidValue(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, nativeInstanceFile)
	if err := os.WriteFile(path, []byte(`{"acct":"not-an-instance"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := nativeInstanceFor(home, "acct")
	if !nativeValidInstance(got) {
		t.Fatalf("instance = %q, want a cli: instance", got)
	}
	if got == "not-an-instance" {
		t.Fatal("invalid persisted instance reused")
	}
}

func TestNativeChatUsesPersistedInstance(t *testing.T) {
	home, key := nativeChatTestAccount(t, "token-inst")
	if err := os.WriteFile(filepath.Join(home, nativeInstanceFile),
		[]byte(`{"`+key+`":"cli:persisted-instance"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(30 * time.Minute)
	rt := &nativeChatTestRT{handler: func(req *http.Request, body []byte) *http.Response {
		if got := req.Header.Get("x-freebuff-instance-id"); got != "cli:persisted-instance" {
			t.Errorf("%s %s instance = %q, want persisted", req.Method, req.URL.Path, got)
		}
		switch {
		case req.Method == http.MethodGet:
			return nativeChatTestSessionResponse(req, "", "fixture-bare", expires)
		case req.Method == http.MethodPost && req.URL.Path == nativeChatPath:
			return nativeChatTestJSONResponse(http.StatusOK,
				`{"choices":[{"message":{"content":"ok"}}]}`)
		}
		t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
		return nil
	}}
	nativeChatTestUseClient(t, rt)
	chat, _, err := NewNativeProvider(home)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"freebuff-auto","messages":[{"role":"user","content":"hi"}]}`
	if err := chat(nativeChatTestCtx(home, key, nil), []byte(body), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
