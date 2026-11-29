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
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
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

	dirs := append([]Profile{}, opts.Profiles...)
	if opts.LiveDir != "" {
		dirs = append(dirs, Profile{Key: "", Dir: opts.LiveDir})
	}

	// Already enabled and every directory linked: nothing to migrate, and
	// rewriting the store here would only churn backups and migration state.
	if cfg, err := config.Load(home); err == nil && cfg.Mode() == mode && allLinked(l, dirs) {
		return nil
	}

	if err := fsx.PrivateDir(l.SharedProjects()); err != nil {
		return fmt.Errorf("creating shared store: %w", err)
	}

	// A finished migration is history, not state: start a fresh record so
	// repeated runs do not keep appending to the completed list.
	mig := Migration{Direction: "enable", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := readJSON(l.Migration(), &mig); err != nil || mig.Direction != "enable" || mig.Done {
		mig = Migration{Direction: "enable", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	}

	owners, err := l.ReadOwners()
	if err != nil {
		return err
	}

	for i, p := range dirs {
		if err := l.adoptProjects(p, owners); err != nil {
			return err
		}
		mig.Completed = append(mig.Completed, "adopt:"+p.Dir)
		_ = writeJSON(l.Migration(), mig)
		crashAfterStep("adopt:" + strconv.Itoa(i))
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
	_ = writeJSON(l.Migration(), mig)
	crashAfterStep("message-history")

	if err := l.WriteOwners(owners); err != nil {
		return err
	}

	// Link every profile (and the live dir) to the shared store. When the
	// platform cannot link, fall back to sync mode rather than failing.
	if mode == config.HistoryLink {
		for i, p := range dirs {
			err := LinkProjects(l, p.Dir)
			if err != nil {
				if !errors.Is(err, errLinksUnavailable) && !linkUnsupported(err) {
					return err
				}
				mode = config.HistorySync
				mig.Completed = append(mig.Completed, "fallback:sync")
				_ = writeJSON(l.Migration(), mig)
				break
			}
			mig.Completed = append(mig.Completed, "link:"+p.Dir)
			_ = writeJSON(l.Migration(), mig)
			crashAfterStep("link:" + strconv.Itoa(i))
		}
	}

	// Sync mode gives every profile a real copy of the store instead of a link.
	if mode == config.HistorySync {
		for i, p := range dirs {
			if err := replaceLinkWithCopy(l, p.Dir); err != nil {
				return err
			}
			mig.Completed = append(mig.Completed, "copy:"+p.Dir)
			_ = writeJSON(l.Migration(), mig)
			crashAfterStep("copy:" + strconv.Itoa(i))
		}
	}
	for _, p := range dirs {
		if err := syncMessageHistory(l.SharedMessageHistory(), filepath.Join(p.Dir, "message-history.json")); err != nil {
			return err
		}
	}

	crashAfterStep("before-config")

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

// FallbackUsed reports whether the last enable fell back to sync mode because
// this platform could not link projects/.
func (l Layout) FallbackUsed() bool {
	var mig Migration
	if err := readJSON(l.Migration(), &mig); err != nil {
		return false
	}
	for _, step := range mig.Completed {
		if step == "fallback:sync" {
			return true
		}
	}
	return false
}

// replaceLinkWithCopy removes a projects/ link (if any) and gives the directory a
// real copy of the shared store, which is how sync mode works.
func replaceLinkWithCopy(l Layout, dir string) error {
	dst := filepath.Join(dir, "projects")
	if fsx.IsLink(dst) {
		if err := fsx.Unlink(dst); err != nil {
			return err
		}
	}
	return copyTree(l.SharedProjects(), dst)
}

// crashAfterStep stops the process right after a migration step was recorded, so
// tests can prove enable/disable resumes cleanly. It only fires in the sandbox.
func crashAfterStep(step string) {
	if !sandbox.Enabled() || os.Getenv("FREEBUFF_AUTH_TEST_CRASH_AT") != step {
		return
	}
	os.Exit(99)
}

// linksForcedOff reports whether the sandbox asked link creation to fail so the
// automatic sync fallback can be exercised. It is ignored outside a sandbox.
func linksForcedOff() bool {
	return os.Getenv("FREEBUFF_AUTH_TEST_NO_LINKS") == "1" && sandbox.Enabled()
}

// allLinked reports whether every directory already points at the shared store.
func allLinked(l Layout, dirs []Profile) bool {
	for _, p := range dirs {
		if !fsx.IsLink(filepath.Join(p.Dir, "projects")) {
			return false
		}
	}
	return true
}

// errLinksUnavailable is returned when the platform cannot create the
// projects/ link that link mode needs.
var errLinksUnavailable = errors.New("links are not supported here")

// LinkProjects makes <dir>/projects point at the shared store.
func LinkProjects(l Layout, dir string) error {
	if linksForcedOff() {
		return errLinksUnavailable
	}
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

	// Record progress the same way enable does, so an interrupted disable can be
	// finished by running it again.
	mig := Migration{Direction: "disable", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := readJSON(l.Migration(), &mig); err != nil || mig.Direction != "disable" || mig.Done {
		mig = Migration{Direction: "disable", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	}

	for i, p := range dirs {
		if opts.KeepOnlyActive && p.Key != "" && p.Key != opts.ActiveKey {
			continue
		}
		if err := UnlinkProjects(l, p.Dir); err != nil {
			return err
		}
		mig.Completed = append(mig.Completed, "unlink:"+p.Dir)
		_ = writeJSON(l.Migration(), mig)
		crashAfterStep("unlink:" + strconv.Itoa(i))
	}

	crashAfterStep("before-config")
	mig.Done = true
	_ = writeJSON(l.Migration(), mig)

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
	if err := fsx.PrivateDir(l.Shared()); err != nil {
		return err
	}

	// Parallel runs merge into the same store; without the lock the last writer
	// would drop the other session's chats and prompt history.
	lock, err := lockStore(filepath.Join(l.Shared(), ".lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	if l.syncsProjects() {
		if err := l.mergeProjectsOut(p); err != nil {
			return err
		}
	}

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

// mergeProjectsOut copies a profile's chats into the shared store, keeping the
// newest copy of any chat that exists on both sides.
func (l Layout) mergeProjectsOut(p Profile) error {
	src := filepath.Join(p.Dir, "projects")
	if fsx.IsLink(src) {
		return nil
	}
	projects, err := os.ReadDir(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		chats, err := os.ReadDir(filepath.Join(src, project.Name(), "chats"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, chat := range chats {
			if !chat.IsDir() {
				continue
			}
			from := filepath.Join(src, project.Name(), "chats", chat.Name())
			to := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name())
			copied, err := copyChatNewest(from, to)
			if err != nil {
				return err
			}
			if !copied {
				if err := l.keepLoser(project.Name(), from, to); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// SyncIn fills the profile from the shared store before a run. In sync mode it
// also copies the chats in, newest copy winning.
func (l Layout) SyncIn(p Profile) error {
	if err := fsx.PrivateDir(p.Dir); err != nil {
		return err
	}
	if l.syncsProjects() {
		if err := l.mergeProjectsIn(p); err != nil {
			return err
		}
	}
	dst := filepath.Join(p.Dir, "message-history.json")
	merged, err := MergeMessageHistory(l.SharedMessageHistory(), dst)
	if err != nil {
		return err
	}
	return writeJSON(dst, merged)
}

// mergeProjectsIn copies the shared store's chats into a profile, keeping a newer
// local copy when the profile already has one.
func (l Layout) mergeProjectsIn(p Profile) error {
	dst := filepath.Join(p.Dir, "projects")
	if fsx.IsLink(dst) {
		return nil
	}
	projects, err := os.ReadDir(l.SharedProjects())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		chats, err := os.ReadDir(filepath.Join(l.SharedProjects(), project.Name(), "chats"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, chat := range chats {
			if !chat.IsDir() {
				continue
			}
			src := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name())
			to := filepath.Join(dst, project.Name(), "chats", chat.Name())
			if _, err := copyChatNewest(src, to); err != nil {
				return err
			}
		}
	}
	return nil
}

// MostRecentChat returns the chat a bare `--continue` would resume: the newest
// chat (max mtime of run-state.json/chat-messages.json) in the project named
// after the working directory, mirroring Freebuff's getMostRecentChatDir. It
// returns "" when there is nothing to resume.
func (l Layout) MostRecentChat(project string) (string, error) {
	chats, err := filepath.Glob(filepath.Join(l.SharedProjects(), project, "chats", "*"))
	if err != nil {
		return "", err
	}
	newest := ""
	var newestMod time.Time
	for _, dir := range chats {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		mod, ok := chatModTime(dir)
		if !ok {
			continue
		}
		if newest == "" || mod.After(newestMod) {
			newest, newestMod = filepath.Base(dir), mod
		}
	}
	return newest, nil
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
	_, err := copyChatNewest(from, to)
	return err
}

// copyChatNewest copies from into to unless to already holds a newer chat, and
// reports whether the copy happened.
func copyChatNewest(from, to string) (bool, error) {
	dstMod, ok := chatModTime(to)
	if !ok {
		return true, copyTree(from, to)
	}
	srcMod, ok := chatModTime(from)
	if ok && srcMod.Before(dstMod) {
		return false, nil
	}
	return true, copyTree(from, to)
}

// chatModTime returns the newest mtime of the two files that change as a chat is
// used. A transcript-only edit must count as newer, so run-state.json alone is
// not enough.
func chatModTime(dir string) (time.Time, bool) {
	var newest time.Time
	for _, name := range []string{"run-state.json", "chat-messages.json"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest, !newest.IsZero()
}

// syncsProjects reports whether chats live in per-profile copies, which is what
// sync mode does instead of linking projects/ to the store.
func (l Layout) syncsProjects() bool {
	cfg, err := config.Load(l.Home)
	return err == nil && cfg.Mode() == config.HistorySync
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
		// The chat guard saves forks in every mode.
		return l.conflictProblems(fix)
	}

	// Sync mode keeps real per-profile copies on purpose.
	for _, p := range profiles {
		projects := filepath.Join(p.Dir, "projects")
		if mode != config.HistorySync && !fsx.IsLink(projects) {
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

	problems = append(problems, l.byokProblems()...)

	legacy, err := l.legacyConflictProblems(fix)
	problems = append(problems, legacy...)
	if err != nil {
		return problems, err
	}

	missing, err := l.conflictProblems(fix)
	problems = append(problems, missing...)
	if err != nil {
		return problems, err
	}

	return problems, nil
}

// byokProblems reports chats bound to a BYOK inference connection. Freebuff
// refuses to resume such a session from another account, so shared history
// cannot carry them across. Only inference.source is read.
func (l Layout) byokProblems() []Problem {
	projects, err := os.ReadDir(l.SharedProjects())
	if err != nil {
		return nil
	}
	var problems []Problem
	for _, project := range projects {
		chats, err := os.ReadDir(filepath.Join(l.SharedProjects(), project.Name(), "chats"))
		if err != nil {
			continue
		}
		for _, chat := range chats {
			path := filepath.Join(l.SharedProjects(), project.Name(), "chats", chat.Name(), "run-state.json")
			var state struct {
				Inference struct {
					Source string `json:"source"`
				} `json:"inference"`
			}
			if err := readJSON(path, &state); err != nil {
				continue
			}
			if state.Inference.Source != "byok" {
				continue
			}
			problems = append(problems, Problem{
				Kind:    "byok-chat",
				Path:    chat.Name(),
				Fixable: false,
				Detail:  "BYOK chats cannot be resumed from another account",
			})
		}
	}
	return problems
}

func readJSON(path string, v any) error {
	data, err := fsx.ReadShared(path)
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
