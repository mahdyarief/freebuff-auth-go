package fakeapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestServer_FixturesAndRecording(t *testing.T) {
	srv := New()
	defer srv.Close()
	srv.SetBalance("fake-token-1", 42)

	req, err := http.NewRequest(http.MethodGet, srv.URL()+"/api/v1/freebuff/session", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fake-token-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 recorded request, got %d", len(reqs))
	}
	if reqs[0].Path != "/api/v1/freebuff/session" || reqs[0].Method != http.MethodGet {
		t.Fatalf("unexpected record: %+v", reqs[0])
	}
	if strings.Contains(reqs[0].Query, "fake-token-1") {
		t.Fatal("token must not be in the query string")
	}
}

func TestServer_UnknownTokenIs401(t *testing.T) {
	srv := New()
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL()+"/api/v1/freebuff/session", nil)
	req.Header.Set("Authorization", "Bearer nope")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}

func TestServer_NonGetIs404(t *testing.T) {
	srv := New()
	defer srv.Close()
	srv.SetBalance("fake-token-1", 1)

	resp, err := http.Post(srv.URL()+"/api/v1/freebuff/session", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for POST, got %d", resp.StatusCode)
	}
}
