package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const httpDiagnosticsEnv = "FREEBUFF_GATEWAY_DIAGNOSTICS"

var (
	httpDiagnosticsMu sync.Mutex
	httpRequestSeq    atomic.Uint64
)

// httpDiag carries only allowlisted request metadata for diagnostics.
// It must never hold paths, headers, payloads, user input or credentials.
type httpDiag struct {
	requestID string
	model     string
	phase     string
	errorCode string
}

type httpDiagEvent struct {
	RequestID  string `json:"request_id"`
	Model      string `json:"model,omitempty"`
	Phase      string `json:"phase"`
	Status     int    `json:"status"`
	LatencyMS  int64  `json:"latency_ms"`
	ErrorCode  string `json:"error_code,omitempty"`
	RetryCount int    `json:"retry_count,omitempty"`
}

type httpStatusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *httpStatusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *httpStatusWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(data)
}

func (w *httpStatusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func httpNewRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "req_" + hex.EncodeToString(buf[:])
	}
	seq := httpRequestSeq.Add(1)
	return fmt.Sprintf("req_fallback_%d_%x", seq, time.Now().UnixNano())
}

func httpDiagPhase(phase string) string {
	switch phase {
	case "request", "auth", "validation", "upstream", "stream", "complete":
		return phase
	default:
		return "request"
	}
}

func (h *httpHandler) httpLogDiagnostics(diag *httpDiag, status int, elapsed time.Duration) {
	if os.Getenv(httpDiagnosticsEnv) != "1" {
		return
	}
	event := httpDiagEvent{
		RequestID: diag.requestID,
		Phase:     httpDiagPhase(diag.phase),
		Status:    status,
		LatencyMS: elapsed.Milliseconds(),
	}
	// Log a model only when it is an exposed public catalog ID.
	if _, ok := h.modelSet[diag.model]; ok && diag.model != "" {
		event.Model = diag.model
	}
	if diag.errorCode != "" {
		event.ErrorCode = httpSanitizeCode(diag.errorCode, status)
	}
	line, err := json.Marshal(event)
	if err != nil {
		return
	}
	line = append(line, '\n')
	httpDiagnosticsMu.Lock()
	_, _ = os.Stderr.Write(line)
	httpDiagnosticsMu.Unlock()
}
