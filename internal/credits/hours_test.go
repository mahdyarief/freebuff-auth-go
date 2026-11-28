package credits

import "testing"

// Freebuff shows balances as hours: 1 hour = 5 Freebucks, rounded down to the
// minute (common/src/util/freebuff-hours.ts).
func TestHoursClock(t *testing.T) {
	cases := []struct {
		freebucks float64
		want      string
		minutes   int
	}{
		{0, "0:00", 0},
		{1, "0:12", 12},
		{5, "1:00", 60},
		{13.3, "2:39", 159}, // 159.6 min, rounded down
		{15, "3:00", 180},
		{-4, "0:00", 0},
		{6250, "1,250:00", 75000},
	}
	for _, c := range cases {
		if got := HoursClock(c.freebucks); got != c.want {
			t.Errorf("HoursClock(%v) = %q, want %q", c.freebucks, got, c.want)
		}
		if got := Minutes(c.freebucks); got != c.minutes {
			t.Errorf("Minutes(%v) = %d, want %d", c.freebucks, got, c.minutes)
		}
	}
}

func TestHoursCell(t *testing.T) {
	cases := map[string]string{
		"15":    "3:00",
		"15*":   "3:00*",
		"2.5":   "0:30",
		"0":     "0:00",
		"∞":     "∞",
		"—":     "",
		"!auth": "",
		"":      "",
	}
	for in, want := range cases {
		if got := HoursCell(in); got != want {
			t.Errorf("HoursCell(%q) = %q, want %q", in, got, want)
		}
	}
}
