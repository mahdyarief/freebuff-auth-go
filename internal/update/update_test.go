package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		cand, cur string
		want      bool
	}{
		{"0.1.3", "0.1.2", true},
		{"0.2.0", "0.1.9", true},
		{"1.0.0", "0.9.9", true},
		{"0.1.2", "0.1.2", false},
		{"0.1.1", "0.1.2", false},
		{"v0.1.10", "0.1.9", true},
		{"0.2.0-beta.1", "0.1.2", false},
		{"0.1.3", "dev", false},
		{"", "0.1.2", false},
	}
	for _, c := range cases {
		if got := Newer(c.cand, c.cur); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.cand, c.cur, got, c.want)
		}
	}
}

func TestLatest(t *testing.T) {
	var gotPath, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotUA = r.URL.Path, r.Header.Get("User-Agent")
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = w.Write([]byte(`{"name":"freebuff-auth","version":"0.1.3"}`))
	}))
	defer srv.Close()

	v, err := Latest(context.Background(), srv.URL, "freebuff-auth/0.1.2")
	if err != nil || v != "0.1.3" {
		t.Fatalf("Latest = %q, %v", v, err)
	}
	if gotPath != "/freebuff-auth/latest" || gotUA != "freebuff-auth/0.1.2" {
		t.Fatalf("request path=%q ua=%q", gotPath, gotUA)
	}
}

func TestLatest_RejectsBadAnswers(t *testing.T) {
	for name, body := range map[string]string{"garbage": "{", "no version": `{}`, "bad version": `{"version":"x"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		if _, err := Latest(context.Background(), srv.URL, ""); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		srv.Close()
	}
}

func TestStateCacheAndThrottle(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s := Load(home)
	if !s.Due(now) {
		t.Fatal("an empty state must be due")
	}
	s.CheckedAt, s.Latest = now, "0.1.3"
	if err := Save(home, s); err != nil {
		t.Fatal(err)
	}
	got := Load(home)
	if got.Latest != "0.1.3" || got.Due(now.Add(time.Hour)) {
		t.Fatalf("cache round trip / throttle wrong: %+v", got)
	}
	if !got.Due(now.Add(25 * time.Hour)) {
		t.Fatal("a day-old check must be due")
	}
	if !got.ShouldNotify("0.1.3", now) {
		t.Fatal("first notice must show")
	}
	got.NotifiedAt, got.NotifiedFor = now, "0.1.3"
	if got.ShouldNotify("0.1.3", now.Add(time.Hour)) {
		t.Fatal("the same notice must not repeat within a day")
	}
	if !got.ShouldNotify("0.1.4", now.Add(time.Hour)) {
		t.Fatal("a newer release must be announced at once")
	}
}

func makeNpmInstall(t *testing.T) (exe string) {
	t.Helper()
	pkg := filepath.Join(t.TempDir(), "node_modules", "freebuff-auth")
	exe = filepath.Join(pkg, "vendor", "win32-x64", "freebuff-auth.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{exe: "old-binary", filepath.Join(pkg, "package.json"): `{"name":"freebuff-auth"}`} {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return exe
}

func TestNpmPackageDir(t *testing.T) {
	exe := makeNpmInstall(t)
	if _, ok := NpmPackageDir(exe); !ok {
		t.Fatal("npm layout not detected")
	}
	if _, ok := NpmPackageDir(filepath.Join(t.TempDir(), "bin", "freebuff-auth.exe")); ok {
		t.Fatal("a plain binary must not count as an npm install")
	}
}

func TestInstall_RunsNpmAndMovesTheBinaryAside(t *testing.T) {
	exe := makeNpmInstall(t)
	tmp := t.TempDir()
	var got []string
	err := Install(InstallOptions{
		Exe: exe, Version: "0.1.3", Npm: "npm", MoveAside: true, TempDir: tmp,
		Run: func(name string, args ...string) error {
			got = append([]string{name}, args...)
			if _, err := os.Stat(exe); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the running binary must be out of the package while npm runs")
			}
			return os.WriteFile(exe, []byte("new-binary"), 0o755) // npm installs the new one
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "npm install -g freebuff-auth@0.1.3" {
		t.Fatalf("npm invoked as %q", got)
	}
	if data, _ := os.ReadFile(exe); string(data) != "new-binary" {
		t.Fatalf("binary after update = %q", data)
	}
	CleanupOld(tmp)
	if left, _ := filepath.Glob(filepath.Join(tmp, "freebuff-auth-old-*")); len(left) != 0 {
		t.Fatalf("old binaries not cleaned up: %v", left)
	}
}

func TestInstall_RestoresTheBinaryWhenNpmFails(t *testing.T) {
	exe := makeNpmInstall(t)
	err := Install(InstallOptions{
		Exe: exe, Version: "0.1.3", Npm: "npm", MoveAside: true, TempDir: t.TempDir(),
		Run: func(string, ...string) error { return errors.New("EACCES") },
	})
	if err == nil {
		t.Fatal("expected the npm error")
	}
	if data, _ := os.ReadFile(exe); string(data) != "old-binary" {
		t.Fatalf("the old binary must be restored, got %q", data)
	}
}

func TestInstall_RefusesNonNpmAndBadVersions(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "freebuff-auth.exe")
	if err := Install(InstallOptions{Exe: plain, Version: "0.1.3", Run: func(string, ...string) error { return nil }}); !errors.Is(err, ErrNotNpm) {
		t.Fatalf("want ErrNotNpm, got %v", err)
	}
	exe := makeNpmInstall(t)
	if err := Install(InstallOptions{Exe: exe, Version: "0.1.3; rm -rf /", Run: func(string, ...string) error { return nil }}); err == nil {
		t.Fatal("an invalid version must be refused")
	}
}
