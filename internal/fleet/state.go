package fleet

import (
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
)

// State is the in-memory cache of game state. Changes are published on the bus.
//
// Every write carries the time its data was observed (when its request was
// sent). A write older than what is stored for that agent, ship or contract
// is ignored, item by item, so a slow background fetch never undoes a newer
// action result. Equal times apply. Writes and their events are serialised,
// so subscribers see events in write order.
type State struct {
	bus *bus.Bus

	// wmu is held across each write and its Publish calls. bus.Publish never
	// blocks, so holding it while publishing cannot deadlock.
	wmu sync.Mutex

	mu            sync.RWMutex
	agent         Agent
	haveAgent     bool
	agentObserved time.Time
	ships         map[string]Ship
	// shipObserved outlives a removed ship, so an older list cannot bring it back.
	shipObserved     map[string]time.Time
	haveShips        bool
	contracts        map[string]Contract
	haveContracts    bool
	contractObserved map[string]time.Time
	status           Status
	haveStatus       bool
}

// NewState returns an empty State. b may be nil (no events).
func NewState(b *bus.Bus) *State {
	s := &State{bus: b}
	s.clear()
	return s
}

// clear empties every field. The caller holds mu (or owns s exclusively).
func (s *State) clear() {
	s.agent, s.haveAgent, s.agentObserved = Agent{}, false, time.Time{}
	s.ships, s.shipObserved, s.haveShips = map[string]Ship{}, map[string]time.Time{}, false
	s.contracts, s.contractObserved, s.haveContracts = map[string]Contract{}, map[string]time.Time{}, false
	s.status, s.haveStatus = Status{}, false
}

func (s *State) publish(typ string, payload any) {
	if s.bus != nil {
		s.bus.Publish(bus.Event{Type: typ, Payload: payload})
	}
}

// Subscribe subscribes to the State's bus. With no bus the channel is nil
// (it never delivers) and the func does nothing.
func (s *State) Subscribe(buffer int) (<-chan bus.Event, func()) {
	if s.bus == nil {
		return nil, func() {}
	}
	return s.bus.Subscribe(buffer)
}

// stale reports whether a write observed at t is older than the stored one.
func stale(m map[string]time.Time, key string, t time.Time) bool {
	old, ok := m[key]
	return ok && t.Before(old)
}

// SetAgent stores the agent and publishes if it changed. It does nothing if
// observed is older than the stored agent's observation.
func (s *State) SetAgent(a Agent, observed time.Time) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	if s.haveAgent && observed.Before(s.agentObserved) {
		s.mu.Unlock()
		return
	}
	changed := !s.haveAgent || s.agent != a
	s.agent, s.haveAgent, s.agentObserved = a, true, observed
	s.mu.Unlock()
	if changed {
		s.publish(EventAgent, a)
	}
}

// SetShips stores the ship list observed at observed, publishing one event
// per changed or added ship. Ships stored with a newer observation are left
// as they are. A ship missing from the list is removed, publishing
// EventShipRemoved, only if its stored observation is before observed.
func (s *State) SetShips(ships []Ship, observed time.Time) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	listed := make(map[string]bool, len(ships))
	var changed []Ship
	for _, in := range ships {
		sh := in.clone()
		listed[sh.Symbol] = true
		if stale(s.shipObserved, sh.Symbol, observed) {
			continue
		}
		if old, ok := s.ships[sh.Symbol]; !ok || !reflect.DeepEqual(old, sh) {
			changed = append(changed, sh)
		}
		s.ships[sh.Symbol], s.shipObserved[sh.Symbol] = sh, observed
	}
	var removed []string
	for sym := range s.ships {
		if !listed[sym] && s.shipObserved[sym].Before(observed) {
			delete(s.ships, sym)
			s.shipObserved[sym] = observed
			removed = append(removed, sym)
		}
	}
	s.haveShips = true
	s.mu.Unlock()
	sort.Strings(removed)
	for _, sh := range changed {
		s.publish(EventShip, sh.clone())
	}
	for _, sym := range removed {
		s.publish(EventShipRemoved, sym)
	}
}

