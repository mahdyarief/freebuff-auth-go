//go:build linux

package gateway

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func directSelfUID() int {
	return os.Geteuid()
}

// scanDirectProcs walks /proc. Any process whose identity cannot be read is
// reported with UIDKnown=false so the checker fails closed.
func scanDirectProcs() (directSnapshot, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return directSnapshot{}, err
	}
	var procs []directProc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		base := filepath.Join("/proc", e.Name())
		stat, err := os.ReadFile(filepath.Join(base, "stat"))
		if err != nil {
			continue // exited between listing and reading
		}
		comm, ppid, ok := parseDirectStat(string(stat))
		if !ok {
			continue
		}
		p := directProc{PID: pid, PPID: ppid, Comm: comm}
		if exe, err := os.Readlink(filepath.Join(base, "exe")); err == nil {
			p.Exe = exe
		}
		if uid, ok := readProcUID(base); ok {
			p.UID = uid
			p.UIDKnown = true
		}
		procs = append(procs, p)
	}
	return directSnapshot{Procs: procs}, nil
}

// parseDirectStat returns the comm field (inside parens) and ppid.
func parseDirectStat(data string) (comm string, ppid int, ok bool) {
	open := strings.IndexByte(data, '(')
	closeIdx := strings.LastIndexByte(data, ')')
	if open < 0 || closeIdx <= open {
		return "", 0, false
	}
	comm = data[open+1 : closeIdx]
	after := strings.Fields(data[closeIdx+1:])
	if len(after) < 2 {
		return "", 0, false
	}
	ppid, err := strconv.Atoi(after[1])
	if err != nil {
		return "", 0, false
	}
	return comm, ppid, true
}

// readProcUID reads the effective UID from /proc/<pid>/status.
func readProcUID(pidDir string) (int, bool) {
	data, err := os.ReadFile(filepath.Join(pidDir, "status"))
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return 0, false
		}
		uid, err := strconv.Atoi(fields[2]) // effective UID
		if err != nil {
			return 0, false
		}
		return uid, true
	}
	return 0, false
}
