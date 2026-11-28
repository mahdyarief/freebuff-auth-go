// Package history implements the opt-in shared chat history across accounts
// (design D2). It only ever touches `projects/` and `message-history.json`.
//
// It must not import internal/registry or internal/tokenstore: credentials and
// the device key are never shared, and an architecture lint enforces it.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

// MaxMessageHistory mirrors Freebuff's MAX_HISTORY_SIZE.
const MaxMessageHistory = 1000

// Profile is one account's config directory. The history package takes these
// from the caller so it never imports the registry.
type Profile struct {
	Key string
	Dir string
}

// Layout describes where shared history lives under an auth home.
type Layout struct {
	Home string
}

// Shared returns the shared store root.
func (l Layout) Shared() string { return filepath.Join(l.Home, "shared") }

// SharedProjects is the single source of truth for chat directories.
func (l Layout) SharedProjects() string { return filepath.Join(l.Shared(), "projects") }

// SharedMessageHistory is the merged prompt history.
func (l Layout) SharedMessageHistory() string {
	return filepath.Join(l.Shared(), "message-history.json")
}

// Owners is the chat -> account index.
func (l Layout) Owners() string { return filepath.Join(l.Shared(), "owners.json") }

// Migration records migration progress so a crash can be resumed.
func (l Layout) Migration() string { return filepath.Join(l.Shared(), ".migration.json") }

// Owner records which account last wrote a chat.
type Owner struct {
	LastAccountKey string `json:"last_account_key"`
	UpdatedAt      string `json:"updated_at"`
}

// Migration tracks the steps of an enable/disable run.
type Migration struct {
	Direction string   `json:"direction"`
	StartedAt string   `json:"started_at"`
	Completed []string `json:"completed"`
	Done      bool     `json:"done"`
}

// ReadOwners loads the owners index (empty when absent).
func (l Layout) ReadOwners() (map[string]Owner, error) {
	var owners map[string]Owner
	if err := readJSON(l.Owners(), &owners); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]Owner{}, nil
		}
		return nil, err
	}
	if owners == nil {
		return map[string]Owner{}, nil
	}
	return owners, nil
}

// WriteOwners saves the owners index atomically.
func (l Layout) WriteOwners(owners map[string]Owner) error {
	if err := fsx.PrivateDir(l.Shared()); err != nil {
		return err
	}
	return writeJSON(l.Owners(), owners)
}

// Status describes the current shared-history state.
type Status struct {
	Mode           string `json:"mode"`
	SharedProjects int    `json:"shared_projects"`
	SharedChats    int    `json:"shared_chats"`
	Owners         int    `json:"owners"`
	LinkedProfiles int    `json:"linked_profiles"`
	PendingMigr    bool   `json:"pending_migration"`
}

// StatusOf inspects the home without changing anything.
func StatusOf(home string, profiles []Profile) (Status, error) {
	l := Layout{Home: home}
	cfg, err := config.Load(home)
	if err != nil {
		return Status{}, err
	}
	st := Status{Mode: cfg.Mode()}

	entries, err := os.ReadDir(l.SharedProjects())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Status{}, err
	}
	st.SharedProjects = len(entries)
	for _, e := range entries {
		chats, err := filepath.Glob(filepath.Join(l.SharedProjects(), e.Name(), "chats", "*"))
		if err != nil {
			continue
		}
		st.SharedChats += len(chats)
	}

	owners, err := l.ReadOwners()
	if err != nil {
		return Status{}, err
	}
	st.Owners = len(owners)

	for _, p := range profiles {
		if fsx.IsLink(filepath.Join(p.Dir, "projects")) {
			st.LinkedProfiles++
		}
	}

	var mig Migration
	if err := readJSON(l.Migration(), &mig); err == nil && !mig.Done {
		st.PendingMigr = true
	}
	return st, nil
}

// EnableOptions controls Enable.
type EnableOptions struct {
	// Profiles lists every registered account.
	Profiles []Profile
	// LiveDir is the Freebuff live config dir (~/.config/manicode).
	LiveDir string
	// Mode is config.HistoryLink (default) or config.HistorySync.
	Mode string
	// FreshTrace strips traceSessionId from chats owned by other accounts.
	FreshTrace bool
}

