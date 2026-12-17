//go:build windows

package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	monitorDialTimeout = 750 * time.Millisecond
	monitorIOTimeout   = 3 * time.Second

	// PIPE_REJECT_REMOTE_CLIENTS rejects connections from other machines.
	monitorPipeRejectRemoteClients = 0x00000008
)

// monitorEndpoint maps the auth home to a deterministic named pipe restricted
// to the current user by ACL. Hashing avoids exposing the home path in the
// global pipe namespace and keeps the name within Windows limits.
func monitorEndpoint(home string) (string, error) {
	if strings.TrimSpace(home) == "" {
		return "", errors.New("gateway monitor: auth home is required")
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", fmt.Errorf("gateway monitor: resolve auth home: %w", err)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(abs))))
	return `\\.\pipe\freebuff-auth-gw-` + hex.EncodeToString(sum[:12]), nil
}

func monitorUTF16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return nil
	}
	return p
}

func monitorPipeSecurityAttributes() (*windows.SecurityAttributes, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("gateway monitor: current user: %w", err)
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, fmt.Errorf("gateway monitor: pipe ACL: %w", err)
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}, nil
}

func monitorNormalizePipeErr(err error) error {
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return io.EOF
	}
	return err
}

// monitorOverlappedOp runs one overlapped pipe operation and waits for it,
// polling for context cancellation so monitor shutdown does not hang.
func monitorOverlappedOp(ctx context.Context, handle windows.Handle, fn func(*windows.Overlapped) error) (uint32, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)
	ol := &windows.Overlapped{}
	ol.HEvent = ev

	callErr := fn(ol)
	if callErr != nil && !errors.Is(callErr, windows.ERROR_IO_PENDING) {
		return 0, monitorNormalizePipeErr(callErr)
	}
	if callErr == nil {
		var done uint32
		gerr := windows.GetOverlappedResult(handle, ol, &done, false)
		if gerr == nil {
			return done, nil
		}
		if !errors.Is(gerr, windows.ERROR_IO_INCOMPLETE) {
			return 0, monitorNormalizePipeErr(gerr)
		}
	}
	for {
		wait, werr := windows.WaitForSingleObject(ev, 100)
		if werr != nil {
			return 0, werr
		}
		if wait == windows.WAIT_OBJECT_0 {
			var done uint32
			if gerr := windows.GetOverlappedResult(handle, ol, &done, false); gerr != nil {
				return 0, monitorNormalizePipeErr(gerr)
			}
			return done, nil
		}
		if ctx.Err() != nil {
			_ = windows.CancelIoEx(handle, ol)
			var done uint32
			_ = windows.GetOverlappedResult(handle, ol, &done, true)
			return 0, ctx.Err()
		}
	}
}

func monitorConnectPipe(ctx context.Context, handle windows.Handle) error {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ev)
	ol := &windows.Overlapped{}
	ol.HEvent = ev

	callErr := windows.ConnectNamedPipe(handle, ol)
	if errors.Is(callErr, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	if callErr != nil && !errors.Is(callErr, windows.ERROR_IO_PENDING) {
		return monitorNormalizePipeErr(callErr)
	}
	for {
		wait, werr := windows.WaitForSingleObject(ev, 100)
		if werr != nil {
			return werr
		}
		if wait == windows.WAIT_OBJECT_0 {
			var done uint32
			return windows.GetOverlappedResult(handle, ol, &done, false)
		}
		if ctx.Err() != nil {
			_ = windows.CancelIoEx(handle, ol)
			var done uint32
			_ = windows.GetOverlappedResult(handle, ol, &done, true)
			return ctx.Err()
		}
	}
}

type monitorPipeRW struct {
	handle windows.Handle
	ctx    context.Context
}

func (p *monitorPipeRW) Read(buf []byte) (int, error) {
	var tmp uint32
	n, err := monitorOverlappedOp(p.ctx, p.handle, func(ol *windows.Overlapped) error {
		return windows.ReadFile(p.handle, buf, &tmp, ol)
	})
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.EOF
	}
	if int(n) > len(buf) {
		n = uint32(len(buf))
	}
	return int(n), nil
}

func (p *monitorPipeRW) Write(buf []byte) (int, error) {
	written := 0
	for len(buf) > 0 {
		chunk := buf
		if len(chunk) > 64*1024 {
			chunk = chunk[:64*1024]
		}
		var tmp uint32
		n, err := monitorOverlappedOp(p.ctx, p.handle, func(ol *windows.Overlapped) error {
			return windows.WriteFile(p.handle, chunk, &tmp, ol)
		})
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrShortWrite
		}
		written += int(n)
		if int(n) > len(buf) {
			buf = nil
		} else {
			buf = buf[n:]
		}
	}
	return written, nil
}

func monitorServeIPC(ctx context.Context, home string, handler func() []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	name, err := monitorEndpoint(home)
	if err != nil {
		return err
	}
	namePtr := monitorUTF16(name)
	if namePtr == nil {
		return errors.New("gateway monitor: invalid pipe name")
	}
	sa, err := monitorPipeSecurityAttributes()
	if err != nil {
		return err
	}

	first := true
	openFlags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | monitorPipeRejectRemoteClients)

	for {
		if ctx.Err() != nil {
			return nil
		}
		flags := openFlags
		if first {
			flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
		}
		h, err := windows.CreateNamedPipe(
			namePtr,
			flags,
			pipeMode,
			windows.PIPE_UNLIMITED_INSTANCES,
			64*1024,
			64*1024,
			0,
			sa,
		)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("gateway monitor: create pipe: %w", err)
		}
		first = false
		if err := monitorConnectPipe(ctx, h); err != nil {
			_ = windows.CloseHandle(h)
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("gateway monitor: connect pipe: %w", err)
		}
		go func(pipe windows.Handle) {
			defer windows.CloseHandle(pipe)
			ioCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			monitorServeStream(ioCtx, &monitorPipeRW{handle: pipe, ctx: ioCtx}, handler)
		}(h)
	}
}

func monitorRoundTrip(ctx context.Context, home string, request []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	name, err := monitorEndpoint(home)
	if err != nil {
		return nil, err
	}
	namePtr := monitorUTF16(name)
	if namePtr == nil {
		return nil, errors.New("gateway monitor: invalid pipe name")
	}

	dialDeadline := time.Now().Add(monitorDialTimeout)
	var handle windows.Handle
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		handle, err = windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED,
			0,
		)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil, err
		}
		if time.Now().After(dialDeadline) {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer windows.CloseHandle(handle)

	ioCtx, cancel := context.WithTimeout(ctx, monitorIOTimeout)
	defer cancel()
	rw := &monitorPipeRW{handle: handle, ctx: ioCtx}
	if _, err := rw.Write(request); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	line, err := newMonitorLineReader(rw, monitorWireLimit).readLine()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return line, nil
}
