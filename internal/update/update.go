// Package update checks npm for a newer freebuff-auth release and installs it.
//
// The check is one anonymous GET of {registry}/freebuff-auth/latest at most
// once a day, cached in <home>/cache/update.json. Nothing about accounts is
// sent. The package never imports registry or tokenstore.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

// Package is the npm package name.
const Package = "freebuff-auth"

// DefaultRegistry is the public npm registry.
const DefaultRegistry = "https://registry.npmjs.org"

// CheckInterval is how often the registry is asked.
const CheckInterval = 24 * time.Hour

// NoticeInterval is how often the "update available" notice is shown.
const NoticeInterval = 24 * time.Hour

// RegistryFromEnv returns FREEBUFF_AUTH_REGISTRY_URL, else the public registry.
func RegistryFromEnv(getenv func(string) string) string {
	if v := strings.TrimSpace(getenv("FREEBUFF_AUTH_REGISTRY_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return DefaultRegistry
}

// Latest asks the registry for the version tagged latest.
func Latest(ctx context.Context, registry, userAgent string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(registry, "/")+"/"+Package+"/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry answered %s", resp.Status)
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("reading registry answer: %w", err)
	}
	if _, ok := parse(body.Version); !ok {
		return "", fmt.Errorf("registry returned an invalid version %q", body.Version)
	}
	return body.Version, nil
}

// Newer reports whether candidate is a higher release than current. Versions
// are x.y.z with an optional leading "v"; a pre-release is never newer, and an
// unparseable current (e.g. "dev") never asks to update.
func Newer(candidate, current string) bool {
	c, ok1 := parse(candidate)
	v, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] != v[i] {
			return c[i] > v[i]
		}
	}
	return false
}

// parse reads a plain x.y.z release; pre-release or build suffixes fail.
func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// State is cache/update.json.
type State struct {
	CheckedAt  time.Time `json:"checked_at,omitempty"`
	Latest     string    `json:"latest,omitempty"`
	NotifiedAt time.Time `json:"notified_at,omitempty"`
	// NotifiedFor is the version the last notice was about, so a newer
	// release is announced at once instead of waiting a day.
	NotifiedFor string `json:"notified_for,omitempty"`
}

// StatePath is the cache file for an auth home.
func StatePath(home string) string { return filepath.Join(home, "cache", "update.json") }

// Load reads the cache; a missing or broken file is an empty state.
func Load(home string) State {
	var s State
	data, err := os.ReadFile(StatePath(home))
	if err != nil {
		return s
	}
	_ = json.Unmarshal(data, &s)
	return s
}

// Save writes the cache (0600, atomic).
func Save(home string, s State) error {
	if err := fsx.PrivateDir(filepath.Dir(StatePath(home))); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return fsx.AtomicWrite(StatePath(home), append(data, '\n'))
}

// Due reports whether the registry should be asked again.
func (s State) Due(now time.Time) bool {
	return s.CheckedAt.IsZero() || now.Sub(s.CheckedAt) >= CheckInterval || now.Before(s.CheckedAt)
}

// ShouldNotify reports whether to print the notice for latest now.
func (s State) ShouldNotify(latest string, now time.Time) bool {
	return s.NotifiedFor != latest || s.NotifiedAt.IsZero() || now.Sub(s.NotifiedAt) >= NoticeInterval
}

// NpmPackageDir returns the installed npm package directory when exe is the
// binary bundled in it (<pkg>/vendor/<platform>-<arch>/freebuff-auth[.exe]).
func NpmPackageDir(exe string) (string, bool) {
	vendor := filepath.Dir(filepath.Dir(exe))
	pkg := filepath.Dir(vendor)
	if !strings.EqualFold(filepath.Base(vendor), "vendor") || !strings.EqualFold(filepath.Base(pkg), Package) {
		return "", false
	}
	if !strings.EqualFold(filepath.Base(filepath.Dir(pkg)), "node_modules") {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(pkg, "package.json")); err != nil {
		return "", false
	}
	return pkg, true
}

// Runner runs a command with the given arguments, streaming its output.
type Runner func(name string, args ...string) error

// InstallOptions controls Install.
type InstallOptions struct {
	Exe     string // the running binary
	Version string // version to install
	Npm     string // npm executable
	Run     Runner
	// MoveAside moves the running binary out of the package before npm
	// replaces it. Windows cannot overwrite or delete a running .exe, but it
	// can rename it.
	MoveAside bool
	TempDir   string
}

// ErrNotNpm means the binary was not installed from npm.
var ErrNotNpm = errors.New("this freebuff-auth was not installed from npm")

// Install runs `npm install -g freebuff-auth@<version>`. On failure the moved
// binary is put back so the current install keeps working.
func Install(opts InstallOptions) error {
	if _, ok := NpmPackageDir(opts.Exe); !ok {
		return ErrNotNpm
	}
	if _, ok := parse(opts.Version); !ok {
		return fmt.Errorf("refusing to install invalid version %q", opts.Version)
	}
	moved := ""
	if opts.MoveAside {
		dir := opts.TempDir
		if dir == "" {
			dir = os.TempDir()
		}
		moved = filepath.Join(dir, fmt.Sprintf("freebuff-auth-old-%d%s", os.Getpid(), filepath.Ext(opts.Exe)))
		if err := os.Rename(opts.Exe, moved); err != nil {
			return fmt.Errorf("moving the running binary aside: %w (close other freebuff-auth windows, or run: npm install -g %s@latest)", err, Package)
		}
	}
	err := opts.Run(opts.Npm, "install", "-g", Package+"@"+opts.Version)
	if err != nil && moved != "" {
		if _, statErr := os.Stat(opts.Exe); errors.Is(statErr, fs.ErrNotExist) {
			_ = os.Rename(moved, opts.Exe)
		}
	}
	return err
}

// CleanupOld removes binaries an earlier update moved aside. They are still
// locked while that process runs, so failures are ignored.
func CleanupOld(tempDir string) {
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	matches, _ := filepath.Glob(filepath.Join(tempDir, "freebuff-auth-old-*"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
