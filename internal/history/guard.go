package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

// This file is the concurrent chat guard (docs/adr/0006). Freebuff rewrites a
// chat's whole transcript from memory on every checkpoint, so two sessions on
// one chat silently overwrite each other. The guard never writes into a chat
// Freebuff owns: it forks the losing copy into a new chat.

// ---------------------------------------------------------------- comparing

type chatMsg struct {
	key     string // Freebuff's message id, or a content hash when missing
	variant string
}

// parseMessages reads a chat-messages.json array down to ids and variants.
func parseMessages(data []byte) ([]chatMsg, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	out := make([]chatMsg, 0, len(raw))
	for _, r := range raw {
		var m struct {
			ID      string `json:"id"`
			Variant string `json:"variant"`
		}
		_ = json.Unmarshal(r, &m)
		key := m.ID
		if key == "" {
			sum := sha256.Sum256(r)
			key = "sha256:" + hex.EncodeToString(sum[:])
		}
		out = append(out, chatMsg{key: key, variant: m.Variant})
	}
	return out, nil
}

// Divergence describes what an earlier copy of a chat held that a later copy
// lost.
type Divergence struct {
	// Lost is how many messages of the earlier copy are missing.
	Lost int
	// BranchHead is the first lost message: it names the overwritten branch,
	// so repeated overwrites of the same branch update one fork.
	BranchHead string
}

// Diverged compares two versions of a chat-messages.json. It reports a
// divergence when messages of snapshot are missing from current, which only
// happens when another session overwrote the chat.
//
// Messages are matched by Freebuff's message id: content changes in place
// (streaming, collapse state) and is not compared. Freebuff itself removes
// only one kind of message, queued "steering" user messages on an interrupt,
// so a loss made of user messages alone is not counted; an overwritten branch
// always loses an AI reply too.
func Diverged(snapshot, current []byte) (Divergence, bool, error) {
	before, err := parseMessages(snapshot)
	if err != nil {
		return Divergence{}, false, err
	}
	after, err := parseMessages(current)
	if err != nil {
		return Divergence{}, false, err
	}
	have := make(map[string]bool, len(after))
	for _, m := range after {
		have[m.key] = true
	}
	var d Divergence
	nonUser := false
	for _, m := range before {
		if have[m.key] {
			continue
		}
		if d.Lost == 0 {
			d.BranchHead = m.key
		}
		d.Lost++
		if m.variant != "user" {
			nonUser = true
		}
	}
	return d, d.Lost > 0 && nonUser, nil
}

// ------------------------------------------------------------------ forking

// ForkOptions describes a fork chat.
type ForkOptions struct {
	// From is the chat id the fork was taken from.
	From string
	// Messages and RunState are the fork's content; nil copies the file from
	// the source chat.
	Messages, RunState []byte
	// Branch, when set, makes the fork update an earlier fork of the same
	// branch (see Divergence.BranchHead) instead of adding another.
	Branch string
	// DedupeHash skips the fork when this exact transcript was forked before.
	DedupeHash bool
	// Sessions are the freebuff-auth pids involved, for the user's notice.
	Sessions []int
	Account  string
}

// ForkResult says what ForkChat did.
type ForkResult struct {
	ID      string
	Created bool // a new chat was added
	Updated bool // an earlier fork of the same branch now holds more
}

