// Package fakest is an httptest fake of the SpaceTraders API for tests.
package fakest

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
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

	credits   map[string]int64 // agent symbol -> credits
	ships     map[string][]Ship
	contracts map[string][]Contract
	seeded    map[string]bool
	leaderbrd []Entry
	nextReset time.Time
	resetDate string
	world     *worldData
	surveys   map[string]*survey // signature -> issued survey
}

// New starts a fake server that is closed when the test ends.
func New(t testing.TB) *Server {
	t.Helper()
	s := NewServer()
	t.Cleanup(s.Close)
	return s
}

// NewServer starts a fake server. The caller must Close it.
func NewServer() *Server {
	s := NewUnstarted()
	s.ts = httptest.NewServer(s.Handler())
	return s
}

// NewUnstarted builds a fake without a listener; serve Handler yourself.
func NewUnstarted() *Server {
	s := &Server{
		AccountToken:       "fake-account-token",
		ExistingAgentToken: "fake-existing-agent-token",
		TakenSymbols:       map[string]bool{},
		Now:                time.Now,
		agents:             map[string]string{},
		credits:            map[string]int64{},
		ships:              map[string][]Ship{},
		contracts:          map[string][]Contract{},
		seeded:             map[string]bool{},
		leaderbrd:          fixtureLeaderboard(),
		world:              fixtureWorld(),
		nextReset:          time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC),
		resetDate:          "2026-12-13",
	}
	s.agents[s.ExistingAgentToken] = "EXISTING"
	s.TakenSymbols["EXISTING"] = true
	return s
}

// Handler is the fake's HTTP handler.
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.handle) }

// Close stops the listener started by NewServer.
func (s *Server) Close() {
	if s.ts != nil {
		s.ts.Close()
	}
}

// URL is the base URL of the fake.
func (s *Server) URL() string { return s.ts.URL }

// Agents returns the symbols of all known agents.
func (s *Server) Agents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, sym := range s.agents {
		out = append(out, sym)
	}
	return out
}

// Credits returns an agent's credits.
func (s *Server) Credits(symbol string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creditsLocked(symbol)
}

// SetCredits sets an agent's credits.
func (s *Server) SetCredits(symbol string, credits int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credits[symbol] = credits
}

// Ships returns a copy of an agent's ships.
func (s *Server) Ships(agent string) []Ship {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seedLocked(agent)
	return append([]Ship(nil), s.ships[agent]...)
}

// Contracts returns a copy of an agent's contracts.
func (s *Server) Contracts(agent string) []Contract {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seedLocked(agent)
	return append([]Contract(nil), s.contracts[agent]...)
}

// PutShip adds a ship, or replaces the one with the same symbol.
func (s *Server) PutShip(agent string, ship Ship) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seedLocked(agent)
	list := s.ships[agent]
	for i := range list {
		if list[i].Symbol == ship.Symbol {
			list[i] = ship
			return
		}
	}
	s.ships[agent] = append(list, ship)
}

// PutContract adds a contract, or replaces the one with the same ID.
func (s *Server) PutContract(agent string, c Contract) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seedLocked(agent)
	list := s.contracts[agent]
	for i := range list {
		if list[i].ID == c.ID {
			list[i] = c
			return
		}
	}
	s.contracts[agent] = append(list, c)
}

// Leaderboard returns a copy of the most-credits leaderboard.
func (s *Server) Leaderboard() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Entry(nil), s.leaderbrd...)
}

// SetLeaderboard replaces the most-credits leaderboard.
func (s *Server) SetLeaderboard(e []Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leaderbrd = append([]Entry(nil), e...)
}

// SetNextReset sets the reported next server reset.
func (s *Server) SetNextReset(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextReset = t
}

// Reset simulates a server reset: every agent (with its ships and contracts)
// is dropped so its tokens get 401, every callsign is free again, and GET /
// reports resetDate. The leaderboard stays.
func (s *Server) Reset(resetDate string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetDate = resetDate
	s.agents = map[string]string{}
	s.TakenSymbols = map[string]bool{}
	s.credits = map[string]int64{}
	s.ships = map[string][]Ship{}
	s.contracts = map[string][]Contract{}
	s.seeded = map[string]bool{}
}

// RevokeAgent invalidates the agent's tokens without changing resetDate and
// returns a fresh token for the same agent, which keeps its ships and
// contracts.
func (s *Server) RevokeAgent(symbol string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tok, sym := range s.agents {
		if sym == symbol {
			delete(s.agents, tok)
		}
	}
	s.seq++
	tok := fmt.Sprintf("fake-agent-token-%d", s.seq)
	s.agents[tok] = symbol
	return tok
}

