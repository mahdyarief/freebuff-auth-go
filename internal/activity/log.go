// Package activity derives whether a freebuff-auth session is working or
// idle from Freebuff's own log.jsonl files and the OS process tree.
//
// Privacy rule: log lines contain private fields (for example userEmail).
// This package extracts only pid, timestamp and msg from a line and never
// stores, returns or prints a raw line or any other field.
package activity

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// State is the activity state of a session.
type State string

const (
	Working State = "working"
	Idle    State = "idle"
	Unknown State = "unknown"
)

// StaleAfter is the safety valve: a working turn whose newest log line is
// older than this (relative to now) becomes Unknown/"stale".
var StaleAfter = 15 * time.Minute

// Result is the detection outcome for one session.
type Result struct {
	State          State
	LastActivityAt time.Time
	ChatID         string
	FreebuffPID    int
	LogPath        string `json:"-"`
	Reason         string
}

// Input is everything Detect needs; the caller fills it from a run record
// and an account.
type Input struct {
	PID        int
	ProfileDir string
	CWD        string
	StartedAt  time.Time
	ChatID     string
}

// Conversation boundary prefixes. Keep the event sets in this one table:
// Freebuff's log messages are undocumented, so a format change must degrade
// to Unknown, never to a wrong Idle.
var (
	startPrefixes = []string{
		"[send-message] Sending message",
		"Start agent ",
	}
	endPrefixes = []string{
		"Main prompt finished",
		"[message-queue] Processing lock released",
		"Agent execution failed",
		"Free session ended in AI SDK stream",
		"[chat-runtime] Freebuff session over",
	}
	// Housekeeping lines follow a turn but are not work; they are skipped,
	// not treated as boundaries.
	housekeepingPrefixes = []string{
		"Conversation summary",
		"Compaction",
		"Context compaction",
	}
)

// logLine holds only the fields detection needs. Any other field in the
// raw line (userEmail and others) is discarded by parseLine.
type logLine struct {
	PID int
	TS  time.Time
	Msg string
}

// flexTime accepts an RFC 3339/ISO string or a numeric epoch timestamp
// (seconds or milliseconds), which are the forms pino-style logs emit.
type flexTime struct{ time.Time }

func (f *flexTime) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "null" || s == "" {
		return nil
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		if str == "" {
			return nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02T15:04:05"} {
			if t, err := time.Parse(layout, str); err == nil {
				f.Time = t
				return nil
			}
		}
		return errors.New("activity: unrecognized timestamp format")
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	// Heuristic: values >= 1e11 are milliseconds (or finer), else seconds.
	if n >= 1e11 {
		sec := int64(n / 1000)
		nsec := int64((n - float64(sec*1000)) * 1e6)
		f.Time = time.Unix(sec, nsec).UTC()
	} else {
		sec := int64(n)
		nsec := int64((n - float64(sec)) * 1e9)
		f.Time = time.Unix(sec, nsec).UTC()
	}
	return nil
}

type rawLine struct {
	PID       int      `json:"pid"`
	Timestamp flexTime `json:"timestamp"`
	Msg       string   `json:"msg"`
}

// parseLine extracts pid, timestamp and msg from one log line. It returns
// ok=false for blank or malformed lines. No other field survives parsing.
func parseLine(line []byte) (logLine, bool) {
	if len(strings.TrimSpace(string(line))) == 0 {
		return logLine{}, false
	}
	var raw rawLine
	if err := json.Unmarshal(line, &raw); err != nil {
		return logLine{}, false
	}
	return logLine{PID: raw.PID, TS: raw.Timestamp.Time, Msg: raw.Msg}, true
}

// tailLines reads at most the last maxBytes of path and returns its complete
// lines. When the window starts mid-file, the partial first line is dropped.
func tailLines(path string, maxBytes int64) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	var start int64
	if size > maxBytes {
		start = size - maxBytes
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}
	}
	r := bufio.NewReader(f)
	if start > 0 {
		// Discard the partial line up to the first newline.
		if _, err := r.ReadBytes('\n'); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
	}
	var lines []string
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			s := strings.TrimRight(string(line), "\r\n")
			if s != "" {
				lines = append(lines, s)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	return lines, nil
}

func hasAnyPrefix(msg string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(msg, p) {
			return true
		}
	}
	return false
}

// classify scans lines backwards for the newest turn boundary. It returns
// the state, the short reason, and applies the StaleAfter safety valve.
func classify(lines []logLine, now time.Time) (State, string) {
	if len(lines) == 0 {
		return Unknown, "unrecognized"
	}
	state, reason := Unknown, "unrecognized"
	for i := len(lines) - 1; i >= 0; i-- {
		msg := lines[i].Msg
		if hasAnyPrefix(msg, housekeepingPrefixes) {
			continue
		}
		if hasAnyPrefix(msg, startPrefixes) {
			state, reason = Working, "turn-started"
			break
		}
		if hasAnyPrefix(msg, endPrefixes) {
			state, reason = Idle, "turn-finished"
			break
		}
	}
	if state == Working {
		newest := lines[len(lines)-1].TS
		if !newest.IsZero() && !now.IsZero() && now.Sub(newest) > StaleAfter {
			return Unknown, "stale"
		}
	}
	return state, reason
}

// readCandidate reads and parses the tail of one candidate log file.
//
// Real log lines can exceed 64 KiB (mid-turn lines reach ~1.3 MiB). A small
// tail window that starts inside such a line drops it as partial, which
// could leave no complete line at all. So widen the window step by step
// until a complete line parses and either a turn boundary is visible or
// the read reached the start of the file. The window is capped at 4 MiB.
var tailWindows = []int64{64 << 10, 256 << 10, 1 << 20, 4 << 20}

func hasBoundary(lines []logLine) bool {
	for _, l := range lines {
		if hasAnyPrefix(l.Msg, housekeepingPrefixes) {
			continue
		}
		if hasAnyPrefix(l.Msg, startPrefixes) || hasAnyPrefix(l.Msg, endPrefixes) {
			return true
		}
	}
	return false
}

func readCandidate(path string) ([]logLine, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	var out []logLine
	for _, size := range tailWindows {
		raw, err := tailLines(path, size)
		if err != nil {
			return nil, false
		}
		out = out[:0]
		for _, l := range raw {
			if parsed, ok := parseLine([]byte(l)); ok {
				out = append(out, parsed)
			}
		}
		if len(out) > 0 && (info.Size() <= size || hasBoundary(out)) {
			return out, true
		}
	}
	return out, len(out) > 0
}
