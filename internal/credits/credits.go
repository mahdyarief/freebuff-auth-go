// Package credits reads the Freebucks balance of an account from the internal
// session endpoint. Tokens are read-only: they are never refreshed, printed,
// logged, cached, or included in an error.
//
// It deliberately does not import internal/registry or internal/tokenstore; the
// CLI reads the token and passes it in (ADR 0005).
package credits

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is used when no override is configured.
const DefaultBaseURL = "https://codebuff.com"

// SessionPath is the balance endpoint.
const SessionPath = "/api/v1/freebuff/session"

// MaxBodyBytes caps how much of the response we read.
const MaxBodyBytes int64 = 1 << 20

// ErrAuth means the server rejected the token (401/403).
var ErrAuth = errors.New("credits: token rejected")

// ErrNetwork means the request could not be completed.
var ErrNetwork = errors.New("credits: network error")

// ErrUnsupported means the endpoint is missing (404/405).
var ErrUnsupported = errors.New("credits: endpoint unsupported")

// Snapshot is a tolerant view of the server's freebucks object. Every numeric
// field is a pointer so a missing value can be reported as "n/a".
type Snapshot struct {
	// Available is false when the response carried no freebucks object.
	Available bool `json:"available"`

	Balance     *float64 `json:"balance,omitempty"`
	QuotaExempt bool     `json:"quota_exempt,omitempty"`

	Daily  *Window `json:"daily,omitempty"`
	Wallet *Wallet `json:"wallet,omitempty"`

	// FetchedAt is set by the client, never by the parser.
	FetchedAt time.Time `json:"fetched_at,omitempty"`
}

