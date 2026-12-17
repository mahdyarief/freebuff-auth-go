package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	monitorRequestLine = "GET\n"

	// monitorIPCSockName is the Unix socket file name (the Windows endpoint is
	// a named pipe).
	monitorIPCSockName = "m.sock"

	// monitorRefreshInterval is the live dashboard refresh period.
	monitorRefreshInterval = time.Second

	// monitorWireLimit caps a single IPC response line so a broken peer cannot
	// force unbounded memory use.
	monitorWireLimit = 8 << 20
)

type monitorResponse struct {
	OK       bool            `json:"ok"`
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
	Error    string          `json:"error,omitempty"`
}

// ServeMonitor serves read-only monitor snapshots on a local, owner-only IPC
// endpoint under home. It never talks to upstream and never mutates gateway or
// account state: each request serializes the map returned by snapshot. The
// server stops when ctx is cancelled.
func ServeMonitor(ctx context.Context, home string, snapshot func() map[string]any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if snapshot == nil {
		return errors.New("gateway monitor: snapshot function is required")
	}

	var mu sync.Mutex
	handler := func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return monitorEncodeSnapshot(snapshot)
	}
	return monitorServeIPC(ctx, home, handler)
}

func monitorEncodeSnapshot(snapshot func() map[string]any) (out []byte) {
	resp := monitorResponse{}
	defer func() {
		if r := recover(); r != nil {
			resp = monitorResponse{OK: false, Error: "snapshot unavailable"}
			out = monitorMarshalResponse(resp)
		}
	}()

	snap := snapshot()
	if snap == nil {
		resp = monitorResponse{OK: false, Error: "snapshot unavailable"}
		return monitorMarshalResponse(resp)
	}
	raw, err := json.Marshal(snap)
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		resp = monitorResponse{OK: false, Error: "snapshot cannot be encoded"}
		return monitorMarshalResponse(resp)
	}
	resp = monitorResponse{OK: true, Snapshot: raw}
	return monitorMarshalResponse(resp)
}

func monitorMarshalResponse(resp monitorResponse) []byte {
	raw, err := json.Marshal(resp)
	if err != nil {
		return []byte(`{"ok":false,"error":"snapshot unavailable"}` + "\n")
	}
	return append(raw, '\n')
}

// monitorServeStream handles one IPC connection. The protocol is one request
// line ("GET") per snapshot response line. Connections may issue several
// requests until the client closes them.
func monitorServeStream(ctx context.Context, rw io.ReadWriter, handler func() []byte) {
	if ctx == nil {
		ctx = context.Background()
	}
	br := newMonitorLineReader(rw, monitorWireLimit)
	for {
		line, err := br.readLine()
		if err != nil {
			return
		}
		if string(line) != monitorRequestLine {
			resp := monitorMarshalResponse(monitorResponse{OK: false, Error: "unsupported monitor request"})
			if _, err := rw.Write(resp); err != nil {
				return
			}
			continue
		}
		if _, err := rw.Write(handler()); err != nil {
			return
		}
	}
}

// monitorLineReader reads a single newline-terminated line without allowing an
// unbounded allocation.
type monitorLineReader struct {
	r   io.Reader
	buf []byte
	max int
}

func newMonitorLineReader(r io.Reader, max int) *monitorLineReader {
	return &monitorLineReader{r: r, max: max}
}

