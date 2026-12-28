// Package world caches game-world data (waypoints, markets, shipyards, jump
// gates, surveys and transactions) in SQLite and fetches it on demand.
//
// Methods that call the API use the priority set on the caller's context;
// world never sets one itself.
package world

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// PriceTTL is how long a market or shipyard fetched while a ship is present
// is served from the cache before it is fetched again.
const PriceTTL = 60 * time.Second

// UnpricedRetry is how old an unpriced cached market or shipyard must be before
// it is fetched again once one of our ships is present, so a ship that has
// just arrived sees prices without waiting out PriceTTL.
const UnpricedRetry = 5 * time.Second

// constructionTTL is how long a construction site fetched into memory is
// served before it is fetched again.
const constructionTTL = 60 * time.Second

const pageLimit = 20

// Waypoint is a waypoint of a system.
type Waypoint struct {
	Symbol, System, Type string
	X, Y                 int
	Traits               []string
	Charted              bool
	IsUnderConstruction  bool
}

// Material is one good required to finish a construction site.
type Material struct {
	Symbol              string
	Required, Fulfilled int
}

// Construction is a waypoint's construction site.
type Construction struct {
	Waypoint   string
	Materials  []Material
	IsComplete bool
}

// Has reports whether the waypoint carries the trait.
func (w Waypoint) Has(trait string) bool {
	for _, t := range w.Traits {
		if t == trait {
			return true
		}
	}
	return false
}

// Good is one market entry. Kind is IMPORT, EXPORT or EXCHANGE. Priced is
// false until a fetch made while a ship was present.
type Good struct {
	Symbol, Kind     string
	Purchase, Sell   int64
	Volume           int64
	Supply, Activity string
	Priced           bool
}

// Market is a waypoint's market. Priced is true when any good has prices.
// PricedAt is the time of the last fetch that carried prices; it is zero
// when the market was never priced.
type Market struct {
	Waypoint  string
	Goods     []Good
	FetchedAt time.Time
	PricedAt  time.Time
	Priced    bool
}

// Age is how long ago the market was last priced. ok is false when it never was.
func (m Market) Age(now time.Time) (time.Duration, bool) {
	if m.PricedAt.IsZero() {
		return 0, false
	}
	return now.Sub(m.PricedAt), true
}

// Fresh reports whether the market was priced less than maxAge ago.
func (m Market) Fresh(now time.Time, maxAge time.Duration) bool {
	age, ok := m.Age(now)
	return ok && age < maxAge
}

// Offer is one ship type a shipyard sells.
type Offer struct {
	Type, Name, Supply, Activity string
	Price                        int64
	Priced                       bool
	Spec                         *ShipSpec
}

// Shipyard is a waypoint's shipyard. Priced is true when any offer has a price.
type Shipyard struct {
	Waypoint  string
	Offers    []Offer
	FetchedAt time.Time
	Priced    bool
}

// ShipPrice is one recorded price of a ship type at a shipyard.
type ShipPrice struct {
	Waypoint, Type, Supply, Activity string
	At                               time.Time
	Price                            int64
}

// Survey is a mining survey.
type Survey struct {
	Signature, Waypoint, Size string
	Deposits                  []string
	Expires                   time.Time
	Raw                       json.RawMessage
}

// APIError is a non-200 answer from the API.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("SpaceTraders returned %d.", e.Status)
}

// EventMarket is published, with the waypoint (a string) as payload, after
// a priced market fetch is stored.
const EventMarket = "market"

// Options configures New.
type Options struct {
	Client *stapi.ClientWithResponses
	Store  *store.Store
	State  *fleet.State
	Clock  clock.Clock
	Logger *slog.Logger
	Bus    *bus.Bus // may be nil
}

// World reads and writes the cached game world.
type World struct {
	o Options
	// locks serialises check-then-fetch per key so concurrent callers of one
	// key share one fetch while different keys fetch side by side.
	locks keyLocks

	constructionMu sync.Mutex
	constructions  map[string]cachedConstruction

	// factions, reputation and supplyChain are each guarded by their key in locks.
	factions     []Faction
	reputation   map[string]int
	reputationAt time.Time
	supplyChain  map[string][]string
}

type cachedConstruction struct {
	at time.Time
	c  Construction
}

// New returns a World.
func New(o Options) *World {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &World{o: o}
}

// stamp normalises times to UTC whole seconds so text comparison in SQLite
// orders them correctly.
func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func (w *World) now() time.Time { return stamp(w.o.Clock.Now()) }

