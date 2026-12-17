package runs

import (
	"crypto/rand"
	"encoding/hex"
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

// Session owners. Legacy records without an owner are treated as externally
// owned (a CLI session or a user-started run) and are never taken over.
const (
	OwnerCLI     = "cli"
	OwnerGateway = "gateway"
	StateWorking = "working"
	StateIdle    = "idle"
	StateUnknown = "unknown"
	StateExpired = "expired"
	Quarantined  = "quarantined"
)

// RunRecord is a single run session. One PID can own several gateway sessions;
// gateway claims use <pid>-<session_id>.json so they never overwrite each
// other, while CLI runs keep the legacy <pid>.json name.
type RunRecord struct {
	AccountKey string `json:"account_key"`
	PID        int    `json:"pid"`
	StartedAt  string `json:"started_at"`
	CWD        string `json:"cwd"`
	ArgsHash   string `json:"args_hash,omitempty"`
	ChatID     string `json:"chat_id,omitempty"`
	Owner      string `json:"owner,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	Model      string `json:"model,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	State      string `json:"state,omitempty"`
}

func (r RunRecord) Path() string {
	return filepath.Join(r.dir(), recordFileName(r))
}

// recordFileName selects the claim file name. Gateway claims with a session id
// get their own file so one gateway PID can hold several sessions.
func recordFileName(r RunRecord) string {
	if r.Owner == OwnerGateway && r.SessionID != "" {
		return fmt.Sprintf("%d-%s.json", r.PID, safeSessionID(r.SessionID))
	}
	return fmt.Sprintf("%d.json", r.PID)
}

func safeSessionID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "session"
	}
	return b.String()
}

// NewSessionID returns a unique, URL/file-safe session identifier.
func NewSessionID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("s-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// IsGateway reports whether the record is a gateway-owned claim.
func (r RunRecord) IsGateway() bool { return r.Owner == OwnerGateway }

// IsExternallyOwned reports whether the record is legacy or non-gateway owned.
func (r RunRecord) IsExternallyOwned() bool { return r.Owner != OwnerGateway }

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

// NewStoreAt returns the run store rooted at an explicit auth home. It lets
// the gateway scheduler use the home passed to it instead of the process env.
func NewStoreAt(home string) *Store {
	if home == "" {
		return &Store{}
	}
	return &Store{root: filepath.Join(home, "run")}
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

// Start creates a run record and writes run/<pid>.json. If an earlier claim
// for the same CLI PID exists (run auto claims the account before runAccount
// records the details), its owner and session id are preserved.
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
	if prev, ok := s.readFile(filepath.Join(s.root, fmt.Sprintf("%d.json", pid))); ok {
		if r.Owner == "" {
			r.Owner = prev.Owner
		}
		if r.SessionID == "" {
			r.SessionID = prev.SessionID
		}
		if r.Model == "" {
			r.Model = prev.Model
		}
		if r.ExpiresAt == "" {
			r.ExpiresAt = prev.ExpiresAt
		}
		if r.State == "" {
			r.State = prev.State
		}
	}
	return s.writeRecord(r)
}

// Claim persists a claim record (owner, account, process, session id) before
// any lock is released. It is the shared write used by run auto and gateway.
func (s *Store) Claim(rec RunRecord) error {
	if err := s.EnsureRoot(); err != nil {
		return err
	}
	if rec.PID <= 0 {
		return fmt.Errorf("claim requires a positive pid")
	}
	if rec.SessionID == "" {
		rec.SessionID = NewSessionID()
	}
	if rec.StartedAt == "" {
		rec.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return s.writeRecord(rec)
}

// Update rewrites an existing claim record atomically.
func (s *Store) Update(rec RunRecord) error {
	if err := s.EnsureRoot(); err != nil {
		return err
	}
	return s.writeRecord(rec)
}

// Release removes one claim record.
func (s *Store) Release(rec RunRecord) error {
	err := os.Remove(filepath.Join(s.root, recordFileName(rec)))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *Store) writeRecord(rec RunRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeRunFile(filepath.Join(s.root, recordFileName(rec)), data)
}

func (s *Store) readFile(path string) (RunRecord, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RunRecord{}, false
	}
	var r RunRecord
	if err := json.Unmarshal(data, &r); err != nil {
		return RunRecord{}, false
	}
	return r, true
}

// Stop removes run/<pid>.json. Gateway session claims use their own files and
// are removed with Release/StopSession.
func (s *Store) Stop(pid int) error {
	path := filepath.Join(s.root, fmt.Sprintf("%d.json", pid))
	return os.Remove(path)
}

// StopSession removes one gateway claim file.
func (s *Store) StopSession(pid int, sessionID string) error {
	path := filepath.Join(s.root, recordFileName(RunRecord{Owner: OwnerGateway, PID: pid, SessionID: sessionID}))
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Quarantine marks a claim as uncertain so it is never reused. The record is
// kept (with State=quarantined) for operator visibility and later reconciliation.
func (s *Store) Quarantine(rec RunRecord) error {
	rec.State = Quarantined
	return s.Update(rec)
}

// HasUncertainClaims reports claim files that cannot be attributed to an
// account: unreadable/corrupt JSON and files moved aside as .quarantine. These
// must block admission (fail closed) rather than be ignored.
func (s *Store) HasUncertainClaims() bool {
	if s.root == "" {
		return false
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		// Fail closed: a missing run dir has no claims, but any other read
		// failure (e.g. root is a file) may hide one.
		if !os.IsNotExist(err) {
			return true
		}
		// Windows can report "not found" when enumerating a regular file.
		_, statErr := os.Lstat(s.root)
		return !os.IsNotExist(statErr)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".quarantine") {
			return true
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.root, name))
		if err != nil {
			return true
		}
		var r RunRecord
		if err := json.Unmarshal(data, &r); err != nil {
			return true
		}
	}
	return false
}

// ReconcileResult reports what a reconciliation changed.
type ReconcileResult struct {
	Released    []RunRecord
	Quarantined []RunRecord
}

// Reconcile releases proven stale claims (dead process) once, and moves
// unreadable claim files to a quarantine suffix instead of silently reusing
// them. Live uncertain gateway claims are reported as quarantined but left for
// the scheduler's recovery rules.
func (s *Store) Reconcile() (ReconcileResult, error) {
	var res ReconcileResult
	if s.root == "" {
		return res, nil
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return res, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.root, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var r RunRecord
		if err := json.Unmarshal(data, &r); err != nil {
			qpath := path + ".quarantine"
			if os.Rename(path, qpath) == nil {
				res.Quarantined = append(res.Quarantined, RunRecord{SessionID: e.Name(), State: Quarantined})
			}
			continue
		}
		if !s.isAlive(r.PID) {
			if os.Remove(path) == nil {
				res.Released = append(res.Released, r)
			}
			continue
		}
		if r.State == Quarantined {
			res.Quarantined = append(res.Quarantined, r)
		}
	}
	return res, nil
}

// List returns all live run records whose PID is still running.
func (s *Store) List() ([]RunRecord, error) {
	return s.list(true)
}

// Snapshot skips stale entries without deleting them.
func (s *Store) Snapshot() ([]RunRecord, error) {
	return s.list(false)
}

func (s *Store) list(prune bool) ([]RunRecord, error) {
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
			if prune {
				_ = os.Remove(filepath.Join(s.root, e.Name()))
			}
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
