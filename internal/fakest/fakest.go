// Package fakest is an httptest fake of the SpaceTraders API for tests.
package fakest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Call records one request the fake received.
type Call struct {
	Method string
	Path   string
	// Auth is the raw Authorization header value.
	Auth string
}

// Server is a fake SpaceTraders server. Set the exported fields before
// making requests; they are not guarded by the mutex.
type Server struct {
	// AccountToken is the only token /register accepts.
	AccountToken string
	// ExistingAgentToken is a preset valid agent token (agent EXISTING).
	ExistingAgentToken string
	// TakenSymbols are callsigns that /register rejects with code 4111.
	TakenSymbols map[string]bool
	// Now supplies the time used for the 429 reset header. Defaults to time.Now.
	Now func() time.Time

	ts *httptest.Server

	mu       sync.Mutex
	calls    []Call
	next429  int
	nextCode int
	nextN    int
	agents   map[string]string // agent token -> symbol
	seq      int
}

// New starts a fake server that is closed when the test ends.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{
		AccountToken:       "fake-account-token",
		ExistingAgentToken: "fake-existing-agent-token",
		TakenSymbols:       map[string]bool{},
		Now:                time.Now,
		agents:             map[string]string{},
	}
	s.agents[s.ExistingAgentToken] = "EXISTING"
	s.TakenSymbols["EXISTING"] = true
	s.ts = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.ts.Close)
	return s
}

// URL is the base URL of the fake.
func (s *Server) URL() string { return s.ts.URL }

// Calls returns a copy of the requests received so far.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// SetNext429 makes the next n requests reply 429 with rate-limit headers.
func (s *Server) SetNext429(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next429 = n
}

// SetNextStatus makes the next n requests reply with the given status code.
func (s *Server) SetNextStatus(code, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextCode, s.nextN = code, n
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	s.mu.Lock()
	s.calls = append(s.calls, Call{Method: r.Method, Path: r.URL.Path, Auth: auth})
	if s.next429 > 0 {
		s.next429--
		now := s.Now
		s.mu.Unlock()
		writeRateLimit(w, now())
		return
	}
	if s.nextN > 0 {
		s.nextN--
		code := s.nextCode
		s.mu.Unlock()
		writeError(w, code, code, "Injected failure.")
		return
	}
	s.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/":
		s.status(w)
	case r.Method == http.MethodPost && r.URL.Path == "/register":
		s.register(w, r, auth)
	case r.Method == http.MethodGet && r.URL.Path == "/my/agent":
		s.myAgent(w, auth)
	default:
		writeError(w, http.StatusNotFound, http.StatusNotFound, "Not found.")
	}
}

func (s *Server) status(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "SpaceTraders is currently online and available to play",
		"version":     "v2.3.0",
		"resetDate":   "2026-12-13",
		"description": "fake",
		"stats":       map[string]any{"agents": 1, "ships": 1, "systems": 1, "waypoints": 1},
		"leaderboards": map[string]any{
			"mostCredits": []any{}, "mostSubmittedCharts": []any{},
		},
		"serverResets": map[string]any{"next": "2026-12-27T00:00:00.000Z", "frequency": "fortnightly"},
	})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request, auth string) {
	if auth != "Bearer "+s.AccountToken {
		writeError(w, http.StatusUnauthorized, 401, "Token is missing or invalid.")
		return
	}
	var body struct {
		Symbol  string `json:"symbol"`
		Faction string `json:"faction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, 400, "Invalid request body.")
		return
	}
	s.mu.Lock()
	if s.TakenSymbols[body.Symbol] {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, 4111, "Agent symbol has already been claimed.")
		return
	}
	s.TakenSymbols[body.Symbol] = true
	s.seq++
	tok := fmt.Sprintf("fake-agent-token-%d", s.seq)
	s.agents[tok] = body.Symbol
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{
		"token":    tok,
		"agent":    agent(body.Symbol, body.Faction),
		"ships":    []any{},
		"contract": map[string]any{},
		"faction":  map[string]any{"symbol": body.Faction},
	}})
}

func (s *Server) myAgent(w http.ResponseWriter, auth string) {
	tok, ok := strings.CutPrefix(auth, "Bearer ")
	s.mu.Lock()
	sym, known := s.agents[tok]
	s.mu.Unlock()
	if !ok || !known {
		writeError(w, http.StatusUnauthorized, 401, "Token is missing or invalid.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": agent(sym, "COSMIC")})
}

func agent(symbol, faction string) map[string]any {
	return map[string]any{
		"accountId":       "fake-account-id",
		"symbol":          symbol,
		"headquarters":    "X1-TEST-A1",
		"credits":         175000,
		"startingFaction": faction,
		"shipCount":       2,
	}
}

func writeRateLimit(w http.ResponseWriter, now time.Time) {
	reset := now.UTC().Add(time.Second).Format("2006-01-02T15:04:05.000Z")
	h := w.Header()
	h.Set("x-ratelimit-type", "IP Address")
	h.Set("x-ratelimit-limit-burst", "30")
	h.Set("x-ratelimit-limit-per-second", "2")
	h.Set("x-ratelimit-remaining", "0")
	h.Set("x-ratelimit-reset", reset)
	h.Set("retry-after", "1")
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]any{
		"message": "You have reached your API limit.",
		"code":    429,
		"data": map[string]any{
			"type": "IP Address", "retryAfter": 1, "limitBurst": 30,
			"limitPerSecond": 2, "remaining": 0, "reset": reset,
		},
	}})
}

func writeError(w http.ResponseWriter, status, code int, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"message": msg, "code": code, "data": map[string]any{},
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