// ForkChat writes a new chat beside src in chatsDir and records it in
// shared/conflicts.json. The fork holds chat-messages.json, run-state.json
// without traceSessionId (a fresh trace) and the title; chat-meta.json is left
// out so Freebuff re-reads the transcript. It is written to a hidden temp
// folder and renamed, so /history never shows half a fork.
func (l Layout) ForkChat(chatsDir, src string, opts ForkOptions) (ForkResult, error) {
	messages := opts.Messages
	if messages == nil {
		data, err := fsx.ReadShared(filepath.Join(src, "chat-messages.json"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return ForkResult{}, err
		}
		messages = data
	}
	count := 0
	if msgs, err := parseMessages(messages); err == nil {
		count = len(msgs)
	}
	sum := sha256.Sum256(messages)
	hash := hex.EncodeToString(sum[:])

	if err := fsx.PrivateDir(l.Shared()); err != nil {
		return ForkResult{}, err
	}
	lock, err := lockStore(filepath.Join(l.Shared(), ".conflicts.lock"))
	if err != nil {
		return ForkResult{}, err
	}
	defer lock.Release()

	idx, err := l.ReadConflicts()
	if err != nil {
		return ForkResult{}, err
	}
	for id, c := range idx {
		if c.From != opts.From {
			continue
		}
		if opts.DedupeHash && c.Hash == hash {
			return ForkResult{ID: id}, nil
		}
		if opts.Branch == "" || c.Branch != opts.Branch {
			continue
		}
		// The same branch lost again. Keep its longest version in one fork.
		dir := filepath.Join(chatsDir, id)
		if c.Dir != "" {
			dir = filepath.Join(c.Dir, id)
		}
		if count <= c.Messages {
			return ForkResult{ID: id}, nil
		}
		if _, err := os.Stat(dir); err != nil {
			continue // the user deleted that fork; make a new one
		}
		if err := writeForkFiles(dir, src, messages, opts.RunState, false); err != nil {
			return ForkResult{}, err
		}
		c.Messages, c.Hash = count, hash
		c.Sessions = mergePIDs(c.Sessions, opts.Sessions)
		idx[id] = c
		return ForkResult{ID: id, Updated: true}, writeJSON(l.Conflicts(), idx)
	}

	if err := fsx.PrivateDir(chatsDir); err != nil {
		return ForkResult{}, err
	}
	id := newChatID(chatsDir, time.Now())
	tmp := filepath.Join(chatsDir, ".tmp-"+id)
	_ = os.RemoveAll(tmp)
	if err := writeForkFiles(tmp, src, messages, opts.RunState, true); err != nil {
		_ = os.RemoveAll(tmp)
		return ForkResult{}, fmt.Errorf("forking chat %s: %w", opts.From, err)
	}
	crashAfterStep("fork-tmp")
	if err := os.Rename(tmp, filepath.Join(chatsDir, id)); err != nil {
		_ = os.RemoveAll(tmp)
		return ForkResult{}, err
	}
	idx[id] = Conflict{
		From:      opts.From,
		Project:   filepath.Base(filepath.Dir(chatsDir)),
		Dir:       chatsDir,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Hash:      hash,
		Branch:    opts.Branch,
		Messages:  count,
		Sessions:  mergePIDs(nil, opts.Sessions),
		Account:   opts.Account,
	}
	if err := writeJSON(l.Conflicts(), idx); err != nil {
		return ForkResult{}, err
	}
	return ForkResult{ID: id, Created: true}, nil
}

// writeForkFiles fills a fork folder. fresh means dir is new.
func writeForkFiles(dir, src string, messages, runState []byte, fresh bool) error {
	if fresh {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if runState == nil {
		data, err := fsx.ReadShared(filepath.Join(src, "run-state.json"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		runState = data
	}
	if runState != nil {
		if err := fsx.AtomicWrite(filepath.Join(dir, "run-state.json"), withoutTrace(runState)); err != nil {
			return err
		}
	}
	if messages != nil {
		if err := fsx.AtomicWrite(filepath.Join(dir, "chat-messages.json"), messages); err != nil {
			return err
		}
	}
	if fresh {
		if title, err := fsx.ReadShared(filepath.Join(src, "chat-title.txt")); err == nil {
			if err := fsx.AtomicWrite(filepath.Join(dir, "chat-title.txt"), title); err != nil {
				return err
			}
		}
	}
	return nil
}

// withoutTrace drops traceSessionId from a run-state document; anything that
// does not parse is kept as is.
func withoutTrace(data []byte) []byte {
	var state map[string]json.RawMessage
	if json.Unmarshal(data, &state) != nil {
		return data
	}
	if _, ok := state["traceSessionId"]; !ok {
		return data
	}
	delete(state, "traceSessionId")
	out, err := json.Marshal(state)
	if err != nil {
		return data
	}
	return out
}

func mergePIDs(a, b []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, p := range append(append([]int{}, a...), b...) {
		if p > 0 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out
}

// FindChat returns the folder of chat id under a profile's projects, or "".
func FindChat(profileDir, id string) string {
	if id == "" || strings.ContainsAny(id, `/\`) {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(profileDir, "projects", "*", "chats", id))
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil && info.IsDir() {
			return m
		}
	}
	return ""
}

// MostRecentChatIn returns the chat Freebuff's bare --continue would pick in a
// profile: the newest of run-state.json/chat-messages.json under
// projects/<project>/chats (Freebuff's getMostRecentChatDir).
func MostRecentChatIn(profileDir, project string) string {
	chats, _ := filepath.Glob(filepath.Join(profileDir, "projects", project, "chats", "*"))
	newest := ""
	var newestMod time.Time
	for _, dir := range chats {
		if strings.HasPrefix(filepath.Base(dir), ".") {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		if mod, ok := chatModTime(dir); ok && (newest == "" || mod.After(newestMod)) {
			newest, newestMod = filepath.Base(dir), mod
		}
	}
	return newest
}

// ------------------------------------------------------------------ watching

// DefaultMaxChatBytes is the largest transcript the guard reads.
const DefaultMaxChatBytes = 32 << 20

// Guard watches a profile's chats while one Freebuff session runs and forks
// any branch another session overwrites.
type Guard struct {
	Layout     Layout
	ProfileDir string
	Interval   time.Duration
	MaxBytes   int64
	PID        int
	Account    string

	mu       sync.Mutex
	seen     map[string]fileStamp // chat dir -> last stamp
	snaps    map[string]chatSnap  // chat dir -> last transcript
	forks    []GuardFork
	skipped  []string
	stop     chan struct{}
	finished chan struct{}
}

type fileStamp struct {
	mod  time.Time
	size int64
}

type chatSnap struct {
	messages, runState []byte
}

// GuardFork is a branch the guard saved.
type GuardFork struct {
	Chat    string // the chat that was overwritten
	Fork    string // the fork chat holding the lost branch
	Title   string
	Updated bool
}

// Start records the current state of every chat (sizes and times only) and
// starts polling. initial, when set, is a chat whose transcript is snapshot at
// once (the chat being resumed).
func (g *Guard) Start(initial string) {
	if g.Interval <= 0 {
		g.Interval = 2 * time.Second
	}
	if g.MaxBytes <= 0 {
		g.MaxBytes = DefaultMaxChatBytes
	}
	g.seen = map[string]fileStamp{}
	g.snaps = map[string]chatSnap{}
	for _, dir := range g.chatDirs() {
		st, ok := stamp(dir)
		if !ok {
			continue
		}
		g.seen[dir] = st
		if filepath.Base(dir) == initial {
			g.snapshot(dir)
		}
	}
	g.stop = make(chan struct{})
	g.finished = make(chan struct{})
	go func() {
		defer close(g.finished)
		t := time.NewTicker(g.Interval)
		defer t.Stop()
		for {
			select {
			case <-g.stop:
				return
			case <-t.C:
				g.Poll()
			}
		}
	}()
}

// Stop ends polling, takes one last look (an overwrite right before exit is
// not missed) and returns the forks this session made.
func (g *Guard) Stop() ([]GuardFork, []string) {
	if g.stop != nil {
		close(g.stop)
		<-g.finished
		g.stop = nil
	}
	g.Poll()
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]GuardFork(nil), g.forks...), append([]string(nil), g.skipped...)
}

func (g *Guard) chatDirs() []string {
	dirs, _ := filepath.Glob(filepath.Join(g.ProfileDir, "projects", "*", "chats", "*"))
	out := dirs[:0]
	for _, d := range dirs {
		if !strings.HasPrefix(filepath.Base(d), ".") {
			out = append(out, d)
		}
	}
	return out
}

func stamp(dir string) (fileStamp, bool) {
	info, err := os.Stat(filepath.Join(dir, "chat-messages.json"))
	if err != nil {
		return fileStamp{}, false
	}
	return fileStamp{mod: info.ModTime(), size: info.Size()}, true
}

// snapshot reads a chat's transcript and run state. A file being replaced is
// read whole, because Freebuff writes through a temp file and rename.
func (g *Guard) snapshot(dir string) (chatSnap, bool) {
	info, err := os.Stat(filepath.Join(dir, "chat-messages.json"))
	if err != nil {
		return chatSnap{}, false
	}
	if info.Size() > g.MaxBytes {
		if !contains(g.skipped, filepath.Base(dir)) {
			g.skipped = append(g.skipped, filepath.Base(dir))
		}
		return chatSnap{}, false
	}
	messages, err := fsx.ReadShared(filepath.Join(dir, "chat-messages.json"))
	if err != nil {
		return chatSnap{}, false
	}
	if _, err := parseMessages(messages); err != nil {
		return chatSnap{}, false // mid-write or damaged; try again next poll
	}
	runState, _ := fsx.ReadShared(filepath.Join(dir, "run-state.json"))
	s := chatSnap{messages: messages, runState: runState}
	g.snaps[dir] = s
	return s, true
}

// Poll looks once at every chat whose transcript changed since the last look.
func (g *Guard) Poll() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, dir := range g.chatDirs() {
		st, ok := stamp(dir)
		if !ok {
			continue
		}
		if prev, known := g.seen[dir]; known && prev == st {
			continue
		}
		g.seen[dir] = st
		before, had := g.snaps[dir]
		after, ok := g.snapshot(dir)
		if !ok || !had {
			continue
		}
		d, diverged, err := Diverged(before.messages, after.messages)
		if err != nil || !diverged {
			continue
		}
		res, err := g.Layout.ForkChat(filepath.Dir(dir), dir, ForkOptions{
			From:     filepath.Base(dir),
			Messages: before.messages,
			RunState: before.runState,
			Branch:   d.BranchHead,
			Sessions: []int{g.PID},
			Account:  g.Account,
		})
		if err != nil || (!res.Created && !res.Updated) {
			continue
		}
		g.recordFork(dir, res)
	}
}

func (g *Guard) recordFork(dir string, res ForkResult) {
	title := ""
	if data, err := fsx.ReadShared(filepath.Join(dir, "chat-title.txt")); err == nil {
		title = strings.TrimSpace(string(data))
	}
	for i, f := range g.forks {
		if f.Fork == res.ID {
			g.forks[i].Updated = g.forks[i].Updated || res.Updated
			return
		}
	}
	g.forks = append(g.forks, GuardFork{Chat: filepath.Base(dir), Fork: res.ID, Title: title, Updated: res.Updated})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------- reviewing

// ConflictEntry is one saved fork, for `history conflicts`.
type ConflictEntry struct {
	ID string `json:"id"`
	Conflict
	Title  string `json:"title,omitempty"`
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

// ConflictList returns the saved forks, newest first.
func (l Layout) ConflictList() ([]ConflictEntry, error) {
	idx, err := l.ReadConflicts()
	if err != nil {
		return nil, err
	}
	out := make([]ConflictEntry, 0, len(idx))
	for id, c := range idx {
		dir := c.Dir
		if dir == "" {
			dir = filepath.Join(l.SharedProjects(), c.Project, "chats")
		}
		e := ConflictEntry{ID: id, Conflict: c, Path: filepath.Join(dir, id)}
		if info, err := os.Stat(e.Path); err == nil && info.IsDir() {
			e.Exists = true
		}
		if data, err := fsx.ReadShared(filepath.Join(e.Path, "chat-title.txt")); err == nil {
			e.Title = strings.TrimSpace(string(data))
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// ClearConflict forgets a fork in the index. The fork chat itself is kept: it
// is an ordinary chat the user may still want.
func (l Layout) ClearConflict(id string) error {
	if err := fsx.PrivateDir(l.Shared()); err != nil {
		return err
	}
	lock, err := lockStore(filepath.Join(l.Shared(), ".conflicts.lock"))
	if err != nil {
		return err
	}
	defer lock.Release()
	idx, err := l.ReadConflicts()
	if err != nil {
		return err
	}
	if _, ok := idx[id]; !ok {
		return fmt.Errorf("saved fork %s not found (see: freebuff-auth history conflicts)", id)
	}
	delete(idx, id)
	return writeJSON(l.Conflicts(), idx)
}

// conflictProblems reports index entries whose fork chat was deleted; --fix
// drops them.
func (l Layout) conflictProblems(fix bool) ([]Problem, error) {
	list, err := l.ConflictList()
	if err != nil {
		return nil, err
	}
	var problems []Problem
	for _, e := range list {
		if e.Exists {
			continue
		}
		problems = append(problems, Problem{Kind: "missing-fork", Path: e.Path, Fixable: true,
			Detail: "a saved fork was deleted; --fix forgets it"})
		if fix {
			if err := l.ClearConflict(e.ID); err != nil {
				return problems, err
			}
		}
	}
	return problems, nil
}