func (w *World) q() *db.Queries { return w.o.Store.Q }

// SystemOf returns the system symbol of a waypoint symbol.
func SystemOf(waypoint string) string {
	if i := strings.LastIndex(waypoint, "-"); i > 0 {
		return waypoint[:i]
	}
	return waypoint
}

// check turns a non-200 response into an APIError.
func check(status int, body []byte) error {
	if status == http.StatusOK {
		return nil
	}
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return &APIError{Status: status, Message: e.Error.Message}
}

// tx runs fn in a transaction.
func (w *World) tx(ctx context.Context, fn func(q *db.Queries) error) error {
	t, err := w.o.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(w.q().WithTx(t)); err != nil {
		_ = t.Rollback()
		return err
	}
	if err := t.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// shipPresent reports whether one of our ships is at the waypoint and not
// in transit, which is when the API shows prices. A trip whose arrival has
// passed counts as ended at its destination, as the API has it, even
// before the cached ship is refreshed.
func (w *World) shipPresent(waypoint string) bool {
	if w.o.State == nil {
		return false
	}
	now := w.o.Clock.Now()
	for _, sh := range w.o.State.Ships() {
		at, status := sh.Nav.Waypoint, sh.Nav.Status
		if status == "IN_TRANSIT" && !sh.Nav.Arrival.After(now) {
			at, status = sh.Nav.Destination, "IN_ORBIT"
		}
		if at == waypoint && status != "IN_TRANSIT" {
			return true
		}
	}
	return false
}

// stale reports whether a cached copy fetched at fetched must be fetched
// again: it is missing, or a ship is present and the copy is over PriceTTL
// old, or over UnpricedRetry old while it has no prices.
func (w *World) stale(fetched sql.NullTime, priced bool, waypoint string) bool {
	if !fetched.Valid {
		return true
	}
	if !w.shipPresent(waypoint) {
		return false
	}
	age := w.now().Sub(fetched.Time)
	return age > PriceTTL || (!priced && age > UnpricedRetry)
}

func toWaypoint(r db.Waypoint) Waypoint {
	out := Waypoint{
		Symbol: r.Symbol, System: r.System, Type: r.Type, X: int(r.X), Y: int(r.Y),
		Charted: r.Charted != 0, IsUnderConstruction: r.UnderConstruction != 0,
	}
	if r.Traits != "" {
		out.Traits = strings.Split(r.Traits, ",")
	}
	return out
}

func (w *World) upsertWaypoint(ctx context.Context, q *db.Queries, wp Waypoint) error {
	var charted, construction int64
	if wp.Charted {
		charted = 1
	}
	if wp.IsUnderConstruction {
		construction = 1
	}
	if err := q.UpsertWaypoint(ctx, db.UpsertWaypointParams{
		Symbol: wp.Symbol, System: wp.System, Type: wp.Type, X: int64(wp.X), Y: int64(wp.Y),
		Traits: strings.Join(wp.Traits, ","), Charted: charted, UnderConstruction: construction,
	}); err != nil {
		return fmt.Errorf("store waypoint: %w", err)
	}
	return nil
}

// Waypoints returns every waypoint of a system sorted by symbol, fetching
// all pages the first time and serving SQLite afterwards.
func (w *World) Waypoints(ctx context.Context, system string) ([]Waypoint, error) {
	defer w.locks.lock("system:" + system)()
	if _, err := w.q().GetSystemFetch(ctx, system); errors.Is(err, sql.ErrNoRows) {
		if err := w.fetchWaypoints(ctx, system); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, fmt.Errorf("system fetch: %w", err)
	}
	rows, err := w.q().WaypointsBySystem(ctx, system)
	if err != nil {
		return nil, fmt.Errorf("waypoints: %w", err)
	}
	out := make([]Waypoint, len(rows))
	for i, r := range rows {
		out[i] = toWaypoint(r)
	}
	return out, nil
}

func (w *World) fetchWaypoints(ctx context.Context, system string) error {
	var all []Waypoint
	for page := 1; ; page++ {
		p, limit := page, pageLimit
		resp, err := w.o.Client.GetSystemWaypointsWithResponse(ctx, system, &stapi.GetSystemWaypointsParams{Page: &p, Limit: &limit})
		if err != nil {
			return fmt.Errorf("fetch waypoints: %w", err)
		}
		if err := check(resp.StatusCode(), resp.Body); err != nil {
			return err
		}
		got, total, err := decodeWaypointPage(resp.Body)
		if err != nil {
			return err
		}
		all = append(all, got...)
		if len(got) == 0 || len(all) >= total {
			break
		}
	}
	return w.tx(ctx, func(q *db.Queries) error {
		for _, wp := range all {
			if err := w.upsertWaypoint(ctx, q, wp); err != nil {
				return err
			}
		}
		if err := q.PutSystemFetch(ctx, db.PutSystemFetchParams{System: system, FetchedAt: w.now()}); err != nil {
			return fmt.Errorf("store system fetch: %w", err)
		}
		return nil
	})
}

// Waypoint returns one waypoint, loading its system if needed. ok is false
// when the system has no such waypoint.
func (w *World) Waypoint(ctx context.Context, symbol string) (Waypoint, bool, error) {
	get := func() (Waypoint, bool, error) {
		r, err := w.q().GetWaypoint(ctx, symbol)
		if errors.Is(err, sql.ErrNoRows) {
			return Waypoint{}, false, nil
		}
		if err != nil {
			return Waypoint{}, false, fmt.Errorf("waypoint: %w", err)
		}
		return toWaypoint(r), true, nil
	}
	if wp, ok, err := get(); ok || err != nil {
		return wp, ok, err
	}
	if _, err := w.Waypoints(ctx, SystemOf(symbol)); err != nil {
		return Waypoint{}, false, err
	}
	return get()
}

// PutWaypoint stores one waypoint without marking its system as fetched.
func (w *World) PutWaypoint(ctx context.Context, wp Waypoint) error {
	return w.upsertWaypoint(ctx, w.q(), wp)
}

func toGood(r db.MarketGood) Good {
	return Good{
		Symbol: r.Good, Kind: r.Kind, Purchase: r.Purchase.Int64, Sell: r.Sell.Int64,
		Volume: r.Volume.Int64, Supply: r.Supply.String, Activity: r.Activity.String,
		Priced: r.Purchase.Valid,
	}
}

// Market returns a waypoint's market. It is fetched when never fetched, and
// again when one of our ships is there and the copy is over PriceTTL old.
// Prices are stored only when the response carries them.
func (w *World) Market(ctx context.Context, waypoint string) (Market, error) {
	defer w.locks.lock("market:" + waypoint)()
	var fetched sql.NullTime
	switch at, err := w.q().GetMarketFetch(ctx, waypoint); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return Market{}, fmt.Errorf("market fetch: %w", err)
	default:
		fetched = sql.NullTime{Time: at.FetchedAt, Valid: true}
	}
	priced := false
	if fetched.Valid {
		rows, err := w.q().MarketGoods(ctx, waypoint)
		if err != nil {
			return Market{}, fmt.Errorf("market goods: %w", err)
		}
		for _, r := range rows {
			priced = priced || r.Purchase.Valid
		}
	}
	if w.stale(fetched, priced, waypoint) {
		if err := w.fetchMarket(ctx, waypoint); err != nil {
			return Market{}, err
		}
	}
	return w.loadMarket(ctx, waypoint)
}

