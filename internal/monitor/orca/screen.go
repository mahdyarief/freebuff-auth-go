package orca

import (
	"regexp"
	"strings"
)

var (
	warning      = regexp.MustCompile("(?i)driven by another agent|account warning|warning on your account|press enter to login|some questions for you")
	queued       = regexp.MustCompile(`(?i)\bqueued\b|\bqueue[: ]+\d+|high demand . in line`)
	expired      = regexp.MustCompile("(?i)session (over|expired)")
	busy         = regexp.MustCompile(`(?i)add to the current task|(?:working|thinking|connecting|retrying)\.\.\.`)
	upper        = regexp.MustCompile("^╭─+╮$")
	lower        = regexp.MustCompile("^╰─+╯$")
	timer        = regexp.MustCompile(`(?i)^((?:\d+[hms]\s*)+left|unlimited)\b.*End session`)
	nonzero      = regexp.MustCompile("[1-9]")
	footerMarker = regexp.MustCompile(`/model\s+to\s+change\s*·\s*Chat:`)
	modelName    = regexp.MustCompile(`^(Glyph Cluster|DeepSeek [a-zA-Z0-9. -]{1,48})\s*·`)
)

type screen struct {
	State, Model, Remaining, Draft string
	Queued, Dialog                 bool
}

func parseScreen(lines []string) screen {
	var s screen
	top, bottom := -1, -1
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if upper.MatchString(line) {
			top = i
		}
		if lower.MatchString(line) {
			bottom = i
		}
		if m := timer.FindStringSubmatch(line); m != nil {
			s.Remaining = m[1]
		}
	}
	footer := strings.Join(strings.Fields(strings.Join(lines[bottom+1:], " ")), " ")
	if m := modelName.FindStringSubmatch(footer); m != nil {
		s.Model = strings.TrimSpace(m[1])
	}
	text := strings.Join(lines, " ")
	s.Draft = "unknown"
	s.Queued = queued.MatchString(text)
	s.Dialog = warning.MatchString(text)
	if top >= 0 && bottom > top+1 {
		var body []string
		for _, line := range lines[top+1 : bottom] {
			body = append(body, strings.Trim(strings.TrimSpace(line), "│ "))
		}
		prompt := strings.TrimLeft(strings.Join(strings.Fields(strings.Join(body, " ")), " "), "▍ ")
		s.Draft = "possible"
		if prompt == "Enter a coding task or / for commands" {
			s.Draft = "empty"
		}
	}
	switch {
	case expired.MatchString(text):
		s.State = "expired"
	case s.Dialog:
		s.State = "warning_or_dialog"
	case s.Queued:
		s.State = "queue_signal"
	case busy.MatchString(strings.Join(lines[max(0, len(lines)-10):], " ")):
		s.State = "busy"
	case s.Draft == "possible":
		s.State = "draft_or_dialog"
	case top < 1:
		s.State = "no_composer"
	case bottom <= top:
		s.State = "incomplete_composer"
	case s.Model != "" && s.Model != "Glyph Cluster":
		s.State = "other_model"
	case s.Model == "" || !footerMarker.MatchString(footer):
		s.State = "model_or_footer_unknown"
	default:
		switch {
		case s.Draft != "empty":
			s.State = "incomplete_composer"
		case !timer.MatchString(strings.TrimSpace(lines[top-1])):
			s.State = "time_unknown"
		case !strings.EqualFold(s.Remaining, "unlimited") && !nonzero.MatchString(s.Remaining):
			s.State = "expired"
		default:
			s.State = "idle"
		}
	}
	return s
}