func (s *Server) creditsLocked(symbol string) int64 {
	if c, ok := s.credits[symbol]; ok {
		return c
	}
	return 175000
}

// seedLocked gives an agent the fixture ships and contract, once, then
// settles the agent's ships. Every read goes through it.
func (s *Server) seedLocked(agent string) {
	now := s.Now()
	if !s.seeded[agent] {
		s.seeded[agent] = true
		s.ships[agent] = fixtureShips(agent, now)
		s.contracts[agent] = fixtureContracts(agent, now)
	}
	s.settleLocked(agent, now)
}

// settleLocked brings the agent's ships up to now: a ship whose arrival has
// passed is IN_ORBIT at its destination, and cooldowns started by actions
// count down.
func (s *Server) settleLocked(agent string, now time.Time) {
	for i := range s.ships[agent] {
		sh := &s.ships[agent][i]
		if sh.Status == "IN_TRANSIT" && now.After(sh.Arrival) {
			sh.Status = "IN_ORBIT"
		}
		if !sh.cooldownUntil.IsZero() {
			left := sh.cooldownUntil.Sub(now)
			if left <= 0 {
				sh.CooldownSeconds, sh.cooldownTotal, sh.cooldownUntil = 0, 0, time.Time{}
			} else {
				sh.CooldownSeconds = int(math.Ceil(left.Seconds()))
			}
		}
	}
}

// shipLocked returns a pointer to the agent's ship, or nil.
func (s *Server) shipLocked(agent, symbol string) *Ship {
	for i := range s.ships[agent] {
		if s.ships[agent][i].Symbol == symbol {
			return &s.ships[agent][i]
		}
	}
	return nil
}

// shipReq is one ship action request. Handlers run with Server.mu held.
type shipReq struct {
	agent string
	ship  *Ship
	body  []byte
	now   time.Time
}

// apiErr is an error answer: {"error":{"message":…,"code":…}}.
type apiErr struct {
	status, code int
	msg          string
}

func fail(status, code int, format string, args ...any) *apiErr {
	return &apiErr{status: status, code: code, msg: fmt.Sprintf(format, args...)}
}

