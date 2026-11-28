package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeRegistry answers GET /freebuff-auth/latest with version and counts calls.
func fakeRegistry(t *testing.T, version string) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/freebuff-auth/latest" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		atomic.AddInt32(&hits, 1)
		_ = json.NewEncoder(w).Encode(map[string]string{"name": "freebuff-auth", "version": version})
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestUpdate_NoticeOncePerDayAndNeverInJSON(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-42", "rich")
	srv, hits := fakeRegistry(t, "9.9.9")
	t.Setenv("FREEBUFF_AUTH_REGISTRY_URL", srv.URL)
	t.Setenv("FREEBUFF_AUTH_TEST_VERSION", "0.1.2")
	t.Setenv("FREEBUFF_AUTH_TEST_TTY", "1")

	out := e.mustRun("list", "--no-credits")
	if !strings.Contains(out, "freebuff-auth 9.9.9 is available") || !strings.Contains(out, "freebuff-auth update") {
		t.Fatalf("first command should announce the release:\n%s", out)
	}
	if out := e.mustRun("list", "--no-credits"); strings.Contains(out, "is available") {
		t.Fatalf("the notice must not repeat within a day:\n%s", out)
	}
	if out := e.mustRun("--json", "list", "--no-credits"); strings.Contains(out, "is available") {
		t.Fatalf("--json output must never carry the notice:\n%s", out)
	}
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Fatalf("the registry must be asked once a day, got %d requests", n)
	}
}

func TestUpdate_NoNoticeWhenCurrentOrDisabled(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-42", "rich")
	srv, hits := fakeRegistry(t, "0.1.2")
	t.Setenv("FREEBUFF_AUTH_REGISTRY_URL", srv.URL)
	t.Setenv("FREEBUFF_AUTH_TEST_VERSION", "0.1.2")
	t.Setenv("FREEBUFF_AUTH_TEST_TTY", "1")

	if out := e.mustRun("list", "--no-credits"); strings.Contains(out, "is available") {
		t.Fatalf("no notice when already on the latest release:\n%s", out)
	}

	e2 := newEnv(t)
	e2.addProfile("user-42", "rich")
	t.Setenv("FREEBUFF_AUTH_NO_UPDATE_CHECK", "1")
	before := atomic.LoadInt32(hits)
	e2.mustRun("list", "--no-credits")
	if atomic.LoadInt32(hits) != before {
		t.Fatal("FREEBUFF_AUTH_NO_UPDATE_CHECK must stop the registry request")
	}
}

func TestUpdate_CheckAutoAndNonNpmInstall(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-42", "rich")
	srv, _ := fakeRegistry(t, "9.9.9")
	t.Setenv("FREEBUFF_AUTH_REGISTRY_URL", srv.URL)
	t.Setenv("FREEBUFF_AUTH_TEST_VERSION", "0.1.2")

	if out := e.mustRun("update", "--check"); !strings.Contains(out, "9.9.9 is available") {
		t.Fatalf("update --check:\n%s", out)
	}

	// The e2e binary is not inside an npm package: update explains instead of
	// touching npm.
	out := e.mustRun("update")
	if !strings.Contains(out, "not installed from npm") || !strings.Contains(out, "npm install -g freebuff-auth@latest") {
		t.Fatalf("update on a non-npm install:\n%s", out)
	}

	autoSetting := func() bool {
		t.Helper()
		var cfg struct {
			Update struct {
				Auto bool `json:"auto"`
			} `json:"update"`
		}
		data, err := os.ReadFile(filepath.Join(e.home, "config.json"))
		if err != nil || json.Unmarshal(data, &cfg) != nil {
			t.Fatalf("reading config.json: %s (%v)", data, err)
		}
		return cfg.Update.Auto
	}
	e.mustRun("update", "--auto", "on")
	if !autoSetting() {
		t.Fatal("update --auto on must persist")
	}
	e.mustRun("update", "--auto", "off")
	if autoSetting() {
		t.Fatal("update --auto off must persist")
	}
	if _, err := e.run("update", "--auto", "maybe"); err == nil {
		t.Fatal("an invalid --auto value must be refused")
	}

	t.Setenv("FREEBUFF_AUTH_TEST_VERSION", "9.9.9")
	if out := e.mustRun("update"); !strings.Contains(out, "is the latest release") {
		t.Fatalf("update when current:\n%s", out)
	}
}
