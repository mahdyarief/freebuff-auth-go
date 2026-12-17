package orca

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

// This is evidence for review only. Never synthesize worker_done or change
// Orca's outcome, even if the coordinator has already fenced a missing report.
func completionCandidate(d evidence, r map[string]any, ids []string) bool {
	if d.Dispatch.TaskID == "" || r["dispatch_scope_complete"] != true || r["state"] != "idle" || r["state_reason"] != "turn-finished" ||
		r["model"] != "Glyph Cluster" || r["screen"] != "idle" || r["draft"] != "empty" || r["mail_count"] != 0 || r["queue_signal"] != false || r["dialog_signal"] != false {
		return false
	}
	switch d.Worker.Stage {
	case "input_accepted":
		return d.Worker.State == "ready" && d.Dispatch.Status == "dispatched" && r["status"] == "dispatch_pending" && len(ids) == 1 && ids[0] == d.Dispatch.ID
	case "abandoned":
		return d.Worker.State == "abandoned" && d.Dispatch.Status == "failed" && d.Dispatch.LastFailure == "abandoned" && len(ids) == 0 && r["status"] == "ready"
	}
	return false
}

func completedTurn(read monitor.Source, r map[string]any, d evidence, since time.Time) bool {
	until := time.Now()
	if d.Worker.Stage == "abandoned" {
		end, err := time.Parse(time.RFC3339Nano, d.Dispatch.CompletedAt)
		if err != nil || end.After(until) {
			return false
		}
		until = end
	}
	sessions, err := read()
	if err != nil {
		return false
	}
	for _, s := range sessions {
		if s.PID != r["pid"] || s.Started != r["started_at"] || s.CWD != r["cwd"] || s.Last != r["last_activity_at"] || s.State != "idle" || s.Reason != "turn-finished" || s.Gateway || s.FreebuffPID <= 0 {
			continue
		}
		if handle(s.PID) != d.Terminal.Handle || !strings.Contains(identity(s), fmt.Sprintf("/%d/", s.FreebuffPID)) {
			return false
		}
		f, err := os.Open(s.LogPath)
		if err != nil {
			return false
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		const limit = 4 << 20
		start := max(int64(0), info.Size()-limit)
		tail := bufio.NewReader(io.NewSectionReader(f, start, info.Size()-start))
		if start > 0 {
			if _, err := tail.ReadString('\n'); err != nil {
				return false
			}
		}
		return hasFinalResponse(tail, s.FreebuffPID, d, since, until)
	}
	return false
}

// Keep only a boolean. The prompt and response must never reach the CLI.
func hasFinalResponse(reader io.Reader, pid int, d evidence, since, until time.Time) bool {
	scan := bufio.NewScanner(reader)
	scan.Buffer(nil, 4<<20)
	marker := "--task-id " + d.Dispatch.TaskID + " --dispatch-id " + d.Dispatch.ID + " --outcome succeeded"
	var response time.Time
	finished := false
	for scan.Scan() {
		var event struct {
			PID       int
			Timestamp time.Time
			Msg       string
			Data      struct {
				Prompt, FullResponse, OutputType string
				ShouldEndTurn                    bool
			}
		}
		if json.Unmarshal(scan.Bytes(), &event) != nil || event.Timestamp.IsZero() {
			return false
		}
		if event.Timestamp.Before(since) {
			continue
		}
		if event.PID != pid || event.Timestamp.After(until) {
			return false
		}
		switch {
		case strings.HasPrefix(event.Msg, "End agent "):
			response = time.Time{}
			finished = false
			if event.Data.ShouldEndTurn && strings.TrimSpace(event.Data.FullResponse) != "" && matchesReportLine(event.Data.Prompt, d.Terminal.Handle, marker) {
				response = event.Timestamp
			}
		case event.Msg == "Main prompt finished":
			finished = event.Data.OutputType == "lastMessage" && !response.IsZero() && !event.Timestamp.Before(response)
			response = time.Time{}
		case strings.HasPrefix(event.Msg, "[send-message] Sending message"), strings.HasPrefix(event.Msg, "Start agent "), strings.HasPrefix(event.Msg, "Agent execution failed"), strings.HasPrefix(event.Msg, "Free session ended"), strings.HasPrefix(event.Msg, "[chat-runtime] Freebuff session over"):
			response = time.Time{}
			finished = false
		}
	}
	return scan.Err() == nil && finished
}

func matchesReportLine(prompt, handle, marker string) bool {
	for _, line := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "--from "+handle+" --type worker_done ") && strings.HasSuffix(line, marker) {
			return true
		}
	}
	return false
}
