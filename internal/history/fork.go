package history

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

// Conflict is one entry of shared/conflicts.json: a fork chat holding a losing
// copy that would otherwise have been overwritten.
type Conflict struct {
	From      string `json:"from"`
	Project   string `json:"project"`
	CreatedAt string `json:"created_at"`
	// Hash is the sha256 of the losing chat-messages.json, so the same losing
	// copy is never forked twice.
	Hash string `json:"hash"`
}

// Conflicts is the path of the fork index.
func (l Layout) Conflicts() string { return filepath.Join(l.Shared(), "conflicts.json") }

// legacyConflicts is where v0.1.2 development builds parked losing copies.
func (l Layout) legacyConflicts() string { return filepath.Join(l.Shared(), "conflicts") }

// ReadConflicts returns the fork index, empty when none was written.
func (l Layout) ReadConflicts() (map[string]Conflict, error) {
	out := map[string]Conflict{}
	if err := readJSON(l.Conflicts(), &out); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return out, nil
}

// keepLoser decides what to do with a chat copy that lost the newest-wins race
// against winner. When the loser holds nothing the winner lacks (it is an older
// prefix of the same conversation), nothing was lost and nothing is kept.
// Otherwise the loser becomes a fork chat beside the winner.
func (l Layout) keepLoser(project, loser, winner string) error {
	lost, err := os.ReadFile(filepath.Join(loser, "chat-messages.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // no transcript, nothing a user could lose
	}
	if err != nil {
		return err
	}
	won, err := os.ReadFile(filepath.Join(winner, "chat-messages.json"))
	if err == nil {
		if prefix, perr := messagesPrefix(lost, won); perr == nil && prefix {
			return nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err = l.forkChat(project, filepath.Base(loser), loser, lost)
	return err
}

// forkChat copies chat dir src into a new chat in the shared store and records
// it in conflicts.json. The fork id uses Freebuff's own id format so /history
// and --continue accept it. Returns the fork id ("" when this exact copy was
// already forked).
func (l Layout) forkChat(project, from, src string, messages []byte) (string, error) {
	sum := sha256.Sum256(messages)
	hash := hex.EncodeToString(sum[:])

	idx, err := l.ReadConflicts()
	if err != nil {
		return "", err
	}
	for _, c := range idx {
		if c.From == from && c.Hash == hash {
			return "", nil
		}
	}

	chats := filepath.Join(l.SharedProjects(), project, "chats")
	id := newChatID(chats, time.Now())
	tmp := filepath.Join(chats, ".tmp-"+id)
	_ = os.RemoveAll(tmp)
	if err := copyTree(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("forking chat %s: %w", from, err)
	}
	if err := stripTrace(filepath.Join(tmp, "run-state.json")); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if err := os.Rename(tmp, filepath.Join(chats, id)); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}

	idx[id] = Conflict{From: from, Project: project, CreatedAt: time.Now().UTC().Format(time.RFC3339), Hash: hash}
	if err := writeJSON(l.Conflicts(), idx); err != nil {
		return "", err
	}
	return id, nil
}

// newChatID returns a chat id in Freebuff's format (ISO time, ':' -> '-')
// that does not exist yet under chats.
func newChatID(chats string, t time.Time) string {
	for {
		id := strings.ReplaceAll(t.UTC().Format("2006-01-02T15:04:05.000Z"), ":", "-")
		if _, err := os.Stat(filepath.Join(chats, id)); errors.Is(err, fs.ErrNotExist) {
			return id
		}
		t = t.Add(time.Millisecond)
	}
}

// stripTrace removes traceSessionId from a run-state.json so a fork starts a
// fresh trace. A missing file is fine.
func stripTrace(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		return nil // leave an unreadable state alone; Freebuff copes with it
	}
	if _, ok := state["traceSessionId"]; !ok {
		return nil
	}
	delete(state, "traceSessionId")
	out, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return fsx.AtomicWrite(path, out)
}

// messagesPrefix reports whether the message array short is a prefix of long,
// comparing messages as JSON values (key order does not matter).
func messagesPrefix(short, long []byte) (bool, error) {
	if bytes.Equal(short, long) {
		return true, nil
	}
	var a, b []any
	if err := json.Unmarshal(short, &a); err != nil {
		return false, err
	}
	if err := json.Unmarshal(long, &b); err != nil {
		return false, err
	}
	if len(a) > len(b) {
		return false, nil
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false, nil
		}
	}
	return true, nil
}

// legacyConflictProblems reports, and with fix migrates, copies parked under
// shared/conflicts/<chatId>-<stamp>/ by development builds. Each becomes a fork
// chat in the project that holds its original chat.
func (l Layout) legacyConflictProblems(fix bool) ([]Problem, error) {
	entries, err := os.ReadDir(l.legacyConflicts())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var problems []Problem
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(l.legacyConflicts(), e.Name())
		project, from := l.findOriginal(e.Name())
		problems = append(problems, Problem{
			Kind:    "legacy-conflict",
			Path:    dir,
			Fixable: project != "",
			Detail:  "a losing chat copy is parked outside /history; --fix turns it into a fork chat",
		})
		if !fix || project == "" {
			continue
		}
		messages, err := os.ReadFile(filepath.Join(dir, "chat-messages.json"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return problems, err
		}
		if _, err := l.forkChat(project, from, dir, messages); err != nil {
			return problems, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return problems, err
		}
	}
	if fix {
		_ = os.Remove(l.legacyConflicts()) // only succeeds once empty
	}
	return problems, nil
}

// findOriginal maps a legacy parked folder name "<chatId>-<stamp>" back to the
// project holding <chatId> in the shared store.
func (l Layout) findOriginal(parked string) (project, chatID string) {
	projects, err := os.ReadDir(l.SharedProjects())
	if err != nil {
		return "", ""
	}
	for _, p := range projects {
		if !p.IsDir() {
			continue
		}
		chats, err := os.ReadDir(filepath.Join(l.SharedProjects(), p.Name(), "chats"))
		if err != nil {
			continue
		}
		for _, c := range chats {
			if c.IsDir() && strings.HasPrefix(parked, c.Name()+"-") && len(c.Name()) > len(chatID) {
				project, chatID = p.Name(), c.Name()
			}
		}
	}
	return project, chatID
}
