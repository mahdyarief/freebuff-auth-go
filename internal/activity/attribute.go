package activity

import (
	"os"
	"path/filepath"
	"sort"
	"time"
)

// noLogIdleAfter: a session older than this with no candidate log is Idle.
// startSkew tolerates clock/file-system skew for candidates created just
// before the recorded start time.
const (
	noLogIdleAfter = 30 * time.Second
	startSkew      = 5 * time.Second
)

type candidate struct {
	chatID string
	path   string
	mtime  time.Time
	lines  []logLine
}

func (c candidate) newest() logLine {
	if len(c.lines) == 0 {
		return logLine{}
	}
	return c.lines[len(c.lines)-1]
}

func (c candidate) newestTS() time.Time {
	if ts := c.newest().TS; !ts.IsZero() {
		return ts
	}
	return c.mtime
}

// candidatesFor finds candidate chat logs: the recorded chat (if any) under
// any project, union chats in this cwd's project whose log was written at
// or after StartedAt-5s.
func candidatesFor(in Input) ([]candidate, bool) {
	if in.ProfileDir == "" {
		return nil, false
	}
	seen := map[string]bool{}
	var out []candidate
	add := func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return
		}
		chatID := filepath.Base(filepath.Dir(path))
		out = append(out, candidate{chatID: chatID, path: path, mtime: info.ModTime()})
	}

	base := ""
	if in.CWD != "" {
		base = filepath.Base(in.CWD)
	}

	if in.ChatID != "" {
		// <ProfileDir>/projects/*/chats/<ChatID>/log.jsonl
		matches, _ := filepath.Glob(filepath.Join(in.ProfileDir, "projects", "*", "chats", in.ChatID, "log.jsonl"))
		for _, m := range matches {
			add(m)
		}
		if base != "" {
			add(filepath.Join(in.ProfileDir, "projects", base, "chats", in.ChatID, "log.jsonl"))
		}
	}

	if base != "" {
		pattern := filepath.Join(in.ProfileDir, "projects", base, "chats", "*", "log.jsonl")
		matches, _ := filepath.Glob(pattern)
		cutoff := in.StartedAt.Add(-startSkew)
		for _, m := range matches {
			info, err := os.Stat(m)
			if err != nil {
				continue
			}
			if !in.StartedAt.IsZero() && info.ModTime().Before(cutoff) {
				continue
			}
			add(m)
		}
	}

	loaded := out[:0]
	unreadableCount := 0
	for _, c := range out {
		if lines, ok := readCandidate(c.path); ok {
			c.lines = lines
			loaded = append(loaded, c)
		} else {
			unreadableCount++
		}
	}
	return loaded, unreadableCount > 0
}

// Detect reports the activity state of one session. tree may be nil (then
// peers decides attribution); peers is the number of live sessions sharing
// this profile-projects path and cwd basename.
func Detect(in Input, tree ProcTree, peers int, now time.Time) Result {
	if now.IsZero() {
		now = time.Now()
	}
	cands, hasUnreadable := candidatesFor(in)

	if len(cands) == 0 {
		// A candidate log exists in the mtime window but no line parses
		// (oversize line or corrupt). Say Unknown, never Idle/no-log.
		if hasUnreadable {
			return Result{State: Unknown, Reason: "unreadable"}
		}
		if in.StartedAt.IsZero() {
			return Result{State: Unknown, Reason: "no-log"}
		}
		if now.Sub(in.StartedAt) > noLogIdleAfter {
			return Result{State: Idle, Reason: "no-log"}
		}
		return Result{State: Unknown, Reason: "no-log"}
	}

	// Newest first, by newest log timestamp (mtime fallback).
	sort.SliceStable(cands, func(i, j int) bool {
		return cands[i].newestTS().After(cands[j].newestTS())
	})

	var chosen *candidate
	if tree != nil {
		desc := tree.Descendants(in.PID)
		for i := range cands {
			if pid := cands[i].newest().PID; pid != 0 && desc[pid] {
				chosen = &cands[i]
				break
			}
		}
		if chosen == nil {
			return Result{State: Unknown, Reason: "ambiguous"}
		}
	} else if peers <= 1 {
		chosen = &cands[0]
	} else {
		return Result{State: Unknown, Reason: "ambiguous"}
	}

	state, reason := classify(chosen.lines, now)
	newest := chosen.newest()
	return Result{
		State:          state,
		LastActivityAt: newest.TS,
		ChatID:         chosen.chatID,
		FreebuffPID:    newest.PID,
		LogPath:        chosen.path,
		Reason:         reason,
	}
}