// PutShip stores one ship and publishes if it changed. It does nothing if
// observed is older than the ship's stored observation.
func (s *State) PutShip(sh Ship, observed time.Time) {
	sh = sh.clone()
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	if stale(s.shipObserved, sh.Symbol, observed) {
		s.mu.Unlock()
		return
	}
	old, ok := s.ships[sh.Symbol]
	s.ships[sh.Symbol], s.shipObserved[sh.Symbol] = sh, observed
	s.mu.Unlock()
	if !ok || !reflect.DeepEqual(old, sh) {
		s.publish(EventShip, sh.clone())
	}
}

// UpdateShip applies fn to a copy of the stored ship and stores the result,
// publishing if it changed. It returns false and does nothing if the ship is
// unknown or observed is older than the ship's stored observation. fn must
// not change the symbol.
func (s *State) UpdateShip(symbol string, observed time.Time, fn func(*Ship)) bool {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	old, ok := s.ships[symbol]
	if !ok || stale(s.shipObserved, symbol, observed) {
		s.mu.Unlock()
		return false
	}
	sh := old.clone()
	fn(&sh)
	sh = sh.clone()
	sh.Symbol = symbol
	s.ships[symbol], s.shipObserved[symbol] = sh, observed
	s.mu.Unlock()
	if !reflect.DeepEqual(old, sh) {
		s.publish(EventShip, sh.clone())
	}
	return true
}

// RemoveShip removes a ship and publishes EventShipRemoved. It does nothing
// if the ship is unknown or observed is older than its stored observation.
func (s *State) RemoveShip(symbol string, observed time.Time) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	_, ok := s.ships[symbol]
	if !ok || stale(s.shipObserved, symbol, observed) {
		s.mu.Unlock()
		return
	}
	delete(s.ships, symbol)
	s.shipObserved[symbol] = observed
	s.mu.Unlock()
	s.publish(EventShipRemoved, symbol)
}

// SetContracts stores the contract list observed at observed, publishing one
// event per changed or added contract. Contracts stored with a newer
// observation are left as they are; a contract missing from the list is
// dropped only if its stored observation is before observed.
func (s *State) SetContracts(cs []Contract, observed time.Time) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	s.haveContracts = true
	listed := make(map[string]bool, len(cs))
	var changed []Contract
	for _, in := range cs {
		c := in.clone()
		listed[c.ID] = true
		if stale(s.contractObserved, c.ID, observed) {
			continue
		}
		if old, ok := s.contracts[c.ID]; !ok || !reflect.DeepEqual(old, c) {
			changed = append(changed, c)
		}
		s.contracts[c.ID], s.contractObserved[c.ID] = c, observed
	}
	for id := range s.contracts {
		if !listed[id] && s.contractObserved[id].Before(observed) {
			delete(s.contracts, id)
			s.contractObserved[id] = observed
		}
	}
	s.mu.Unlock()
	for _, c := range changed {
		s.publish(EventContract, c.clone())
	}
}

// PutContract stores one contract and publishes if it changed. It does
// nothing if observed is older than the contract's stored observation.
func (s *State) PutContract(c Contract, observed time.Time) {
	c = c.clone()
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	if stale(s.contractObserved, c.ID, observed) {
		s.mu.Unlock()
		return
	}
	old, ok := s.contracts[c.ID]
	s.contracts[c.ID], s.contractObserved[c.ID] = c, observed
	s.mu.Unlock()
	if !ok || !reflect.DeepEqual(old, c) {
		s.publish(EventContract, c.clone())
	}
}

// SetStatus stores the server status and publishes if it changed.
func (s *State) SetStatus(st Status) {
	st = st.clone()
	s.wmu.Lock()
	defer s.wmu.Unlock()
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

// ContractsLoaded is true once a contract list has been set, empty or not.
func (s *State) ContractsLoaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.haveContracts
}

// Reset clears everything the State holds, observation times included,
// publishing nothing.
func (s *State) Reset() {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
}
