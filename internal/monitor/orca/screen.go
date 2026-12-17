package orca

import (
	"regexp"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

var (
	foldedCard   = regexp.MustCompile(`📄\s*[0-9][0-9,. ]*\s+chars?\b`)
	zeroHours    = regexp.MustCompile(`(?i)\b0+:00\s*/\s*[0-9]+:[0-9]{2} hours remaining\b`)
	timerHint    = regexp.MustCompile(`(?i)\bleft\b|end session|expiring|unlimited`)
	exhausted    = regexp.MustCompile(`(?i)\b(?:out of credits|credits exhausted|insufficient credits)\b`)
	retryControl = regexp.MustCompile(`(?i)^press enter to retry[.!]?$`)
	transient    = regexp.MustCompile(`(?i)^(?:connection lost|network error|request timed out|temporary server error)[.!]?$`)

	warning      = regexp.MustCompile("(?i)driven by another agent|account warning|warning on your account|press enter to login|some questions for you")
	queued       = regexp.MustCompile(`(?i)\bqueued\b|\bqueue[: ]+\d+|high demand . in line`)
	expired      = regexp.MustCompile("(?i)session (over|expired)")
	busy         = regexp.MustCompile(`(?i)add to the current task|(?:working|thinking|connecting|retrying)\.\.\.`)
	upper        = regexp.MustCompile("^╭─+╮$")
	lower        = regexp.MustCompile("^╰─+╯$")
	timer        = regexp.MustCompile(`(?i)^((?:(?:\d+[hms]\s*)+|[0-9]{1,2}:[0-5][0-9]\s+)left|unlimited)\b.*End session`)
	footerMarker = regexp.MustCompile(`/model\s+to\s+change\s*·\s*Chat:`)
	modelName    = regexp.MustCompile(`^(Glyph Cluster|DeepSeek [a-zA-Z0-9. -]{1,48})\s*·`)
)

type screen struct {
	State, Model, Remaining, Draft string
	Cursor                         bool
	Queued, Dialog, Untimed        bool
	ContextUsed                    int
	InputHash, Card                string
}

func parseScreen(lines []string) screen {
	s := screen{ContextUsed: -1}
	top, bottom := -1, -1
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if upper.MatchString(line) {
			top = i
		}
		if lower.MatchString(line) {
			bottom = i
		}
	}
	footer := strings.Join(strings.Fields(strings.Join(lines[bottom+1:], " ")), " ")
	if m := modelName.FindStringSubmatch(footer); m != nil {
		s.Model = strings.TrimSpace(m[1])
	}
	if top > 0 {
		s.Untimed = monitor.Unmetered(s.Model) && footerMarker.MatchString(footer) && !timerHint.MatchString(strings.Join(lines[max(0, top-3):top], " "))
		if m := timer.FindStringSubmatch(strings.TrimSpace(lines[top-1])); m != nil {
			s.ContextUsed = contextPercent(lines[top-1])
			s.Remaining = m[1]
		}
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
		s.Cursor = strings.HasPrefix(strings.TrimSpace(strings.Join(body, " ")), "▍Enter a coding task")
		prompt := strings.TrimLeft(strings.Join(strings.Fields(strings.Join(body, " ")), " "), "▍ ")
		if footerMarker.MatchString(footer) {
			for i, line := range body {
				body[i] = strings.TrimSuffix(strings.TrimPrefix(line, "▍"), "▍")
			}
			s.InputHash = composerHash(body)
		}
		s.Draft = "possible"
		if foldedCard.MatchString(prompt) {
			s.Draft = "folded"
			if footerMarker.MatchString(footer) {
				s.Card = prompt
			}
			s.InputHash = ""
		} else if prompt == "Enter a coding task or / for commands" {
			s.Draft = "empty"
		}
	}
	switch {
	case exhausted.MatchString(text) || zeroHours.MatchString(text) && !monitor.Unmetered(s.Model):
		s.State = "credits_exhausted"
	case expired.MatchString(text) || top > 0 && strings.HasPrefix(strings.TrimSpace(lines[top-1]), "expiring…") || remainingSeconds(s.Remaining) == 0:
		s.State = "expired"
	case s.Dialog:
		s.State = "warning_or_dialog"
	case s.Queued:
		s.State = "queue_signal"
	case busy.MatchString(strings.Join(lines[max(0, len(lines)-10):], " ")):
		s.State = "busy"
	case s.Draft == "folded":
		s.State = "folded_draft"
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
		case !s.Untimed && s.Remaining == "":
			s.State = "time_unknown"
		case top >= 2 && retryControl.MatchString(strings.TrimSpace(lines[top-2])):
			s.State = "warning_or_dialog"
			s.Dialog = true
			if top >= 3 && transient.MatchString(strings.TrimSpace(lines[top-3])) {
				s.State = "retry_prompt"
				s.Dialog = false
			}
		default:
			s.State = "idle"
		}
	}
	return s
}
