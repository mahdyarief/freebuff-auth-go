// Package fakeapi is an httptest server standing in for the Freebucks endpoint.
// Fixtures are synthetic and tokens are fake; tests must never reach
// codebuff.com.
package fakeapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Mode selects a response shape.
type Mode string

const (
	ModeNormal       Mode = ""
	ModeSlow         Mode = "slow"
	ModeShapeOld     Mode = "shape-old"
	ModeShapeMissing Mode = "shape-missing"
	ModeSharedNote   Mode = "shared-note"
)

// Request is one recorded call.
type Request struct {
	Method string
	Path   string
	Query  string
	Header http.Header
}

// Server is a fake balance endpoint.
type Server struct {
	*httptest.Server

	mu       sync.Mutex
	requests []Request
	balances map[string]float64
	mode     Mode
	tokens   map[string]string // token -> account key
	now      func() time.Time
}

// New returns a started fake server with no registered tokens.
func New() *Server {
	s := &Server{
		balances: map[string]float64{},
		tokens:   map[string]string{},
		now:      time.Now,
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// SetBalance registers a token with a balance and returns the account key.
func (s *Server) SetBalance(token string, balance float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.balances[token] = balance
	s.tokens[token] = token
}

// SetMode changes the response shape.
func (s *Server) SetMode(mode Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode = mode
}

// Requests returns the recorded calls.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Request, len(s.requests))
	copy(out, s.requests)
	return out
}

// URL is the base URL to configure as FREEBUFF_AUTH_API_URL.
func (s *Server) URL() string { return s.Server.URL }

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, Request{
		Method: r.Method,
		Path:   r.URL.Path,
		Query:  r.URL.RawQuery,
		Header: r.Header.Clone(),
	})
	mode := s.mode
	s.mu.Unlock()

	if mode == ModeSlow {
		time.Sleep(2 * time.Second)
	}

	if r.Method != http.MethodGet || r.URL.Path != "/api/v1/freebuff/session" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	balance, known := s.balances[token]
	s.mu.Unlock()

	if !known {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var body any
	switch mode {
	case ModeShapeMissing:
		body = map[string]any{"user": map[string]any{"id": "u-1"}}
	case ModeShapeOld:
		body = map[string]any{
			"freebucks": map[string]any{
				"balance": balance,
			},
		}
	case ModeSharedNote:
		body = map[string]any{
			"freebucks": map[string]any{
				"balance": balance,
				"daily": map[string]any{
					"limit":     100,
					"spent":     58,
					"remaining": balance,
					"resetAt":   "2026-12-01T00:00:00Z",
					"note":      "Several accounts on this device share one daily allowance.",
				},
				"wallet": map[string]any{"balance": 0},
			},
		}
	default:
		body = map[string]any{
			"freebucks": map[string]any{
				"balance": balance,
				"daily": map[string]any{
					"limit":       100,
					"spent":       100 - balance,
					"remaining":   balance,
					"resetAt":     "2026-12-01T00:00:00Z",
					"streakBonus": 5,
				},
				"wallet": map[string]any{
					"balance":      0,
					"monthlyBonus": 10,
					"monthlyUsage": 10,
				},
			},
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
