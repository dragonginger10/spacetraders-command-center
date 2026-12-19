package fleet

import (
	"reflect"
	"sort"
	"sync"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
)

// State is the in-memory cache of game state. Changes are published on the bus.
type State struct {
	bus *bus.Bus

	mu         sync.RWMutex
	agent      Agent
	haveAgent  bool
	ships      map[string]Ship
	haveShips  bool
	contracts  map[string]Contract
	status     Status
	haveStatus bool
}

// NewState returns an empty State. b may be nil (no events).
func NewState(b *bus.Bus) *State {
	return &State{bus: b, ships: map[string]Ship{}, contracts: map[string]Contract{}}
}

func (s *State) publish(typ string, payload any) {
	if s.bus != nil {
		s.bus.Publish(bus.Event{Type: typ, Payload: payload})
	}
}

// SetAgent stores the agent and publishes if it changed.
func (s *State) SetAgent(a Agent) {
	s.mu.Lock()
	changed := !s.haveAgent || s.agent != a
	s.agent, s.haveAgent = a, true
	s.mu.Unlock()
	if changed {
		s.publish(EventAgent, a)
	}
}

// SetShips replaces all ships, publishing one event per changed or added ship.
func (s *State) SetShips(ships []Ship) {
	s.mu.Lock()
	next := make(map[string]Ship, len(ships))
	var changed []Ship
	for _, in := range ships {
		sh := in.clone()
		next[sh.Symbol] = sh
		if old, ok := s.ships[sh.Symbol]; !ok || !reflect.DeepEqual(old, sh) {
			changed = append(changed, sh)
		}
	}
	s.ships, s.haveShips = next, true
	s.mu.Unlock()
	for _, sh := range changed {
		s.publish(EventShip, sh.clone())
	}
}

// PutShip stores one ship and publishes if it changed.
func (s *State) PutShip(sh Ship) {
	sh = sh.clone()
	s.mu.Lock()
	old, ok := s.ships[sh.Symbol]
	s.ships[sh.Symbol] = sh
	s.mu.Unlock()
	if !ok || !reflect.DeepEqual(old, sh) {
		s.publish(EventShip, sh.clone())
	}
}

// SetContracts replaces all contracts, publishing one event per changed or added one.
func (s *State) SetContracts(cs []Contract) {
	s.mu.Lock()
	next := make(map[string]Contract, len(cs))
	var changed []Contract
	for _, in := range cs {
		c := in.clone()
		next[c.ID] = c
		if old, ok := s.contracts[c.ID]; !ok || !reflect.DeepEqual(old, c) {
			changed = append(changed, c)
		}
	}
	s.contracts = next
	s.mu.Unlock()
	for _, c := range changed {
		s.publish(EventContract, c.clone())
	}
}

// PutContract stores one contract and publishes if it changed.
func (s *State) PutContract(c Contract) {
	c = c.clone()
	s.mu.Lock()
	old, ok := s.contracts[c.ID]
	s.contracts[c.ID] = c
	s.mu.Unlock()
	if !ok || !reflect.DeepEqual(old, c) {
		s.publish(EventContract, c.clone())
	}
}

// SetStatus stores the server status and publishes if it changed.
func (s *State) SetStatus(st Status) {
	st = st.clone()
	s.mu.Lock()
	changed := !s.haveStatus || !reflect.DeepEqual(s.status, st)
	s.status, s.haveStatus = st, true
	s.mu.Unlock()
	if changed {
		s.publish(EventStatus, st.clone())
	}
}

// Agent returns the cached agent.
func (s *State) Agent() (Agent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.agent, s.haveAgent
}

// Ships returns all ships sorted by symbol.
func (s *State) Ships() []Ship {
	s.mu.RLock()
	out := make([]Ship, 0, len(s.ships))
	for _, sh := range s.ships {
		out = append(out, sh.clone())
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out
}

// Ship returns one ship.
func (s *State) Ship(symbol string) (Ship, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sh, ok := s.ships[symbol]
	return sh.clone(), ok
}

// Contracts returns open contracts first, then by deadline (ties by ID).
func (s *State) Contracts() []Contract {
	s.mu.RLock()
	out := make([]Contract, 0, len(s.contracts))
	for _, c := range s.contracts {
		out = append(out, c.clone())
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Fulfilled != b.Fulfilled {
			return !a.Fulfilled
		}
		if !a.Deadline.Equal(b.Deadline) {
			return a.Deadline.Before(b.Deadline)
		}
		return a.ID < b.ID
	})
	return out
}

// Status returns the cached server status.
func (s *State) Status() (Status, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status.clone(), s.haveStatus
}

// Loaded is true once both the agent and ships have been set.
func (s *State) Loaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.haveAgent && s.haveShips
}

// Reset clears everything the State holds, publishing nothing.
func (s *State) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agent, s.haveAgent = Agent{}, false
	s.ships, s.haveShips = map[string]Ship{}, false
	s.contracts = map[string]Contract{}
	s.status, s.haveStatus = Status{}, false
}