// Window is the daily allowance pool.
type Window struct {
	Limit       *float64 `json:"limit,omitempty"`
	Spent       *float64 `json:"spent,omitempty"`
	Remaining   *float64 `json:"remaining,omitempty"`
	ResetAt     string   `json:"reset_at,omitempty"`
	StreakBonus *float64 `json:"streak_bonus,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// Wallet is the monthly bonus pool.
type Wallet struct {
	Balance      *float64 `json:"balance,omitempty"`
	MonthlyBonus *float64 `json:"monthly_bonus,omitempty"`
	MonthlyUsage *float64 `json:"monthly_usage,omitempty"`
}

// Total returns daily.remaining + wallet.balance when known, following the
// server's definition of the headline balance.
func (s *Snapshot) Total() (float64, bool) {
	if s == nil {
		return 0, false
	}
	if s.Balance != nil {
		return *s.Balance, true
	}
	var daily float64
	okDaily := false
	if s.Daily != nil && s.Daily.Remaining != nil {
		daily, okDaily = *s.Daily.Remaining, true
	}
	if s.Wallet != nil && s.Wallet.Balance != nil {
		return daily + *s.Wallet.Balance, okDaily || true
	}
	return daily, okDaily
}

// wire types mirror the server response shape (camelCase).
type wireSession struct {
	Freebucks *wireFreebucks `json:"freebucks"`
}

type wireFreebucks struct {
	Balance     *float64 `json:"balance"`
	QuotaExempt bool     `json:"quotaExempt"`
	Daily       *struct {
		Limit       *float64 `json:"limit"`
		Spent       *float64 `json:"spent"`
		Remaining   *float64 `json:"remaining"`
		ResetAt     string   `json:"resetAt"`
		StreakBonus *float64 `json:"streakBonus"`
		Note        string   `json:"note"`
	} `json:"daily"`
	Wallet *struct {
		Balance      *float64 `json:"balance"`
		MonthlyBonus *float64 `json:"monthlyBonus"`
		MonthlyUsage *float64 `json:"monthlyUsage"`
	} `json:"wallet"`
}

// ParseSession parses a session endpoint body tolerantly: unknown fields are
// ignored, missing nested objects stay nil, and only invalid JSON is an error.
func ParseSession(data []byte) (*Snapshot, error) {
	var wire wireSession
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, fmt.Errorf("credits: parsing session response: %w", err)
	}
	snap := &Snapshot{Available: wire.Freebucks != nil}
	if wire.Freebucks == nil {
		return snap, nil
	}

	snap.Balance = wire.Freebucks.Balance
	snap.QuotaExempt = wire.Freebucks.QuotaExempt
	if d := wire.Freebucks.Daily; d != nil {
		snap.Daily = &Window{
			Limit:       d.Limit,
			Spent:       d.Spent,
			Remaining:   d.Remaining,
			ResetAt:     d.ResetAt,
			StreakBonus: d.StreakBonus,
			Note:        d.Note,
		}
	}
	if w := wire.Freebucks.Wallet; w != nil {
		snap.Wallet = &Wallet{
			Balance:      w.Balance,
			MonthlyBonus: w.MonthlyBonus,
			MonthlyUsage: w.MonthlyUsage,
		}
	}
	return snap, nil
}

// Client fetches balances. Construct with New; zero values fall back to
// sensible defaults.
type Client struct {
	BaseURL  string
	HTTP     *http.Client
	Timeout  time.Duration
	Timezone string
	Now      func() time.Time
	// UserAgent identifies freebuff-auth to the server.
	UserAgent string
}

// New returns a client with defaults applied.
func New(baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL:   baseURL,
		HTTP:      &http.Client{},
		Timeout:   4 * time.Second,
		Now:       time.Now,
		UserAgent: "freebuff-auth/0.1",
	}
}

// BaseURLFromEnv resolves the configured base URL: FREEBUFF_AUTH_API_URL, then
// NEXT_PUBLIC_CODEBUFF_APP_URL, then the public default.
func BaseURLFromEnv(getenv func(string) string) string {
	for _, key := range []string{"FREEBUFF_AUTH_API_URL", "NEXT_PUBLIC_CODEBUFF_APP_URL"} {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
	}
	return DefaultBaseURL
}

// Fetch reads the balance for token. Only a plain GET is ever issued.
func (c *Client) Fetch(ctx context.Context, token string) (*Snapshot, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrAuth
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := strings.TrimRight(c.BaseURL, "/") + SessionPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNetwork, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Timezone != "" {
		req.Header.Set("x-fb-timezone", c.Timezone)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNetwork, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, ErrAuth
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return nil, ErrUnsupported
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, fmt.Errorf("%w: status %d", ErrNetwork, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: reading body: %v", ErrNetwork, err)
	}
	snap, err := ParseSession(body)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	snap.FetchedAt = now.UTC()
	return snap, nil
}

// Format renders a balance the way the list column does: 42, 42*, —, !auth, ∞.
func Format(snap *Snapshot, status Status) string {
	switch status {
	case StatusAuth:
		return "!auth"
	case StatusStale:
		if snap == nil {
			return "—"
		}
		if snap.QuotaExempt {
			return "∞"
		}
		if v, ok := snap.Total(); ok {
			return formatNumber(v) + "*"
		}
		return "—"
	}
	if snap == nil || !snap.Available {
		return "—"
	}
	if snap.QuotaExempt {
		return "∞"
	}
	if v, ok := snap.Total(); ok {
		return formatNumber(v)
	}
	return "—"
}

func formatNumber(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// Status classifies a cached or fresh balance.
type Status string

const (
	// StatusOK is a fresh successful read.
	StatusOK Status = "ok"
	// StatusStale is a cached value past its TTL.
	StatusStale Status = "stale"
	// StatusAuth means the token was rejected.
	StatusAuth Status = "auth"
	// StatusUnknown means no data is available.
	StatusUnknown Status = "unknown"
)

// IsLoopback reports whether base points at a local host, which the sandbox
// requires before any request is issued.
func IsLoopback(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := host
	return strings.HasPrefix(ip, "127.") || ip == "::1" || ip == "[::1]"
}
