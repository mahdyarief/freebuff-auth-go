package credits

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// FreebucksPerHour is how Freebuff turns Freebucks into the "hours" users see:
// one hour is 5 Freebucks, the price of an hour on the cheapest metered model.
// A pricier model (say "3x") uses 3 hours of balance per session hour. The
// server still sends Freebucks; only display converts. Mirrors
// FREEBUCKS_PER_HOUR in CodebuffAI/codebuff common/src/util/freebuff-hours.ts.
const FreebucksPerHour = 5

// Minutes is a Freebucks amount as whole minutes of balance, rounded down so a
// balance never reads as more than it buys, and never negative.
func Minutes(freebucks float64) int {
	if math.IsNaN(freebucks) || math.IsInf(freebucks, 0) || freebucks <= 0 {
		return 0
	}
	return int(math.Floor(freebucks*60/FreebucksPerHour + 1e-9))
}

// HoursClock renders Freebucks as hours:minutes, the way Freebuff does:
// 15 -> "3:00", 1 -> "0:12", 6250 -> "1,250:00".
func HoursClock(freebucks float64) string {
	m := Minutes(freebucks)
	return fmt.Sprintf("%s:%02d", groupThousands(m/60), m%60)
}

// HoursCell turns a Bucks cell from Format ("42", "42*", "∞", "—", "!auth")
// into the matching hours cell. Cells without a number stay empty.
func HoursCell(bucks string) string {
	if bucks == "∞" {
		return "∞"
	}
	cached := strings.HasSuffix(bucks, "*")
	v, err := strconv.ParseFloat(strings.TrimSuffix(bucks, "*"), 64)
	if err != nil {
		return ""
	}
	out := HoursClock(v)
	if cached {
		out += "*"
	}
	return out
}

func groupThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ResetIn renders an ISO reset instant relative to now, compactly for table
// cells: "1h 36m", "26m", "<1m", "now". Unparseable or empty input is "".
func ResetIn(iso string, now time.Time) string {
	if iso == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return ""
	}
	d := t.Sub(now)
	switch {
	case d <= 0:
		return "now"
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	default:
		return fmt.Sprintf("%dh %dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	}
}
