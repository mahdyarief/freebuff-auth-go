package gateway

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// directProc is one process in a snapshot. Populated from the OS process
// table on Linux; tests inject fixtures so no real processes are needed.
type directProc struct {
	PID      int
	PPID     int
	Comm     string
	Exe      string
	UID      int
	UIDKnown bool
}

// directSnapshot is the result of a process-table scan. Err means the scan
// cannot be trusted; the checker fails closed.
type directSnapshot struct {
	Procs []directProc
	Err   error
}

// directProcScanner returns the process table. Tests replace it with a
// fixture snapshot.
var directProcScanner = scanDirectProcs

var errDirectUnsupported = errors.New("gateway: direct Freebuff detection unsupported on this OS")

// checkDirectFreebuff rejects when a same-user Freebuff process is running
// outside a freebuff-auth managed process tree. It fails closed when the
// process table cannot be scanned or ownership/ancestry cannot be verified.
func checkDirectFreebuff() error {
	snap, err := directProcScanner()
	if err != nil {
		return fmt.Errorf("gateway: cannot verify direct Freebuff processes: %w", err)
	}
	return checkDirectFreebuffSnapshot(snap)
}

// checkDirectFreebuffSnapshot decides over an injected snapshot.
func checkDirectFreebuffSnapshot(snap directSnapshot) error {
	if snap.Err != nil {
		return fmt.Errorf("gateway: cannot verify direct Freebuff processes: %w", snap.Err)
	}
	byPID := make(map[int]directProc, len(snap.Procs))
	for _, p := range snap.Procs {
		byPID[p.PID] = p
	}
	for _, p := range snap.Procs {
		if !isFreebuffProcess(p) {
			continue
		}
		if !p.UIDKnown {
			return fmt.Errorf("gateway: cannot verify ownership of Freebuff process %d", p.PID)
		}
		if p.UID != directSelfUID() {
			// Another user's process is out of scope.
			continue
		}
		managed, err := directIsManaged(p, byPID)
		if err != nil {
			return fmt.Errorf("gateway: cannot verify ancestry of Freebuff process %d: %w", p.PID, err)
		}
		if !managed {
			return fmt.Errorf("gateway: direct Freebuff process %d is running outside freebuff-auth; close it before using --native", p.PID)
		}
	}
	return nil
}

func directBase(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.TrimSuffix(s, " (deleted)")
	return strings.ToLower(filepath.Base(s))
}

// isFreebuffProcess matches the official Freebuff binary by comm or exe.
// freebuff-auth / freebuff-switch and Go test binaries never match.
func isFreebuffProcess(p directProc) bool {
	for _, name := range []string{directBase(p.Comm), directBase(p.Exe)} {
		if name == "freebuff" || name == "freebuff.exe" {
			return true
		}
	}
	return false
}

func isManagedLauncher(p directProc) bool {
	for _, name := range []string{directBase(p.Comm), directBase(p.Exe)} {
		switch name {
		case "freebuff-auth", "freebuff-auth.exe", "freebuff-switch", "freebuff-switch.exe":
			return true
		}
	}
	return false
}

// directIsManaged walks p's ancestor chain. A freebuff process is managed
// only when a freebuff-auth launcher is a strict ancestor. A missing or
// cyclic ancestor chain is unverifiable and returns an error (fail closed).
func directIsManaged(p directProc, byPID map[int]directProc) (bool, error) {
	seen := map[int]bool{p.PID: true}
	cur := p
	for {
		if cur.PPID <= 0 {
			return false, nil
		}
		if cur.PPID == 1 && cur.PPID == cur.PID {
			return false, nil
		}
		parent, ok := byPID[cur.PPID]
		if !ok {
			if cur.PPID == 1 {
				// Init is not managed and need not be in the fixture.
				return false, nil
			}
			return false, fmt.Errorf("ancestor %d missing from snapshot", cur.PPID)
		}
		if isManagedLauncher(parent) {
			return true, nil
		}
		if seen[parent.PID] {
			return false, fmt.Errorf("ancestor cycle at %d", parent.PID)
		}
		seen[parent.PID] = true
		cur = parent
	}
}
