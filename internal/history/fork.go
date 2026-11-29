package history

import (
	"bytes"
	"encoding/json"
	"errors"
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
	// Dir is the chats folder holding the fork (empty: the shared store).
	Dir string `json:"dir,omitempty"`
	// Branch is the first message of the overwritten branch (guard forks).
	Branch string `json:"branch_head,omitempty"`
	// Messages is how many messages the fork holds.
	Messages int `json:"messages,omitempty"`
	// Sessions are the freebuff-auth pids that saw the overwrite.
	Sessions []int  `json:"sessions,omitempty"`
	Account  string `json:"account,omitempty"`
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
	lost, err := fsx.ReadShared(filepath.Join(loser, "chat-messages.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // no transcript, nothing a user could lose
	}
	if err != nil {
		return err
	}
	won, err := fsx.ReadShared(filepath.Join(winner, "chat-messages.json"))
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

// forkChat keeps a losing sync copy as a fork chat in the shared store.
// Returns the fork id ("" when this exact copy was already forked).
func (l Layout) forkChat(project, from, src string, messages []byte) (string, error) {
	res, err := l.ForkChat(filepath.Join(l.SharedProjects(), project, "chats"), src, ForkOptions{
		From: from, Messages: messages, DedupeHash: true,
	})
	if err != nil || !res.Created {
		return "", err
	}
	return res.ID, nil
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
		messages, err := fsx.ReadShared(filepath.Join(dir, "chat-messages.json"))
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
