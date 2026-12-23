package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	nativeRunPath          = "/api/v1/agent-runs"
	// The official free client registers runs under this shared catalog agent.
	nativeRunAgentID       = "base3-free-catalog"
	nativeRunMaxBody       = 64 << 10
	nativeRunIDMaxLen      = 256
	nativeRunStartTimeout  = 10 * time.Second
	nativeRunFinishTimeout = 5 * time.Second
)

type nativeRunStartBody struct {
	Action         string   `json:"action"`
	AgentID        string   `json:"agentId"`
	AncestorRunIDs []string `json:"ancestorRunIds"`
}

type nativeRunFinishBody struct {
	Action        string  `json:"action"`
	RunID         string  `json:"runId"`
	Status        string  `json:"status"`
	TotalSteps    int     `json:"totalSteps"`
	DirectCredits float64 `json:"directCredits"`
	TotalCredits  float64 `json:"totalCredits"`
}

// startNativeRun records the start of one gateway turn as a native agent run.
// It POSTs only to the fixed public Freebuff origin with the caller's existing
// authorization, sends only the START action and an empty ancestor list, never
// follows redirects, never retries and returns the server-assigned run ID.
func startNativeRun(ctx context.Context, client *http.Client, token string) (string, error) {
	if client == nil {
		return "", nativeRunError()
	}
	if strings.ContainsAny(token, "\r\n") {
		return "", &APIError{Status: http.StatusUnauthorized, Code: "unauthorized"}
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", &APIError{Status: http.StatusUnauthorized, Code: "unauthorized"}
	}
	body, err := json.Marshal(nativeRunStartBody{
		Action:         "START",
		AgentID:        nativeRunAgentID,
		AncestorRunIDs: []string{},
	})
	if err != nil {
		return "", nativeRunError()
	}
	respBody, err := nativeRunPOST(ctx, client, token, body, nativeRunStartTimeout)
	if err != nil {
		return "", err
	}
	var wire struct {
		RunID string `json:"runId"`
	}
	if err := json.Unmarshal(respBody, &wire); err != nil {
		return "", nativeRunError()
	}
	if apiErr := nativeRunValidateID(wire.RunID); apiErr != nil {
		return "", apiErr
	}
	return wire.RunID, nil
}

// finishNativeRun reports the terminal state of a run best effort: it uses a
// fresh bounded context so a cancelled start context cannot block it, and it
// never returns an error or invents cost data.
func finishNativeRun(client *http.Client, token, runID string, success bool) {
	if client == nil {
		return
	}
	if strings.ContainsAny(token, "\r\n") {
		return
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	runID = strings.TrimSpace(runID)
	if nativeRunValidateID(runID) != nil {
		return
	}
	status, steps := "failed", 0
	if success {
		status, steps = "completed", 1
	}
	// Freebuff free runs bill nothing through the gateway; Freebucks session
	// metering is reported separately.
	body, err := json.Marshal(nativeRunFinishBody{
		Action:        "FINISH",
		RunID:         runID,
		Status:        status,
		TotalSteps:    steps,
		DirectCredits: 0,
		TotalCredits:  0,
	})
	if err != nil {
		return
	}
	_, _ = nativeRunPOST(context.Background(), client, token, body, nativeRunFinishTimeout)
}

func nativeRunPOST(ctx context.Context, client *http.Client, token string, body []byte, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "request_cancelled"}
	}
	// Copy the client so its transport is reused while redirects stay refused.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, nativeBaseURL+nativeRunPath, bytes.NewReader(body))
	if err != nil {
		return nil, nativeRunError()
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "request_cancelled"}
		}
		return nil, nativeRunError()
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, nativeRunMaxBody+1))
	if err != nil || len(respBody) > nativeRunMaxBody {
		return nil, nativeRunError()
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, providerStatusError(resp)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nativeRunError()
	}
	return respBody, nil
}

// nativeRunValidateID requires a server-assigned run ID that is nonempty,
// bounded, printable and free of surrounding whitespace.
func nativeRunValidateID(id string) *APIError {
	if id == "" || len(id) > nativeRunIDMaxLen || id != strings.TrimSpace(id) {
		return nativeRunError()
	}
	for _, r := range id {
		if r < 0x21 || r == 0x7f {
			return nativeRunError()
		}
	}
	return nil
}

// nativeRunError is the single sanitized failure returned to callers; raw
// upstream text is never relayed.
func nativeRunError() *APIError {
	return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_run_failed"}
}
