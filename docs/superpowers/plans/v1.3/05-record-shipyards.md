# 05 Record ship prices and specs

Read `00-rules.md` first. Needs task 04.

Probes already read the shipyard at their post every hour (`internal/automation/probe.go`, and `watchList` already includes shipyard-only waypoints). Change nothing in automation. Only save more of what is already read.

The API sends a `ships` list only while one of our ships is at the yard. Each ship has: type, name, description, supply, activity, purchasePrice, frame, reactor, engine, modules, mounts, crew. Field names are in `api/spec/models/ShipyardShip.json`, `ShipFrame.json`, `ShipReactor.json`, `ShipEngine.json`, `ShipModule.json`, `ShipMount.json`. Read them; do not guess.

1. New file `internal/world/spec.go`:

```go
// ShipSpec is what a shipyard says about one ship type.
type ShipSpec struct {
	Description string     `json:"description"`
	Frame       ShipPart   `json:"frame"`
	Reactor     ShipPart   `json:"reactor"`
	Engine      ShipPart   `json:"engine"`
	Modules     []ShipPart `json:"modules"`
	Mounts      []ShipPart `json:"mounts"`
	Crew        ShipCrew   `json:"crew"`
}

// ShipPart is a frame, reactor, engine, module or mount. Unused fields are zero.
type ShipPart struct {
	Symbol         string   `json:"symbol"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Condition      float64  `json:"condition"`
	FuelCapacity   int      `json:"fuelCapacity"`
	ModuleSlots    int      `json:"moduleSlots"`
	MountingPoints int      `json:"mountingPoints"`
	PowerOutput    int      `json:"powerOutput"`
	Speed          int      `json:"speed"`
	Capacity       int      `json:"capacity"`
	Range          int      `json:"range"`
	Strength       int      `json:"strength"`
	Deposits       []string `json:"deposits"`
	Requirements   struct {
		Power int `json:"power"`
		Slots int `json:"slots"`
		Crew  int `json:"crew"`
	} `json:"requirements"`
}

type ShipCrew struct {
	Required int `json:"required"`
	Capacity int `json:"capacity"`
}

// Cargo is the total capacity of the cargo hold modules.
func (s ShipSpec) Cargo() int {
	n := 0
	for _, m := range s.Modules {
		if strings.HasPrefix(m.Symbol, "MODULE_CARGO_HOLD") {
			n += m.Capacity
		}
	}
	return n
}
```
Check in `api/spec` that the cargo hold module symbols start with `MODULE_CARGO_HOLD`, and that `condition` is a number.

2. `world.go`: add `Activity string` and `Spec *ShipSpec` to `Offer`.
3. `decode.go`, `decodeShipyard`: decode each priced ship into `ShipSpec` (embed it in the anonymous ship struct) and set `Offer.Activity` and `Offer.Spec`.
4. `world.go`, `fetchShipyard`, inside the existing transaction, for each priced offer: `InsertShipyardPrice` with `w.now()`, and `UpsertShipSpec` with `json.Marshal(o.Spec)`.
5. Add `func (w *World) ShipSpecs(ctx context.Context) (map[string]ShipSpec, error)` keyed by ship type.
6. Add `func (w *World) ShipPrices(ctx context.Context, shipType string)` returning the history rows.
7. Fake server, `internal/fakest/world.go`, `shipyardJSON`: give each ship `activity` and a believable frame, reactor, engine, modules, mounts and crew for the types it sells. Put the data in a new small function; a cargo type has at least one cargo hold module.

Check: `nix develop -c go test ./internal/world/ ./internal/fakest/ ./internal/automation/`. New tests in `internal/world`: after a priced fetch there is one price row per offer and a spec per type; an unpriced fetch writes neither.
