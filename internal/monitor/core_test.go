package monitor

import (
	"errors"
	"testing"
)

func TestCore(t *testing.T) {
	dir := t.TempDir()
	read := func() ([]Session, error) {
		return []Session{{CWD: dir, PID: 123, State: "idle"}, {CWD: dir + "-other", PID: 321, State: "working"}}, nil
	}
	t.Setenv("ORCA_CLI_COMMAND", "must-not-run")
	d, code, err := Snapshot(dir, nil, nil, read)
	if err != nil || code != 0 || d["total"] != 1 || d["results"].([]map[string]any)[0]["status"] != "idle" {
		t.Fatal(d, code, err)
	}
	_, code, err = Snapshot("", nil, nil, func() ([]Session, error) { return nil, errors.New("read failed") })
	if err == nil || code != 2 {
		t.Fatal("error lost")
	}
}

func TestReuseRequiresCoverage(t *testing.T) {
	read := func() ([]Session, error) { return nil, nil }
	adapter := func([]Session, string, []string, Source) ([]map[string]any, error) {
		return []map[string]any{{"terminal": "a", "status": "ready"}}, nil
	}
	dir := t.TempDir()
	if _, code, err := Snapshot(dir, []string{"a", "b"}, adapter, read); err == nil || code != 2 {
		t.Fatal("incomplete reply passed")
	}
	for _, path := range []string{"", dir} {
		snap, code, err := Snapshot(path, []string{"a", "a"}, adapter, read)
		if err != nil || code != 0 || snap["results"].([]map[string]any)[0]["reuse_eligible"] != (path != "") {
			t.Fatal(snap, code, err)
		}
	}
}
