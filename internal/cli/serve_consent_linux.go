//go:build linux

package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// sessionConsentBusy ensures at most one prompt is pending. A concurrent
// request is denied instead of queued, so approvals can never pile up.
var sessionConsentBusy atomic.Bool

// newSessionConsent returns the native-provider consent callback. It shows one
// explicit prompt on the controlling terminal and accepts only "yes". No
// terminal, the sandbox, a cancelled context or a concurrent prompt denies.
func newSessionConsent() func(context.Context, string) bool {
	return sessionConsentPrompt
}

func sessionConsentPrompt(ctx context.Context, model string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if sandbox.Enabled() {
		return false
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	if !sessionConsentBusy.CompareAndSwap(false, true) {
		return false
	}
	defer sessionConsentBusy.Store(false)
	if ctx.Err() != nil {
		return false
	}

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer tty.Close()
	fd := int(tty.Fd())
	if !term.IsTerminal(fd) {
		return false
	}

	// Drop stale input typed before the prompt so it can never approve.
	_ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH)

	if model == "" {
		model = "freebuff-auto"
	}
	fmt.Fprintf(tty, "Freebuff gateway: start one Freebuff session with model %q? This may spend Freebucks from your wallet. Type yes to allow: ", model)

	line, ok := readTTYLine(ctx, tty, fd)
	_ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH)
	if !ok {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(line), "yes")
}

// readTTYLine waits for one line while polling the cancelled context every
// 100ms, so a shutdown never leaves the prompt blocked.
func readTTYLine(ctx context.Context, tty *os.File, fd int) (string, bool) {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	one := make([]byte, 1)
	var buf []byte
	for {
		if ctx.Err() != nil {
			return "", false
		}
		n, err := unix.Poll(fds, 100)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return "", false
		}
		if n == 0 {
			continue
		}
		got, rerr := tty.Read(one)
		if got <= 0 {
			if rerr != nil && strings.Contains(rerr.Error(), "again") {
				continue
			}
			return "", false
		}
		switch c := one[0]; c {
		case '\n':
			return string(buf), true
		case '\r', 0x08, 0x7f:
			if c != '\r' && len(buf) > 0 {
				buf = buf[:len(buf)-1]
			}
		default:
			buf = append(buf, c)
			if len(buf) > 32 {
				return "", false
			}
		}
	}
}