// decode reads the request body into v. An empty body leaves v as it is.
func (q *shipReq) decode(v any) *apiErr {
	if len(strings.TrimSpace(string(q.body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(q.body, v); err != nil {
		return fail(http.StatusUnprocessableEntity, 422, "Invalid request body.")
	}
	return nil
}

// shipHandler answers one ship action with a status and the data object.
type shipHandler func(s *Server, q *shipReq) (int, map[string]any, *apiErr)

// shipRoutes maps "METHOD action" (POST /my/ships/{s}/{action}) to its
// handler.
var shipRoutes = map[string]shipHandler{
	"POST navigate": (*Server).navigate,
	"POST dock":     (*Server).dock,
	"POST orbit":    (*Server).orbit,
	"POST refuel":   (*Server).refuel,
	"PATCH nav":     (*Server).patchNav,
	"POST jump":     (*Server).jump,
	"POST warp":     (*Server).warp,

	"POST purchase": (*Server).purchase,
	"POST sell":     (*Server).sell,
	"POST jettison": (*Server).jettison,
	"POST transfer": (*Server).transfer,
	"POST refine":   (*Server).refine,

	"POST extract":        (*Server).extract,
	"POST extract/survey": (*Server).extractSurvey,
	"POST survey":         (*Server).survey,
	"POST siphon":         (*Server).siphon,
	"POST chart":          (*Server).chart,
	"POST scan/systems":   (*Server).scanSystems,
	"POST scan/waypoints": (*Server).scanWaypoints,
	"POST scan/ships":     (*Server).scanShips,

	"POST negotiate/contract": (*Server).negotiate,
	"GET repair":              (*Server).repairQuote,
	"POST repair":             (*Server).repair,
	"GET scrap":               (*Server).scrapQuote,
	"POST scrap":              (*Server).scrap,
	"POST mounts/install":     (*Server).installMount,
	"POST mounts/remove":      (*Server).removeMount,
	"POST modules/install":    (*Server).installModule,
	"POST modules/remove":     (*Server).removeModule,
}

// shipAction serves POST and PATCH /my/ships/{s}/{action}.
func (s *Server) shipAction(w http.ResponseWriter, r *http.Request, auth string) {
	agent, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	symbol, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/my/ships/"), "/")
	h := shipRoutes[r.Method+" "+action]
	if h == nil {
		writeError(w, http.StatusNotFound, http.StatusNotFound, "Not found.")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, 400, "Invalid request body.")
		return
	}
	s.mu.Lock()
	s.seedLocked(agent)
	sh := s.shipLocked(agent, symbol)
	if sh == nil {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, 3000, "Ship not found.")
		return
	}
	status, data, e := h(s, &shipReq{agent: agent, ship: sh, body: body, now: s.Now()})
	s.mu.Unlock()
	if e != nil {
		writeError(w, e.status, e.code, e.msg)
		return
	}
	writeJSON(w, status, map[string]any{"data": data})
}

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
		s.status(w, auth)
	case r.Method == http.MethodPost && r.URL.Path == "/register":
		s.register(w, r, auth)
	case r.Method == http.MethodGet && r.URL.Path == "/my/agent":
		s.myAgent(w, auth)
	case r.Method == http.MethodGet && r.URL.Path == "/my/account":
		s.myAccount(w, auth)
	case r.Method == http.MethodGet && r.URL.Path == "/my/agent/events":
		s.myAgentEvents(w, auth)
	case r.Method == http.MethodGet && r.URL.Path == "/my/factions":
		s.myList(w, r, auth, func(string) ([]any, bool) {
			return []any{
				map[string]any{"symbol": "COSMIC", "reputation": 25},
				map[string]any{"symbol": "UNITED", "reputation": -5},
			}, true
		})
	case r.Method == http.MethodGet && r.URL.Path == "/market/supply-chain":
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"exportToImportMap": supplyChain()}})
	case r.Method == http.MethodGet && r.URL.Path == "/systems":
		s.myList(w, r, auth, func(string) ([]any, bool) { return systems(), true })
	case r.Method == http.MethodGet && r.URL.Path == "/my/socket.io":
		s.departures(w, r, auth)
	case r.Method == http.MethodGet && r.URL.Path == "/agents":
		s.myList(w, r, auth, s.publicAgents)
	case r.Method == http.MethodGet && r.URL.Path == "/factions":
		s.myList(w, r, auth, func(string) ([]any, bool) { return factions(), true })
	case r.Method == http.MethodGet && r.URL.Path == "/my/ships":
		s.myList(w, r, auth, func(a string) ([]any, bool) { return toAny(s.ships[a]), true })
	case r.Method == http.MethodGet && r.URL.Path == "/my/contracts":
		s.myList(w, r, auth, func(a string) ([]any, bool) { return toAny(s.contracts[a]), true })
	case (r.Method == http.MethodPost || r.Method == http.MethodPatch) && strings.HasPrefix(r.URL.Path, "/my/ships/"):
		s.shipAction(w, r, auth)
	case r.Method == http.MethodPost && r.URL.Path == "/my/ships":
		s.agentAction(w, r, auth, (*Server).purchaseShip)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/my/contracts/"):
		s.agentAction(w, r, auth, (*Server).contractAction)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/my/ships/") && (strings.HasSuffix(r.URL.Path, "/repair") || strings.HasSuffix(r.URL.Path, "/scrap")):
		s.shipAction(w, r, auth)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/my/ships/"):
		s.myShip(w, auth, strings.TrimPrefix(r.URL.Path, "/my/ships/"))
	case (r.Method == http.MethodGet || r.Method == http.MethodPost) && strings.HasPrefix(r.URL.Path, "/systems/"):
		s.worldRoute(w, r, auth)
	default:
		writeError(w, http.StatusNotFound, http.StatusNotFound, "Not found.")
	}
}

// status answers GET / like the real server: no Authorization header gets the
// status, and so does a live agent or account token, but any other bearer
// token (such as one a reset made stale) gets 401 with code 4100.
func (s *Server) status(w http.ResponseWriter, auth string) {
	s.mu.Lock()
	if auth != "" {
		tok, _ := strings.CutPrefix(auth, "Bearer ")
		_, live := s.agents[tok]
		if !live && tok != s.AccountToken {
			s.mu.Unlock()
			writeError(w, http.StatusUnauthorized, 4100, "Failed to parse token.")
			return
		}
	}
	lb := make([]any, 0, len(s.leaderbrd))
	for _, e := range s.leaderbrd {
		lb = append(lb, map[string]any{"agentSymbol": e.AgentSymbol, "credits": e.Credits})
	}
	next := ts(s.nextReset)
	resetDate := s.resetDate
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "SpaceTraders is currently online and available to play",
		"version":     "v2.3.0",
		"resetDate":   resetDate,
		"description": "fake",
		"stats":       map[string]any{"agents": 1, "ships": 1, "systems": 1, "waypoints": 1},
		"leaderboards": map[string]any{
			"mostCredits": lb, "mostSubmittedCharts": []any{},
		},
		"serverResets": map[string]any{"next": next, "frequency": "fortnightly"},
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
	s.seedLocked(body.Symbol)
	credits := s.creditsLocked(body.Symbol)
	count := len(s.ships[body.Symbol])
	s.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{
		"token":    tok,
		"agent":    agent(body.Symbol, body.Faction, credits, count),
		"ships":    []any{},
		"contract": map[string]any{},
		"faction":  map[string]any{"symbol": body.Faction},
	}})
}

