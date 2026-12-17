package orca

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var percentage = regexp.MustCompile(`\(([0-9]{1,3})%\)`)

func contextPercent(line string) int {
	if m := percentage.FindStringSubmatch(line); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return -1
}
func remainingSeconds(left string) int {
	if strings.EqualFold(left, "unlimited") {
		return 1 << 30
	}
	if m, sec, ok := strings.Cut(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(left), "left")), ":"); ok {
		minutes, e := strconv.Atoi(m)
		seconds, e2 := strconv.Atoi(sec)
		if e != nil || e2 != nil || seconds < 0 || seconds > 59 || len(sec) != 2 || minutes < 0 {
			return -1
		}
		return 60*minutes + seconds
	}
	d, err := time.ParseDuration(strings.ReplaceAll(strings.TrimSuffix(strings.ToLower(left), "left"), " ", ""))
	if err != nil {
		return -1
	}
	return int(d.Seconds())
}
func hasChild(id string) bool {
	parts := strings.Split(id, "/")
	if len(parts) != 3 {
		return false
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil || n <= 0 {
		return true
	}
	samples := map[int]string{}
	for _, pid := range children(n) {
		// Freebuff keeps a terminal reset helper alive even before the first turn.
		cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err == nil && bytes.HasPrefix(bytes.TrimPrefix(cmd, []byte("/bin/")), []byte("sh\x00-c\x00cat >/dev/null 2>&1; printf '")) {
			sub := children(pid)
			if len(sub) == 1 && procStat(sub[0], "cat") != nil {
				continue
			}
		}
		sample := helperSample(pid, 0)
		if sample == "" {
			return true
		}
		samples[pid] = sample
	}
	return !idleHelpers(samples)
}

// Never authorize a collapsed paste by its character count or prefix.
func composerHash(lines []string) string {
	text := strings.Trim(strings.Join(lines, "\n"), "\n")
	if strings.TrimSpace(text) == "" || strings.ContainsAny(text, "📄…▍") {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}
