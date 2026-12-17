//go:build linux

package gateway

import "testing"

func TestParseDirectStat(t *testing.T) {
	comm, ppid, ok := parseDirectStat("123 (freebuff) S 45 1 1 0 -1 4194304")
	if !ok || comm != "freebuff" || ppid != 45 {
		t.Fatalf("parseDirectStat = %q %d %v", comm, ppid, ok)
	}
	comm, ppid, ok = parseDirectStat("123 (weird (name)) S 7 1")
	if !ok || comm != "weird (name)" || ppid != 7 {
		t.Fatalf("parseDirectStat nested = %q %d %v", comm, ppid, ok)
	}
	if _, _, ok := parseDirectStat("garbage"); ok {
		t.Fatal("expected parse failure")
	}
}
