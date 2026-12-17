package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
)

// Match SDK request compression. Keep the gateway single-attempt rule for billable turns.
func newNativeChatRequest(ctx context.Context, payload []byte) (*http.Request, error) {
	compressed := len(payload) >= 1024
	if compressed {
		var buf bytes.Buffer
		w, err := gzip.NewWriterLevel(&buf, 6)
		if err != nil {
			return nil, err
		}
		if _, err = w.Write(payload); err != nil {
			return nil, err
		}
		if err = w.Close(); err != nil {
			return nil, err
		}
		payload = buf.Bytes()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, nativeBaseURL+nativeChatPath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if compressed {
		req.Header.Set("Content-Encoding", "gzip")
	}
	return req, nil
}