// authAgent resolves the bearer token to an agent symbol, or replies 401.
func (s *Server) authAgent(w http.ResponseWriter, auth string) (string, bool) {
	tok, ok := strings.CutPrefix(auth, "Bearer ")
	s.mu.Lock()
	sym, known := s.agents[tok]
	s.mu.Unlock()
	if !ok || !known {
		writeError(w, http.StatusUnauthorized, 401, "Token is missing or invalid.")
		return "", false
	}
	return sym, true
}

func (s *Server) myAgent(w http.ResponseWriter, auth string) {
	sym, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	s.mu.Lock()
	s.seedLocked(sym)
	credits, count := s.creditsLocked(sym), len(s.ships[sym])
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"data": agent(sym, "COSMIC", credits, count)})
}

func (s *Server) myAccount(w http.ResponseWriter, auth string) {
	sym, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	s.mu.Lock()
	s.seedLocked(sym)
	now := s.Now()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"account": map[string]any{
			"id":        "fake-account-id",
			"email":     "agent@example.com",
			"createdAt": ts(now),
		},
	}})
}

// publicAgents lists the caller first, then 24 rivals, so there are two pages.
// The caller holds s.mu.
func (s *Server) publicAgents(own string) ([]any, bool) {
	agent := func(symbol string, credits, ships int) any {
		return map[string]any{
			"symbol": symbol, "headquarters": "X1-TEST-A1", "startingFaction": "COSMIC",
			"credits": credits, "shipCount": ships,
		}
	}
	all := []any{agent(own, 150000, 2)}
	for i := 1; i <= 24; i++ {
		all = append(all, agent(fmt.Sprintf("RIVAL-%02d", i), 1000*i, i))
	}
	return all, true
}

func (s *Server) myAgentEvents(w http.ResponseWriter, auth string) {
	sym, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	s.mu.Lock()
	s.seedLocked(sym)
	now := s.Now()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"data": []any{
		map[string]any{"id": "event-1", "type": "AGENT_REGISTERED", "message": "Agent registered.", "createdAt": ts(now.Add(-2 * time.Hour)), "data": map[string]any{}},
		map[string]any{"id": "event-2", "type": "SHIP_PURCHASED", "message": "Ship purchased.", "createdAt": ts(now.Add(-time.Hour)), "data": map[string]any{}},
		map[string]any{"id": "event-3", "type": "CONTRACT_ACCEPTED", "message": "Contract accepted.", "createdAt": ts(now), "data": map[string]any{}},
	}})
}

func toAny[T any](in []T) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// myList serves a paged list: limit defaults to 10 and is capped at 20.
func (s *Server) myList(w http.ResponseWriter, r *http.Request, auth string, get func(agent string) ([]any, bool)) {
	sym, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	limit, page := 10, 1
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, 20)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 0 {
		page = v
	}
	s.mu.Lock()
	s.seedLocked(sym)
	all, _ := get(sym)
	s.mu.Unlock()
	start := min((page-1)*limit, len(all))
	end := min(start+limit, len(all))
	writeJSON(w, http.StatusOK, map[string]any{
		"data": all[start:end],
		"meta": map[string]any{"total": len(all), "page": page, "limit": limit},
	})
}

func (s *Server) myShip(w http.ResponseWriter, auth, symbol string) {
	sym, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	symbol, cargoOnly := strings.CutSuffix(symbol, "/cargo")
	symbol, modulesOnly := strings.CutSuffix(symbol, "/modules")
	s.mu.Lock()
	s.seedLocked(sym)
	var found *Ship
	for _, sh := range s.ships[sym] {
		if sh.Symbol == symbol {
			found = &sh
			break
		}
	}
	s.mu.Unlock()
	if found == nil {
		writeError(w, http.StatusNotFound, 3000, "Ship not found.")
		return
	}
	if cargoOnly {
		writeJSON(w, http.StatusOK, map[string]any{"data": found.cargoJSON()})
		return
	}
	if modulesOnly {
		writeJSON(w, http.StatusOK, map[string]any{"data": modulesJSON(found.Modules)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": found})
}

func agent(symbol, faction string, credits int64, ships int) map[string]any {
	return map[string]any{
		"accountId":       "fake-account-id",
		"symbol":          symbol,
		"headquarters":    "X1-TEST-A1",
		"credits":         credits,
		"startingFaction": faction,
		"shipCount":       ships,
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