func (w *World) fetchMarket(ctx context.Context, waypoint string) error {
	resp, err := w.o.Client.GetMarketWithResponse(ctx, SystemOf(waypoint), waypoint)
	if err != nil {
		return fmt.Errorf("fetch market: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return err
	}
	m, err := decodeMarket(resp.Body)
	if err != nil {
		return err
	}
	now := w.now()
	err = w.tx(ctx, func(q *db.Queries) error {
		if m.Priced {
			if err := q.DeleteMarketGoods(ctx, waypoint); err != nil {
				return fmt.Errorf("clear market goods: %w", err)
			}
		}
		for _, g := range m.Goods {
			var err error
			if m.Priced {
				err = q.UpsertGoodPriced(ctx, db.UpsertGoodPricedParams{
					Waypoint: waypoint, Good: g.Symbol, Kind: g.Kind,
					Purchase: sql.NullInt64{Int64: g.Purchase, Valid: true},
					Sell:     sql.NullInt64{Int64: g.Sell, Valid: true},
					Supply:   sql.NullString{String: g.Supply, Valid: true},
					Activity: sql.NullString{String: g.Activity, Valid: true},
					Volume:   sql.NullInt64{Int64: g.Volume, Valid: true},
				})
				if err == nil {
					err = q.InsertMarketPrice(ctx, db.InsertMarketPriceParams{
						Waypoint: waypoint, Good: g.Symbol, At: now, Purchase: g.Purchase, Sell: g.Sell,
						Supply: g.Supply, Activity: g.Activity, Volume: g.Volume,
					})
				}
			} else {
				err = q.UpsertGoodKind(ctx, db.UpsertGoodKindParams{Waypoint: waypoint, Good: g.Symbol, Kind: g.Kind})
			}
			if err != nil {
				return fmt.Errorf("store market good: %w", err)
			}
		}
		if err := q.PutMarketFetch(ctx, db.PutMarketFetchParams{Waypoint: waypoint, FetchedAt: now}); err != nil {
			return fmt.Errorf("store market fetch: %w", err)
		}
		if !m.Priced {
			return nil
		}
		if err := q.PutMarketPricedAt(ctx, db.PutMarketPricedAtParams{PricedAt: sql.NullTime{Time: now, Valid: true}, Waypoint: waypoint}); err != nil {
			return fmt.Errorf("store market priced at: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if m.Priced && w.o.Bus != nil {
		w.o.Bus.Publish(bus.Event{Type: EventMarket, Payload: waypoint})
	}
	return nil
}

// CachedMarket returns the stored copy of a waypoint's market and never
// fetches. ok is false when it was never fetched. Live page updates use it,
// so they cost no API calls.
//
// It does not take the market lock, which is held across a network fetch: every open
// page's live updates read here, and must not wait for a page load's
// fetch. It only reads SQLite, and the read runs in one transaction while
// fetchMarket writes in one, so it never sees half a market.
func (w *World) CachedMarket(ctx context.Context, waypoint string) (Market, bool, error) {
	var m Market
	ok := false
	err := w.tx(ctx, func(q *db.Queries) error {
		if _, err := q.GetMarketFetch(ctx, waypoint); errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("market fetch: %w", err)
		}
		var err error
		m, err = loadMarket(ctx, q, waypoint)
		ok = err == nil
		return err
	})
	if err != nil {
		return Market{}, false, err
	}
	return m, ok, nil
}

func (w *World) loadMarket(ctx context.Context, waypoint string) (Market, error) {
	return loadMarket(ctx, w.q(), waypoint)
}

func loadMarket(ctx context.Context, q *db.Queries, waypoint string) (Market, error) {
	at, err := q.GetMarketFetch(ctx, waypoint)
	if err != nil {
		return Market{}, fmt.Errorf("market fetch: %w", err)
	}
	rows, err := q.MarketGoods(ctx, waypoint)
	if err != nil {
		return Market{}, fmt.Errorf("market goods: %w", err)
	}
	m := Market{Waypoint: waypoint, FetchedAt: at.FetchedAt.UTC(), Goods: make([]Good, len(rows))}
	if at.PricedAt.Valid {
		m.PricedAt = at.PricedAt.Time.UTC()
	}
	for i, r := range rows {
		m.Goods[i] = toGood(r)
		m.Priced = m.Priced || m.Goods[i].Priced
	}
	return m, nil
}

// Shipyard returns a waypoint's shipyard, with the same fetch rules as
// Market.
func (w *World) Shipyard(ctx context.Context, waypoint string) (Shipyard, error) {
	defer w.locks.lock("shipyard:" + waypoint)()
	var fetched sql.NullTime
	switch at, err := w.q().GetShipyardFetch(ctx, waypoint); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return Shipyard{}, fmt.Errorf("shipyard fetch: %w", err)
	default:
		fetched = sql.NullTime{Time: at, Valid: true}
	}
	priced := false
	if fetched.Valid {
		rows, err := w.q().ShipyardShips(ctx, waypoint)
		if err != nil {
			return Shipyard{}, fmt.Errorf("shipyard ships: %w", err)
		}
		for _, r := range rows {
			priced = priced || r.Price.Valid
		}
	}
	if w.stale(fetched, priced, waypoint) {
		if err := w.fetchShipyard(ctx, waypoint); err != nil {
			return Shipyard{}, err
		}
	}
	return loadShipyard(ctx, w.q(), waypoint)
}

// CachedShipyard returns the stored copy of a waypoint's shipyard and never
// fetches. ok is false when it was never fetched. Like CachedMarket it takes
// no fetch lock and reads in one transaction, so it never sees half a copy.
func (w *World) CachedShipyard(ctx context.Context, waypoint string) (Shipyard, bool, error) {
	var y Shipyard
	ok := false
	err := w.tx(ctx, func(q *db.Queries) error {
		if _, err := q.GetShipyardFetch(ctx, waypoint); errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("shipyard fetch: %w", err)
		}
		var err error
		y, err = loadShipyard(ctx, q, waypoint)
		ok = err == nil
		return err
	})
	if err != nil {
		return Shipyard{}, false, err
	}
	return y, ok, nil
}

func loadShipyard(ctx context.Context, q *db.Queries, waypoint string) (Shipyard, error) {
	at, err := q.GetShipyardFetch(ctx, waypoint)
	if err != nil {
		return Shipyard{}, fmt.Errorf("shipyard fetch: %w", err)
	}
	rows, err := q.ShipyardShips(ctx, waypoint)
	if err != nil {
		return Shipyard{}, fmt.Errorf("shipyard ships: %w", err)
	}
	y := Shipyard{Waypoint: waypoint, FetchedAt: at.UTC(), Offers: make([]Offer, len(rows))}
	for i, r := range rows {
		y.Offers[i] = Offer{
			Type: r.Type, Name: r.Name, Supply: r.Supply.String,
			Price: r.Price.Int64, Priced: r.Price.Valid,
		}
		y.Priced = y.Priced || r.Price.Valid
	}
	return y, nil
}

func (w *World) fetchShipyard(ctx context.Context, waypoint string) error {
	resp, err := w.o.Client.GetShipyardWithResponse(ctx, SystemOf(waypoint), waypoint)
	if err != nil {
		return fmt.Errorf("fetch shipyard: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return err
	}
	y, err := decodeShipyard(resp.Body)
	if err != nil {
		return err
	}
	return w.tx(ctx, func(q *db.Queries) error {
		now := w.now()
		if y.Priced {
			if err := q.DeleteShipyardShips(ctx, waypoint); err != nil {
				return fmt.Errorf("clear shipyard ships: %w", err)
			}
		}
		for _, o := range y.Offers {
			var err error
			if y.Priced {
				err = q.UpsertShipyardShipPriced(ctx, db.UpsertShipyardShipPricedParams{
					Waypoint: waypoint, Type: o.Type, Name: o.Name,
					Price:  sql.NullInt64{Int64: o.Price, Valid: true},
					Supply: sql.NullString{String: o.Supply, Valid: true},
				})
				if err == nil {
					err = q.InsertShipyardPrice(ctx, db.InsertShipyardPriceParams{
						Waypoint: waypoint, Type: o.Type, At: now, Price: o.Price,
						Supply: o.Supply, Activity: o.Activity,
					})
				}
				if err == nil {
					var raw []byte
					if raw, err = json.Marshal(o.Spec); err == nil {
						err = q.UpsertShipSpec(ctx, db.UpsertShipSpecParams{
							Type: o.Type, Spec: string(raw), UpdatedAt: now,
						})
					} else {
						err = fmt.Errorf("marshal ship spec: %w", err)
					}
				}
			} else {
				err = q.UpsertShipyardShipName(ctx, db.UpsertShipyardShipNameParams{Waypoint: waypoint, Type: o.Type, Name: o.Name})
			}
			if err != nil {
				return fmt.Errorf("store shipyard ship: %w", err)
			}
		}
		if err := q.PutShipyardFetch(ctx, db.PutShipyardFetchParams{Waypoint: waypoint, FetchedAt: now}); err != nil {
			return fmt.Errorf("store shipyard fetch: %w", err)
		}
		return nil
	})
}

// ShipSpecs returns every recorded ship specification keyed by ship type.
func (w *World) ShipSpecs(ctx context.Context) (map[string]ShipSpec, error) {
	rows, err := w.q().ListShipSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("ship specs: %w", err)
	}
	out := make(map[string]ShipSpec, len(rows))
	for _, r := range rows {
		var spec ShipSpec
		if err := json.Unmarshal([]byte(r.Spec), &spec); err != nil {
			return nil, fmt.Errorf("decode ship spec %s: %w", r.Type, err)
		}
		out[r.Type] = spec
	}
	return out, nil
}

// ShipPrices returns the recorded price history of one ship type, ordered by
// shipyard and time.
func (w *World) ShipPrices(ctx context.Context, shipType string) ([]ShipPrice, error) {
	rows, err := w.q().ShipyardPriceHistory(ctx, shipType)
	if err != nil {
		return nil, fmt.Errorf("ship prices: %w", err)
	}
	out := make([]ShipPrice, len(rows))
	for i, r := range rows {
		out[i] = ShipPrice{
			Waypoint: r.Waypoint, Type: r.Type, At: r.At.UTC(), Price: r.Price,
			Supply: r.Supply, Activity: r.Activity,
		}
	}
	return out, nil
}

// JumpGate returns the waypoints a gate connects to, fetched once.
func (w *World) JumpGate(ctx context.Context, waypoint string) ([]string, error) {
	defer w.locks.lock("gate:" + waypoint)()
	raw, err := w.q().GetJumpGate(ctx, waypoint)
	if err == nil {
		return splitList(raw), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("jump gate: %w", err)
	}
	resp, err := w.o.Client.GetJumpGateWithResponse(ctx, SystemOf(waypoint), waypoint)
	if err != nil {
		return nil, fmt.Errorf("fetch jump gate: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return nil, err
	}
	conns, err := decodeJumpGate(resp.Body)
	if err != nil {
		return nil, err
	}
	if err := w.q().PutJumpGate(ctx, db.PutJumpGateParams{
		Waypoint: waypoint, Connections: strings.Join(conns, ","), FetchedAt: w.now(),
	}); err != nil {
		return nil, fmt.Errorf("store jump gate: %w", err)
	}
	return conns, nil
}

func splitList(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// Construction returns a waypoint's construction site, fetching it when it is
// not in the in-memory cache or the cached copy is over 60 seconds old. When
// the site is complete, the stored waypoint's under-construction flag is
// cleared.
func (w *World) Construction(ctx context.Context, waypoint string) (Construction, error) {
	defer w.locks.lock("construction:" + waypoint)()
	now := w.o.Clock.Now()
	w.constructionMu.Lock()
	if e, ok := w.constructions[waypoint]; ok && now.Before(e.at.Add(constructionTTL)) {
		c := copyConstruction(e.c)
		w.constructionMu.Unlock()
		return c, nil
	}
	w.constructionMu.Unlock()

	resp, err := w.o.Client.GetConstructionWithResponse(ctx, SystemOf(waypoint), waypoint)
	if err != nil {
		return Construction{}, fmt.Errorf("fetch construction: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return Construction{}, err
	}
	c, err := decodeConstruction(resp.Body, waypoint)
	if err != nil {
		return Construction{}, err
	}
	if c.IsComplete {
		if err := w.q().ClearWaypointConstruction(ctx, waypoint); err != nil {
			return Construction{}, fmt.Errorf("clear waypoint construction: %w", err)
		}
	}
	cached := copyConstruction(c)
	w.constructionMu.Lock()
	if w.constructions == nil {
		w.constructions = map[string]cachedConstruction{}
	}
	w.constructions[waypoint] = cachedConstruction{at: w.o.Clock.Now(), c: cached}
	w.constructionMu.Unlock()
	return c, nil
}

func copyConstruction(c Construction) Construction {
	c.Materials = append([]Material(nil), c.Materials...)
	return c
}

// ForgetConstruction drops any cached construction details for waypoint so
// the next read fetches them again.
func (w *World) ForgetConstruction(waypoint string) {
	w.constructionMu.Lock()
	delete(w.constructions, waypoint)
	w.constructionMu.Unlock()
}

// AddSurveys stores the surveys in raw (the response's surveys array) for a
// waypoint and returns them.
func (w *World) AddSurveys(ctx context.Context, raw json.RawMessage, waypoint string) ([]Survey, error) {
	surveys, err := decodeSurveys(raw, waypoint)
	if err != nil {
		return nil, err
	}
	err = w.tx(ctx, func(q *db.Queries) error {
		for _, s := range surveys {
			if err := q.PutSurvey(ctx, db.PutSurveyParams{
				Signature: s.Signature, Waypoint: s.Waypoint, Size: s.Size,
				Deposits: strings.Join(s.Deposits, ","), ExpiresAt: s.Expires, Raw: string(s.Raw),
			}); err != nil {
				return fmt.Errorf("store survey: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return surveys, nil
}

var sizeRank = map[string]int{"LARGE": 3, "MODERATE": 2, "SMALL": 1}

// Surveys returns a waypoint's unexpired surveys, largest size first and
// then latest expiry first.
func (w *World) Surveys(ctx context.Context, waypoint string) ([]Survey, error) {
	rows, err := w.q().LiveSurveys(ctx, db.LiveSurveysParams{Waypoint: waypoint, Now: w.now()})
	if err != nil {
		return nil, fmt.Errorf("surveys: %w", err)
	}
	out := make([]Survey, len(rows))
	for i, r := range rows {
		deposits := []string{}
		if r.Deposits != "" {
			deposits = strings.Split(r.Deposits, ",")
		}
		out[i] = Survey{
			Signature: r.Signature, Waypoint: r.Waypoint, Size: r.Size, Deposits: deposits,
			Expires: r.ExpiresAt.UTC(), Raw: json.RawMessage(r.Raw),
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return sizeRank[out[i].Size] > sizeRank[out[j].Size] })
	return out, nil
}

// DropSurvey forgets a survey, for example after the API rejects it.
func (w *World) DropSurvey(ctx context.Context, signature string) error {
	if err := w.q().DeleteSurvey(ctx, signature); err != nil {
		return fmt.Errorf("drop survey: %w", err)
	}
	return nil
}

// RecordTransaction stores a transaction. A zero At is replaced by the
// clock's time.
func (w *World) RecordTransaction(ctx context.Context, t fleet.Transaction) error {
	at := t.At
	if at.IsZero() {
		at = w.o.Clock.Now()
	}
	if err := w.q().InsertTransaction(ctx, db.InsertTransactionParams{
		At: stamp(at), Ship: t.Ship, Waypoint: t.Waypoint, Good: t.Good, Type: t.Type,
		Units: int64(t.Units), PricePerUnit: t.PricePerUnit, Total: t.Total,
	}); err != nil {
		return fmt.Errorf("record transaction: %w", err)
	}
	return nil
}

// Transactions returns the newest recorded transactions, newest first.
func (w *World) Transactions(ctx context.Context, limit int) ([]fleet.Transaction, error) {
	rows, err := w.q().RecentTransactions(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("transactions: %w", err)
	}
	out := make([]fleet.Transaction, len(rows))
	for i, r := range rows {
		out[i] = fleet.Transaction{
			Waypoint: r.Waypoint, Ship: r.Ship, Good: r.Good, Type: r.Type, Units: int(r.Units),
			PricePerUnit: r.PricePerUnit, Total: r.Total, At: r.At.UTC(),
		}
	}
	return out, nil
}

// Markets returns the market of every MARKETPLACE waypoint of a system,
// sorted by waypoint. A market never fetched is fetched once; a cached one is
// served as it is, even with a ship present, so listing costs no price
// refetch.
func (w *World) Markets(ctx context.Context, system string) ([]Market, error) {
	wps, err := w.Waypoints(ctx, system)
	if err != nil {
		return nil, err
	}
	var out []Market
	for _, wp := range wps {
		if !wp.Has("MARKETPLACE") {
			continue
		}
		m, ok, err := w.CachedMarket(ctx, wp.Symbol)
		if err != nil {
			return nil, err
		}
		if !ok {
			if m, err = w.Market(ctx, wp.Symbol); err != nil {
				return nil, err
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Waypoint < out[j].Waypoint })
	return out, nil
}

// CachedShipyards returns the cached copy of every SHIPYARD waypoint of a
// system whose waypoints are cached, sorted by waypoint. It never fetches: a
// shipyard never read, or a system never listed, is left out.
func (w *World) CachedShipyards(ctx context.Context, system string) ([]Shipyard, error) {
	rows, err := w.q().WaypointsBySystem(ctx, system)
	if err != nil {
		return nil, fmt.Errorf("waypoints: %w", err)
	}
	var out []Shipyard
	for _, r := range rows {
		if !toWaypoint(r).Has("SHIPYARD") {
			continue
		}
		y, ok, err := w.CachedShipyard(ctx, r.Symbol)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, y)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Waypoint < out[j].Waypoint })
	return out, nil
}

// CachedWaypoints returns the stored waypoints of a system sorted by symbol
// and never fetches: a system never listed gives none.
func (w *World) CachedWaypoints(ctx context.Context, system string) ([]Waypoint, error) {
	rows, err := w.q().WaypointsBySystem(ctx, system)
	if err != nil {
		return nil, fmt.Errorf("waypoints: %w", err)
	}
	out := make([]Waypoint, len(rows))
	for i, r := range rows {
		out[i] = toWaypoint(r)
	}
	return out, nil
}
