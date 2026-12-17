package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
)

var httpErrBadResponse = errors.New("gateway: invalid upstream response")

func (h *httpHandler) httpChat(w http.ResponseWriter, r *http.Request, diag *httpDiag) {
	req, fail := httpReadChatRequest(w, r)
	if fail != nil {
		diag.phase = "validation"
		diag.errorCode = fail.code
		httpWriteError(w, fail.status, fail.code, fail.message)
		return
	}
	allowed, catalogUnavailable := h.httpModelAllowed(r.Context(), req.model)
	if !allowed {
		diag.phase = "validation"
		if catalogUnavailable {
			diag.errorCode = "catalog_unavailable"
			httpWriteError(w, http.StatusServiceUnavailable, "catalog_unavailable", httpMessageFor(http.StatusServiceUnavailable, "catalog_unavailable"))
			return
		}
		diag.errorCode = "model_not_found"
		httpWriteError(w, http.StatusNotFound, "model_not_found", "The requested model is not available.")
		return
	}
	diag.model = req.model
	if h.chat == nil {
		diag.phase = "upstream"
		diag.errorCode = "upstream_unavailable"
		httpWriteError(w, http.StatusServiceUnavailable, "upstream_unavailable", "Upstream is unavailable.")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if req.stream {
		h.httpStreamChat(ctx, cancel, w, r, req.raw, diag)
		return
	}
	h.httpJSONChat(ctx, w, r, req.raw, diag)
}

// httpModelAllowed reports whether an explicit request model may reach the
// upstream/scheduler. Static models always pass. With a dynamic catalog a model
// is accepted only when it is listed there or is the active session model; the
// scheduler still validates the choice against the real session before spend.
// catalogUnavailable is true only when the catalog could not be read (nil map)
// and the active session model did not match.
func (h *httpHandler) httpModelAllowed(ctx context.Context, model string) (allowed, catalogUnavailable bool) {
	if _, ok := h.modelSet[model]; ok {
		return true, false
	}
	if h.catalog == nil {
		return false, false
	}
	dyn, active := h.catalog(ctx)
	if active != "" && model == active {
		return true, false
	}
	if dyn == nil {
		return false, true
	}
	_, ok := dyn[model]
	return ok, false
}

func httpValidJSONObject(chunk []byte) bool {
	trimmed := bytes.TrimSpace(chunk)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	return json.Valid(trimmed)
}

func httpCompactJSON(chunk []byte) ([]byte, bool) {
	if len(chunk) == 0 || len(chunk) > httpMaxResponseBody || !httpValidJSONObject(chunk) {
		return nil, false
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, chunk); err != nil {
		return nil, false
	}
	compact := buf.Bytes()
	if len(compact) == 0 || compact[0] != '{' {
		return nil, false
	}
	return compact, true
}

func (h *httpHandler) httpJSONChat(ctx context.Context, w http.ResponseWriter, r *http.Request, raw []byte, diag *httpDiag) {
	var response []byte
	emitted := false
	emit := func(chunk []byte) error {
		if emitted {
			return httpErrBadResponse
		}
		if len(chunk) == 0 || len(chunk) > httpMaxResponseBody || !httpValidJSONObject(chunk) {
			return httpErrBadResponse
		}
		response = append([]byte(nil), chunk...)
		emitted = true
		return nil
	}
	err := h.chat(ctx, raw, emit)
	if err != nil {
		if r.Context().Err() != nil {
			diag.phase = "upstream"
			diag.errorCode = "client_canceled"
			return
		}
		diag.phase = "upstream"
		diag.errorCode = httpClassifyUpstreamError(err).code
		httpWriteUpstreamError(w, err)
		return
	}
	if r.Context().Err() != nil {
		diag.phase = "upstream"
		diag.errorCode = "client_canceled"
		return
	}
	if !emitted {
		diag.phase = "upstream"
		diag.errorCode = "upstream_unavailable"
		httpWriteError(w, http.StatusServiceUnavailable, "upstream_unavailable", "Upstream returned no response.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(response)
	diag.phase = "complete"
}

func httpSetSSEHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("Connection", "keep-alive")
	header.Set("X-Accel-Buffering", "no")
}

func (h *httpHandler) httpStreamChat(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, r *http.Request, raw []byte, diag *httpDiag) {
	flusher, _ := w.(http.Flusher)
	var mu sync.Mutex
	started := false

	writeFrame := func(frame []byte) error {
		if _, err := w.Write(frame); err != nil {
			cancel()
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	emit := func(chunk []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		compact, ok := httpCompactJSON(chunk)
		if !ok {
			return httpErrBadResponse
		}
		if !started {
			httpSetSSEHeaders(w)
			w.WriteHeader(http.StatusOK)
			started = true
		}
		frame := make([]byte, 0, len(compact)+8)
		frame = append(frame, "data: "...)
		frame = append(frame, compact...)
		frame = append(frame, '\n', '\n')
		return writeFrame(frame)
	}

	err := h.chat(ctx, raw, emit)
	if err != nil {
		if r.Context().Err() != nil {
			diag.phase = "stream"
			diag.errorCode = "client_canceled"
			return
		}
		mu.Lock()
		defer mu.Unlock()
		failure := httpClassifyUpstreamError(err)
		if !started {
			diag.phase = "upstream"
			diag.errorCode = failure.code
			httpWriteUpstreamError(w, err)
			return
		}
		// A failure after the first frame ends the stream. Never replay or
		// restart it, and send only a sanitized error envelope.
		diag.phase = "stream"
		diag.errorCode = failure.code
		frame := make([]byte, 0, len(failure.code)+len(failure.message)+64)
		frame = append(frame, "data: "...)
		frame = append(frame, httpErrorBody(failure.status, failure.code, failure.message)...)
		frame = append(frame, '\n', '\n')
		_ = writeFrame(frame)
		return
	}

	mu.Lock()
	defer mu.Unlock()
	if r.Context().Err() != nil {
		diag.phase = "stream"
		diag.errorCode = "client_canceled"
		return
	}
	if !started {
		httpSetSSEHeaders(w)
		w.WriteHeader(http.StatusOK)
		started = true
	}
	_ = writeFrame([]byte("data: [DONE]\n\n"))
	diag.phase = "complete"
}
