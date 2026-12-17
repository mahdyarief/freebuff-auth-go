package gateway

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckDirectFreebuffSnapshot(t *testing.T) {
	uid := directSelfUID()
	launcher := directProc{PID: 100, PPID: 1, Comm: "freebuff-auth", Exe: "/usr/bin/freebuff-auth", UID: uid, UIDKnown: true}
	shell := directProc{PID: 50, PPID: 1, Comm: "bash", Exe: "/bin/bash", UID: uid, UIDKnown: true}
	fbManaged := directProc{PID: 200, PPID: 100, Comm: "freebuff", Exe: "/usr/bin/freebuff", UID: uid, UIDKnown: true}
	fbDirect := directProc{PID: 300, PPID: 50, Comm: "freebuff", Exe: "/usr/bin/freebuff", UID: uid, UIDKnown: true}
	fbDirectByExe := directProc{PID: 301, PPID: 50, Comm: "node", Exe: "/usr/bin/freebuff", UID: uid, UIDKnown: true}
	gatewayProc := directProc{PID: 400, PPID: 100, Comm: "freebuff-auth", Exe: "/usr/bin/freebuff-auth", UID: uid, UIDKnown: true}
	testBinary := directProc{PID: 500, PPID: 50, Comm: "gateway.test", Exe: "/tmp/go-build/gateway.test", UID: uid, UIDKnown: true}
	fbOtherUser := directProc{PID: 600, PPID: 1, Comm: "freebuff", Exe: "/usr/bin/freebuff", UID: uid + 1, UIDKnown: true}
	fbUnknownOwner := directProc{PID: 601, PPID: 1, Comm: "freebuff", Exe: "/usr/bin/freebuff", UIDKnown: false}

	tests := []struct {
		name    string
		procs   []directProc
		wantErr string
	}{
		{"empty", nil, ""},
		{"managed only", []directProc{shell, launcher, fbManaged}, ""},
		{"gateway and tests ignored", []directProc{shell, launcher, gatewayProc, testBinary}, ""},
		{"other user's freebuff ignored", []directProc{shell, fbOtherUser}, ""},
		{"direct freebuff rejected", []directProc{shell, launcher, fbManaged, fbDirect}, "running outside freebuff-auth"},
		{"direct freebuff by exe rejected", []directProc{shell, fbDirectByExe}, "running outside freebuff-auth"},
		{"unknown owner fails closed", []directProc{shell, fbUnknownOwner}, "cannot verify ownership"},
		{"missing ancestor fails closed", []directProc{{PID: 700, PPID: 999, Comm: "freebuff", Exe: "/usr/bin/freebuff", UID: uid, UIDKnown: true}}, "ancestor 999 missing"},
		{"ancestor cycle fails closed", []directProc{
			{PID: 701, PPID: 702, Comm: "x", UID: uid, UIDKnown: true},
			{PID: 702, PPID: 701, Comm: "y", UID: uid, UIDKnown: true},
			{PID: 703, PPID: 701, Comm: "freebuff", UID: uid, UIDKnown: true},
		}, "ancestor cycle"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkDirectFreebuffSnapshot(directSnapshot{Procs: tc.procs})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestCheckDirectFreebuffSnapshotScanError(t *testing.T) {
	err := checkDirectFreebuffSnapshot(directSnapshot{Err: errors.New("boom")})
	if err == nil || !strings.Contains(err.Error(), "cannot verify direct Freebuff processes") {
		t.Fatalf("error = %v, want scan failure", err)
	}
}

func TestCheckDirectFreebuffUsesScanner(t *testing.T) {
	orig := directProcScanner
	defer func() { directProcScanner = orig }()
	directProcScanner = func() (directSnapshot, error) {
		return directSnapshot{Err: errDirectUnsupported}, nil
	}
	if err := checkDirectFreebuff(); err == nil {
		t.Fatal("expected fail-closed error when scanner fails")
	}
	directProcScanner = func() (directSnapshot, error) {
		return directSnapshot{}, nil
	}
	if err := checkDirectFreebuff(); err != nil {
		t.Fatalf("unexpected error with empty snapshot: %v", err)
	}
}