func (l *monitorLineReader) readLine() ([]byte, error) {
	var out []byte
	chunk := make([]byte, 512)
	for {
		if len(out) > l.max {
			return nil, errors.New("monitor request too large")
		}
		n, err := l.r.Read(chunk)
		if n > 0 {
			out = append(out, chunk[:n]...)
			if i := bytes.IndexByte(out, '\n'); i >= 0 {
				return out[:i+1], nil
			}
		}
		if err != nil {
			if err == io.EOF && len(out) > 0 {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
}

// Monitor renders the status of a running gateway. The monitor is read-only:
// it only asks the gateway for snapshots and never contacts upstream.
//
// With once, it prints one snapshot and returns. With jsonMode, it implies once
// and writes one JSON object with stable keys. Otherwise it refreshes the
// dashboard until ctx is cancelled; cancelling ctx returns nil and does not
// stop or signal the gateway.
func Monitor(ctx context.Context, home string, once, jsonMode bool, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if out == nil {
		return errors.New("gateway monitor: output writer is required")
	}
	if jsonMode {
		once = true
	}

	for {
		if ctx.Err() != nil {
			return nil
		}
		snap, err := monitorFetchSnapshot(ctx, home)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("gateway monitor unavailable: %w", err)
		}
		if jsonMode {
			raw, err := json.Marshal(snap)
			if err != nil {
				return fmt.Errorf("gateway monitor: encode snapshot: %w", err)
			}
			if _, err := fmt.Fprintf(out, "%s\n", raw); err != nil {
				return err
			}
			return nil
		}
		if _, err := io.WriteString(out, monitorRenderText(snap)); err != nil {
			return err
		}
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(monitorRefreshInterval):
		}
	}
}

func monitorFetchSnapshot(ctx context.Context, home string) (map[string]any, error) {
	raw, err := monitorRoundTrip(ctx, home, []byte(monitorRequestLine))
	if err != nil {
		return nil, err
	}
	line := bytes.TrimSpace(raw)
	if len(line) == 0 {
		return nil, errors.New("empty monitor response")
	}
	var resp monitorResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("invalid monitor response: %w", err)
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = "snapshot unavailable"
		}
		return nil, errors.New(msg)
	}
	body := bytes.TrimSpace(resp.Snapshot)
	if len(body) == 0 || body[0] != '{' {
		return nil, errors.New("snapshot unavailable")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var snap map[string]any
	if err := dec.Decode(&snap); err != nil {
		return nil, fmt.Errorf("invalid snapshot: %w", err)
	}
	if snap == nil {
		return nil, errors.New("snapshot unavailable")
	}
	return snap, nil
}

// monitorRenderText formats a snapshot with sorted keys so successive frames
// stay stable and easy to compare.
func monitorRenderText(snap map[string]any) string {
	var b strings.Builder
	monitorWriteMap(&b, snap, 0)
	return b.String()
}

func monitorWriteMap(b *strings.Builder, m map[string]any, indent int) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		monitorWriteEntry(b, k, m[k], indent)
	}
}

func monitorWriteEntry(b *strings.Builder, key string, v any, indent int) {
	pad := strings.Repeat(" ", indent)
	switch val := v.(type) {
	case map[string]any:
		b.WriteString(pad)
		b.WriteString(key)
		b.WriteString(":\n")
		monitorWriteMap(b, val, indent+2)
	case []any:
		b.WriteString(pad)
		b.WriteString(key)
		b.WriteString(":\n")
		monitorWriteSlice(b, val, indent+2)
	default:
		b.WriteString(pad)
		b.WriteString(key)
		b.WriteString(": ")
		b.WriteString(monitorFormatScalar(val))
		b.WriteByte('\n')
	}
}

func monitorWriteSlice(b *strings.Builder, items []any, indent int) {
	pad := strings.Repeat(" ", indent)
	if len(items) == 0 {
		b.WriteString(pad)
		b.WriteString("[]\n")
		return
	}
	for _, item := range items {
		switch val := item.(type) {
		case map[string]any:
			b.WriteString(pad)
			b.WriteString("-\n")
			monitorWriteMap(b, val, indent+2)
		case []any:
			b.WriteString(pad)
			b.WriteString("-\n")
			monitorWriteSlice(b, val, indent+2)
		default:
			b.WriteString(pad)
			b.WriteString("- ")
			b.WriteString(monitorFormatScalar(val))
			b.WriteByte('\n')
		}
	}
}

func monitorFormatScalar(v any) string {
	switch val := v.(type) {
	case nil:
		return "null"
	case string:
		return val
	case json.Number:
		return val.String()
	case bool:
		if val {
			return "true"
		}
		return "false"
	case float64:
		return fmt.Sprintf("%v", val)
	default:
		return fmt.Sprint(val)
	}
}