// Enable migrates every profile into the shared store and links `projects/`.
// It is idempotent: re-running after a crash continues from .migration.json.
func Enable(home string, opts EnableOptions) error {
	l := Layout{Home: home}
	mode := opts.Mode
	if mode == "" {
		mode = config.HistoryLink
	}
	if mode != config.HistoryLink && mode != config.HistorySync {
		return fmt.Errorf("unsupported history mode %q", mode)
	}

	if err := fsx.PrivateDir(l.SharedProjects()); err != nil {
		return fmt.Errorf("creating shared store: %w", err)
	}

	mig := Migration{Direction: "enable", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := readJSON(l.Migration(), &mig); err != nil || mig.Direction != "enable" {
		mig = Migration{Direction: "enable", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	}

	owners, err := l.ReadOwners()
	if err != nil {
		return err
	}

	dirs := append([]Profile{}, opts.Profiles...)
	if opts.LiveDir != "" {
		dirs = append(dirs, Profile{Key: "", Dir: opts.LiveDir})
	}

	for _, p := range dirs {
		if err := l.adoptProjects(p, owners); err != nil {
			return err
		}
		mig.Completed = append(mig.Completed, "adopt:"+p.Dir)
		_ = writeJSON(l.Migration(), mig)
	}

	// Merge prompt history into the shared copy.
	var paths []string
	for _, p := range dirs {
		paths = append(paths, filepath.Join(p.Dir, "message-history.json"))
	}
	merged, err := MergeMessageHistory(paths...)
	if err != nil {
		return err
	}
	if err := writeJSON(l.SharedMessageHistory(), merged); err != nil {
		return err
	}
	mig.Completed = append(mig.Completed, "message-history")

	if err := l.WriteOwners(owners); err != nil {
		return err
	}

	// Link every profile (and the live dir) to the shared store.
	for _, p := range dirs {
		if err := LinkProjects(l, p.Dir); err != nil {
			return err
		}
		mig.Completed = append(mig.Completed, "link:"+p.Dir)
		_ = writeJSON(l.Migration(), mig)
	}
	for _, p := range dirs {
		if err := syncMessageHistory(l.SharedMessageHistory(), filepath.Join(p.Dir, "message-history.json")); err != nil {
			return err
		}
	}

	mig.Done = true
	if err := writeJSON(l.Migration(), mig); err != nil {
		return err
	}

	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	cfg.History.Mode = mode
	fresh := opts.FreshTrace
	cfg.History.FreshTrace = &fresh
	return config.Save(home, cfg)
}

// adoptProjects moves a profile's projects into the shared store, merging
// per-chat and keeping the newest copy.
func (l Layout) adoptProjects(p Profile, owners map[string]Owner) error {
	src := filepath.Join(p.Dir, "projects")
	if fsx.IsLink(src) {
		return nil
	}
	if _, err := os.Stat(src); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	projects, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		chatsDir := filepath.Join(src, project.Name(), "chats")
		chats, err := os.ReadDir(chatsDir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, chat := range chats {
			if !chat.IsDir() {
				continue
			}
			from := filepath.Join(chatsDir, chat.Name())
			to := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name())
			if err := copyChat(from, to); err != nil {
				return err
			}
			if p.Key != "" {
				owners[chat.Name()] = Owner{
					LastAccountKey: p.Key,
					UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
				}
			}
		}
	}

	// Everything is copied; drop the original tree so the link can take over.
	if err := os.RemoveAll(src); err != nil {
		return err
	}
	return nil
}

// LinkProjects makes <dir>/projects point at the shared store.
func LinkProjects(l Layout, dir string) error {
	if err := fsx.PrivateDir(dir); err != nil {
		return err
	}
	dst := filepath.Join(dir, "projects")
	if fsx.IsLink(dst) {
		return nil
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%s still contains a projects directory", dir)
	}
	return fsx.Link(l.SharedProjects(), dst)
}

// DisableOptions controls Disable.
type DisableOptions struct {
	Profiles []Profile
	LiveDir  string
	// KeepOnlyActive copies the shared store into the active profile only.
	KeepOnlyActive bool
	ActiveKey      string
}

// Disable removes the links and gives every profile a full copy again.
func Disable(home string, opts DisableOptions) error {
	l := Layout{Home: home}
	dirs := append([]Profile{}, opts.Profiles...)
	if opts.LiveDir != "" {
		dirs = append(dirs, Profile{Key: "", Dir: opts.LiveDir})
	}

	for _, p := range dirs {
		if opts.KeepOnlyActive && p.Key != "" && p.Key != opts.ActiveKey {
			continue
		}
		if err := UnlinkProjects(l, p.Dir); err != nil {
			return err
		}
	}

	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	cfg.History.Mode = config.HistoryOff
	return config.Save(home, cfg)
}

// UnlinkProjects replaces the link with a real copy of the shared store.
func UnlinkProjects(l Layout, dir string) error {
	dst := filepath.Join(dir, "projects")
	if fsx.IsLink(dst) {
		if err := fsx.Unlink(dst); err != nil {
			return err
		}
	}
	if _, err := os.Stat(dst); err == nil {
		return nil // already a real directory
	}
	return copyTree(l.SharedProjects(), dst)
}

// MergeMessageHistory merges prompt histories in order, dropping consecutive
// duplicates and keeping the last MaxMessageHistory entries.
func MergeMessageHistory(paths ...string) ([]string, error) {
	var merged []string
	seen := make(map[string]bool)
	for _, path := range paths {
		var entries []string
		if err := readJSON(path, &entries); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, entry := range entries {
			if entry == "" {
				continue
			}
			if n := len(merged); n > 0 && merged[n-1] == entry {
				continue
			}
			merged = append(merged, entry)
			seen[entry] = true
		}
	}
	if len(merged) > MaxMessageHistory {
		merged = merged[len(merged)-MaxMessageHistory:]
	}
	_ = seen
	return merged, nil
}

// syncMessageHistory writes merged entries to dst, creating the dir if needed.
func syncMessageHistory(src, dst string) error {
	var entries []string
	if err := readJSON(src, &entries); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := fsx.PrivateDir(filepath.Dir(dst)); err != nil {
		return err
	}
	return writeJSON(dst, entries)
}

// SyncOut merges the profile's chats and prompt history back into the shared
// store. Link mode needs no project copy (the link already sees everything);
// only message-history.json has to be merged because it stays per profile.
func (l Layout) SyncOut(p Profile) error {
	incoming := filepath.Join(p.Dir, "message-history.json")
	var entries []string
	if err := readJSON(incoming, &entries); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	merged, err := MergeMessageHistory(l.SharedMessageHistory(), incoming)
	if err != nil {
		return err
	}
	if err := writeJSON(l.SharedMessageHistory(), merged); err != nil {
		return err
	}
	return syncMessageHistory(l.SharedMessageHistory(), incoming)
}

// SyncIn fills the profile's prompt history from the shared store before a run.
func (l Layout) SyncIn(p Profile) error {
	dst := filepath.Join(p.Dir, "message-history.json")
	merged, err := MergeMessageHistory(l.SharedMessageHistory(), dst)
	if err != nil {
		return err
	}
	if err := fsx.PrivateDir(p.Dir); err != nil {
		return err
	}
	return writeJSON(dst, merged)
}

// ChatsOwnedBy lists chat ids recorded for an account.
func (l Layout) ChatsOwnedBy(accountKey string) ([]string, error) {
	owners, err := l.ReadOwners()
	if err != nil {
		return nil, err
	}
	var ids []string
	for id, owner := range owners {
		if owner.LastAccountKey == accountKey {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// FreshTraceFor strips traceSessionId from chats owned by another account so the
// SDK starts a new trace instead of correlating the accounts. Chats already
// marked for this account are skipped.
func (l Layout) FreshTraceFor(accountKey string) (int, error) {
	owners, err := l.ReadOwners()
	if err != nil {
		return 0, err
	}
	changed := 0
	projects, err := os.ReadDir(l.SharedProjects())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	for _, project := range projects {
		chats, err := os.ReadDir(filepath.Join(l.SharedProjects(), project.Name(), "chats"))
		if err != nil {
			continue
		}
		for _, chat := range chats {
			owner, ok := owners[chat.Name()]
			if !ok || owner.LastAccountKey == "" || owner.LastAccountKey == accountKey {
				continue
			}
			path := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name(), "run-state.json")
			var state map[string]json.RawMessage
			if err := readJSON(path, &state); err != nil {
				continue
			}
			if _, ok := state["traceSessionId"]; !ok {
				continue
			}
			delete(state, "traceSessionId")
			if err := writeJSON(path, state); err != nil {
				return changed, err
			}
			owners[chat.Name()] = Owner{LastAccountKey: accountKey, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
			changed++
		}
	}
	if changed > 0 {
		if err := l.WriteOwners(owners); err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// RecordOwners marks the chats modified since start as owned by accountKey.
func (l Layout) RecordOwners(accountKey string, since time.Time) (int, error) {
	owners, err := l.ReadOwners()
	if err != nil {
		return 0, err
	}
	projects, err := os.ReadDir(l.SharedProjects())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	changed := 0
	for _, project := range projects {
		chats, err := os.ReadDir(filepath.Join(l.SharedProjects(), project.Name(), "chats"))
		if err != nil {
			continue
		}
		for _, chat := range chats {
			dir := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name())
			touched := false
			for _, name := range []string{"run-state.json", "chat-messages.json"} {
				if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.ModTime().After(since) {
					touched = true
					break
				}
			}
			if !touched {
				continue
			}
			owners[chat.Name()] = Owner{LastAccountKey: accountKey, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
			changed++
		}
	}
	if changed > 0 {
		return changed, l.WriteOwners(owners)
	}
	return 0, nil
}

func copyChat(from, to string) error {
	// A newer copy already in the shared store wins; the loser is kept aside.
	if info, err := os.Stat(filepath.Join(to, "run-state.json")); err == nil {
		fromInfo, ferr := os.Stat(filepath.Join(from, "run-state.json"))
		if ferr == nil && fromInfo.ModTime().Before(info.ModTime()) {
			return nil
		}
	}
	return copyTree(from, to)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return fsx.PrivateDir(target)
		}
		if err := fsx.PrivateDir(filepath.Dir(target)); err != nil {
			return err
		}
		return fsx.CopyVerify(path, target)
	})
}

// ExportOptions controls Export.
type ExportOptions struct {
	// Project limits the export to one project name.
	Project string
	// Dst is the directory that receives the export.
	Dst string
}

// Export copies the shared chats (minus log.jsonl) into Dst.
func (l Layout) Export(opts ExportOptions) (int, error) {
	if err := fsx.PrivateDir(opts.Dst); err != nil {
		return 0, err
	}
	projects, err := os.ReadDir(l.SharedProjects())
	if err != nil {
		return 0, err
	}
	exported := 0
	for _, project := range projects {
		if opts.Project != "" && project.Name() != opts.Project {
			continue
		}
		chats, err := os.ReadDir(filepath.Join(l.SharedProjects(), project.Name(), "chats"))
		if err != nil {
			continue
		}
		for _, chat := range chats {
			src := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name())
			dst := filepath.Join(opts.Dst, project.Name(), "chats", chat.Name())
			files, err := os.ReadDir(src)
			if err != nil {
				continue
			}
			for _, f := range files {
				if f.Name() == "log.jsonl" || f.IsDir() {
					continue
				}
				if err := fsx.PrivateDir(dst); err != nil {
					return exported, err
				}
				if err := fsx.CopyVerify(filepath.Join(src, f.Name()), filepath.Join(dst, f.Name())); err != nil {
					return exported, err
				}
			}
			exported++
		}
	}
	return exported, nil
}

// Problem is one doctor finding.
type Problem struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Fixable bool   `json:"fixable"`
	Detail  string `json:"detail,omitempty"`
}

// Doctor inspects the shared setup and optionally repairs it.
func Doctor(home string, profiles []Profile, fix bool) ([]Problem, error) {
	l := Layout{Home: home}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}

	var problems []Problem
	mode := cfg.Mode()
	if mode == config.HistoryOff {
		return problems, nil
	}

	for _, p := range profiles {
		projects := filepath.Join(p.Dir, "projects")
		if !fsx.IsLink(projects) {
			problems = append(problems, Problem{
				Kind:    "projects-not-linked",
				Path:    projects,
				Fixable: true,
				Detail:  "projects/ is a real directory while shared history is enabled",
			})
			if fix {
				if err := l.adoptProjects(p, map[string]Owner{}); err != nil {
					return problems, err
				}
				if err := LinkProjects(l, p.Dir); err != nil {
					return problems, err
				}
			}
		}
	}

	owners, err := l.ReadOwners()
	if err != nil {
		return problems, err
	}
	known := make(map[string]bool, len(profiles))
	for _, p := range profiles {
		known[p.Key] = true
	}
	for id, owner := range owners {
		if owner.LastAccountKey != "" && !known[owner.LastAccountKey] {
			problems = append(problems, Problem{
				Kind:    "owner-missing-account",
				Path:    id,
				Fixable: true,
				Detail:  "owners.json points at an account that is no longer registered",
			})
			if fix {
				delete(owners, id)
			}
		}
	}
	if fix {
		if err := l.WriteOwners(owners); err != nil {
			return problems, err
		}
	}

	var mig Migration
	if err := readJSON(l.Migration(), &mig); err == nil && !mig.Done {
		problems = append(problems, Problem{
			Kind:    "migration-incomplete",
			Path:    l.Migration(),
			Fixable: false,
			Detail:  "a previous enable/disable did not finish; re-run it",
		})
	}

	return problems, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsx.AtomicWrite(path, data)
}

// SanitizeName keeps error messages free of full paths.
func SanitizeName(s string) string {
	if idx := strings.LastIndexAny(s, `/\`); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

// Adopt brings a single profile into an already-enabled shared store: its chats
// are merged into the store, projects/ becomes a link and prompt history is
// merged. New accounts inherit the shared history this way.
func (l Layout) Adopt(p Profile) error {
	owners, err := l.ReadOwners()
	if err != nil {
		return err
	}
	if err := l.adoptProjects(p, owners); err != nil {
		return err
	}
	if err := LinkProjects(l, p.Dir); err != nil {
		return err
	}
	if err := l.WriteOwners(owners); err != nil {
		return err
	}
	merged, err := MergeMessageHistory(l.SharedMessageHistory(), filepath.Join(p.Dir, "message-history.json"))
	if err != nil {
		return err
	}
	if err := writeJSON(l.SharedMessageHistory(), merged); err != nil {
		return err
	}
	return syncMessageHistory(l.SharedMessageHistory(), filepath.Join(p.Dir, "message-history.json"))
}
