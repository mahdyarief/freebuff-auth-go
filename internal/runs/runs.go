package runs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// ensure build constraints are satisfiable on all supported OS builds.
var _ = runtime.GOOS
var _ = fmt.Sprintf
var _ = strconv.Itoa

// RunRecord is a single run session.
type RunRecord struct {
	AccountKey string `json:"account_key"`
	PID        int    `json:"pid"`
	StartedAt  string `json:"started_at"`
	CWD        string `json:"cwd"`
	ArgsHash   string `json:"args_hash,omitempty"`
	ChatID     string `json:"chat_id,omitempty"`
}

func (r RunRecord) Path() string {
	return filepath.Join(r.dir(), fmt.Sprintf("%d.json", r.PID))
}

func (r RunRecord) dir() string { return runDir() }

// runDir is <home>/run, with the home resolved exactly like the registry's.
// Empty only when no home can be resolved (no HOME/USERPROFILE).
func runDir() string {
	root, err := registry.RootFromEnv()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "run")
}

// Store manages run/<pid>.json files.
type Store struct {
	root string
}

// NewStore returns the run store at <home>/run, where <home> is
// FREEBUFF_AUTH_HOME or ~/.config/freebuff-auth (registry.RootFromEnv).
func NewStore() *Store {
	return &Store{root: runDir()}
}

func (s *Store) dir() string { return s.root }

// EnsureRoot creates the run directory (0700) if needed.
func (s *Store) EnsureRoot() error {
	if s.root == "" {
		return fmt.Errorf("cannot resolve the freebuff-auth home: set HOME (or USERPROFILE), or FREEBUFF_AUTH_HOME")
	}
	return ensureRunDir(s.root)
}

func ensureRunDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o700); err != nil {
			return fmt.Errorf("chmod %s: %w", path, err)
		}
	}
	return nil
}

// Start creates a run record and writes run/<pid>.json.
func (s *Store) Start(accKey string, pid int, cwd, argsHash, chatID string) error {
	if err := s.EnsureRoot(); err != nil {
		return err
	}
	r := RunRecord{
		AccountKey: accKey,
		PID:        pid,
		StartedAt:  time.Now().UTC().Format(time.RFC3339),
		CWD:        cwd,
		ArgsHash:   argsHash,
		ChatID:     chatID,
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := filepath.Join(s.root, fmt.Sprintf("%d.json", pid))
	return writeRunFile(path, data)
}

// Stop removes run/<pid>.json.
func (s *Store) Stop(pid int) error {
	path := filepath.Join(s.root, fmt.Sprintf("%d.json", pid))
	return os.Remove(path)
}

// List returns all live run records whose PID is still running.
func (s *Store) List() ([]RunRecord, error) {
	if s.root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []RunRecord
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.root, e.Name()))
		if err != nil {
			continue
		}
		var r RunRecord
		if err := json.Unmarshal(data, &r); err != nil {
			continue
		}
		if !s.isAlive(r.PID) {
			_ = os.Remove(filepath.Join(s.root, e.Name()))
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// RunsForAccount returns run records for a given account key.
func (s *Store) RunsForAccount(accKey string) ([]RunRecord, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var out []RunRecord
	for _, r := range all {
		if r.AccountKey == accKey {
			out = append(out, r)
		}
	}
	return out, nil
}

// RunningAccountKeys returns the set of account keys with live runs.
func (s *Store) RunningAccountKeys() (map[string]bool, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool)
	for _, r := range all {
		m[r.AccountKey] = true
	}
	return m, nil
}

// IsAccountRunning returns whether an account has any live run.
func (s *Store) IsAccountRunning(accKey string) (bool, error) {
	keys, err := s.RunningAccountKeys()
	if err != nil {
		return false, err
	}
	return keys[accKey], nil
}

// isAlive returns true if pid is still alive.
// Dispatch to the OS-specific probe implemented in build-tagged files.
// probeAliveFunc is a seam for tests; production always uses probeAlive.
var probeAliveFunc = probeAlive

func (s *Store) isAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return probeAliveFunc(pid)
}

// writeRunFile atomically writes a run record file.
func writeRunFile(path string, data []byte) error {
	parent := filepath.Dir(path)
	if parent == "" || parent == "." {
		parent = "."
	}
	if err := ensureRunDir(parent); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".tmp-run-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if runtime.GOOS != "windows" {
		_ = f.Chmod(0o600)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ArgsHash returns a stable hash string for freebuff args.
func ArgsHash(args []string) string {
	return fmt.Sprintf("%08x", fnvSum(strings.Join(args, " ")))
}

func fnvSum(s string) uint32 {
	h := uint32(2166136261)
	for _, c := range s {
		h ^= uint32(c)
		h *= 16777619
	}
	return h
}

// ResolveIndex is a re-export for CLI use.
func ResolveIndex(state *registry.State, query string) (int, error) {
	return registry.ResolveIndex(state, query)
}

// AccountNumber returns 1-based account number.
func AccountNumber(state *registry.State, key string) int {
	for i, a := range state.Accounts {
		if a.Key == key {
			return i + 1
		}
	}
	return 0
}

// NameForAccount returns alias if set, else email.
func NameForAccount(a registry.Account) string {
	if a.Alias != "" {
		return a.Alias
	}
	return a.Email
}

// AccountDisplayName returns "name <user_id>" or "email <user_id>".
func AccountDisplayName(a registry.Account) string {
	if a.Alias != "" {
		return fmt.Sprintf("%s <%s>", a.Alias, a.UserID)
	}
	return fmt.Sprintf("%s <%s>", a.Email, a.UserID)
}

// IsNumber returns true if s looks like a row number.
func IsNumber(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0
}
