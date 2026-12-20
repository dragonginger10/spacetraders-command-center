# Plan 8: The Orrery (system map) and the v1.2.0 Release Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A new page, The Orrery (`/map`), draws the home system's waypoints and ships as a live SVG. Ships glide along their routes, and you can pan, zoom and open a waypoint panel. Release v1.2.0.

**Architecture:**
- **The server builds the view data; the browser draws it** (spec approach 2). `internal/web/orrery.go` turns the cached waypoints and `State.Ships()` into an `orreryData` value. The template embeds it as JSON in `<script type="application/json" id="orrery-data">`, the same way the Sanctum embeds `credit-series`. Waypoints are grouped by shared coordinates on the server, so the grouping can be tested in Go.
- **Live updates.** `messages()` in `sse.go` adds one `ship-nav` message (an `orreryShip`) wherever a `fleet.Ship` or `control.Setting` event already swaps a ship card. `app.js` re-dispatches `ship-nav` and `remove` as DOM events (`stcc:ship-nav`, `stcc:remove`) on `document`.
- **Drawing.** A new `static/orrery.js`, loaded only by `map.html`, reads the JSON and draws the SVG. It moves ships between their departure and arrival times, handles pan, zoom and Fit, opens the waypoint panel, and listens for the two DOM events.

**Tech Stack:** Go 1.27, `html/template`, htmx, SSE, plain JS and SVG. No new dependencies or build step.

**Spec:** `docs/superpowers/specs/2026-12-20-v1.2-system-map-design.md`. The v1 and v1.1 specs still hold.

## Global Constraints

- The page makes no SpaceTraders API calls. It reads `World.CachedWaypoints`, `World.CachedMarket` and `State` only.
- Page name "The Orrery", route `GET /map`, nav key `orrery`, placed after The Bazaar in the main nav.
- Empty state copy, exactly: `The heavens are unmapped.`
- Times in the JSON are Unix milliseconds (`int64`), with 0 for a zero `time.Time`.
- Colours come from the `theme.css` variables (`--green`, `--cyan`, `--purple`, `--pink`, `--red`, `--yellow`, `--orange`, `--muted`, `--fg`).
- Release version `v1.2.0`.

## Review Focus

1. **A ship outside the drawn system**, or one whose origin or destination is not cached (a manual jump): it goes in the Elsewhere list, and the script must not throw. Pinned by `TestOrreryShipElsewhere` (Task 1) and checked by hand in Task 2.
2. **In transit past its arrival time, before the next update:** the ship sits at its destination. It must not overshoot the line or snap back to its origin. The fraction is clamped to [0, 1] in Task 2.
3. **Role change while the page is open:** the marker's colour follows. Pinned by `TestSSESettingSendsShipNav` (Task 1).
4. **Waypoint symbols and traits in the embedded JSON:** escaped safely in the script tag. Pinned by `TestOrreryEmbedsJSON` (Task 1), which parses the JSON back out of the page.
5. **A system with no cached waypoints, or no agent yet:** 200 with the empty-state line and no API call. Pinned by `TestOrreryEmpty` (Task 1).

---

### Task 1: The Orrery's data, page and `ship-nav` event

**Files:**
- Create: `internal/web/orrery.go`, `internal/web/templates/map.html`, `internal/web/orrery_test.go`
- Modify: `internal/web/server.go` (page list, route), `internal/web/templates/layout.html` (nav link), `internal/web/sse.go` (`ship-nav`), `internal/web/sse_test.go`

**Interfaces:**
- Consumes: `World.CachedWaypoints(ctx, system)`, `world.SystemOf`, `s.marketView`-style price age via `ageLabel`, `s.probesByPost(ctx)`, `s.setting(ctx, ship) control.Setting`, `State.Ships()`, `State.Agent()`.
- Produces (Task 2 reads these JSON field names):

```go
type orreryWaypoint struct {
	Symbol    string   `json:"symbol"`
	Type      string   `json:"type"`
	X         int      `json:"x"`
	Y         int      `json:"y"`
	Traits    []string `json:"traits"`
	Market    bool     `json:"market"`
	PriceAge  string   `json:"priceAge"`  // ageLabel of PricedAt; "" when never priced or no market
	Probe     string   `json:"probe"`     // "" when none
	Anchor    string   `json:"anchor"`    // own symbol for an anchor
	Satellite bool     `json:"satellite"`
}
type orreryShip struct {
	Symbol      string `json:"symbol"`
	Role        string `json:"role"`   // control role constant, e.g. "TRADER"
	Status      string `json:"status"` // IN_TRANSIT, IN_ORBIT, DOCKED
	System      string `json:"system"`
	Waypoint    string `json:"waypoint"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	Departure   int64  `json:"departure"` // Unix ms, 0 if zero
	Arrival     int64  `json:"arrival"`
}
type orreryData struct {
	System    string           `json:"system"`
	Waypoints []orreryWaypoint `json:"waypoints"`
	Ships     []orreryShip     `json:"ships"`
}
func groupWaypoints(wps []world.Waypoint) []orreryWaypoint // sorted by symbol; sets Anchor, Satellite
func orreryShipOf(sh fleet.Ship, role string) orreryShip
func (s *server) orrery(w http.ResponseWriter, r *http.Request) // GET /map
```

The page data is `orreryPage{Empty bool; Map orreryData}`. `map.html` writes `{{.Map}}` straight into `<script type="application/json" id="orrery-data">`, so html/template marshals and escapes it. Do **not** copy the `template.JS` pattern of `credit-series`: that one carries numbers only, and this one carries strings.

- [ ] **Step 1: Write the failing tests** in `internal/web/orrery_test.go`, using `newEnv`, `homeAt` and `putMarket` from `markets_test.go`:
  - `TestGroupWaypoints` (pure): input A1 PLANET (0,0), A2 MOON (0,0), A3 ORBITAL_STATION (0,0), B1 ASTEROID (5,5), C1 MOON (9,9), C2 ORBITAL_STATION (9,9). Assert A1 is the anchor (`Anchor=="…A1"`, `Satellite==false`), A2 and A3 are satellites with `Anchor=="…A1"`, B1 is its own anchor, and in group C (no PLANET or GAS_GIANT) C1 is the anchor (first by symbol) with C2 its satellite. Output sorted by symbol.
  - `TestOrreryShipOf` (pure): a ship IN_TRANSIT with origin, destination, departure `t0` and arrival `t0+90s` gives `Departure == t0.UnixMilli()` and `Arrival == t0.UnixMilli()+90000`. A zero `time.Time` gives 0.
  - `TestOrreryPage`: `homeAt(t, "X1-TEST-A1")`, `putMarket(t, "X1-TEST-A1", 2*time.Minute, …)`, one ship docked at A1 with role TRADER. GET `/map` returns 200, the body contains `The Orrery` and `aria-current="page"` on the Orrery link, and the page makes no API call (`len(e.fake.Calls())` unchanged, as in `markets_test.go`).
  - `TestOrreryEmbedsJSON`: put a waypoint whose trait is `</script><b>` and pull the text of `#orrery-data` out of the body. It must `json.Unmarshal` into `orreryData`, with the trait round-tripping exactly and A1's `PriceAge == "2m"`.
  - `TestOrreryEmpty`: no agent, then an agent with no cached waypoints. Both give 200, the body contains `The heavens are unmapped.`, and there is no `orrery-data` element.
  - `TestOrreryShipElsewhere`: a ship whose `Nav.System` is `X1-OTHER`. It is still in `Ships` (the browser decides what to draw), with `System == "X1-OTHER"`.
- In `sse_test.go`:
  - `TestSSEShipSendsShipNav`: publish a `fleet.Ship`. Among the next events there is a `ship-nav` whose JSON decodes to `orreryShip` with the ship's symbol and the role from `control`.
  - `TestSSESettingSendsShipNav`: set the role to PROBE and publish the `control.Setting`. A `ship-nav` arrives with `Role == "PROBE"`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/web/ -run 'Orrery|GroupWaypoints|ShipNav' -v`
Expected: build failure (`groupWaypoints` undefined).

- [ ] **Step 3: Implement**
  - `groupWaypoints`: group by `(X, Y)`. The anchor is the group's first PLANET or GAS_GIANT by symbol, else its first member by symbol.
  - `orreryShipOf`: copy the nav fields, using `UnixMilli()` unless `IsZero()`.
  - `orrery` handler: `if !s.ready(w, r) { return }`. Read the home system as `homeMarkets` does. If there is no agent, no World, or the cache is empty, render the empty state. Otherwise fill `Market` from the `MARKETPLACE` trait, `PriceAge` from `CachedMarket` (reuse `ageLabel`, and leave it empty when there's no `PricedAt`), `Probe` from `probesByPost`, and Ships from `State.Ships()` sorted by symbol, with the role from `s.setting`. Call `s.render(w, r, "map", "The Orrery", "orrery", d)`.
  - Register `"map"` in the page list and `mux.HandleFunc("GET /map", s.orrery)`. Add the nav link `navItem .Nav "orrery" "/map" "The Orrery"` after The Bazaar.
  - `map.html` defines the `content` block (copy the block name from `markets.html`). It holds a heading, the JSON script, an `<svg id="orrery" role="img" aria-label="Map of {{system}}">`, a `<button id="orrery-fit">Fit</button>`, an empty `<aside id="orrery-panel" hidden>`, an `<ul id="orrery-elsewhere">`, and `<script src="/static/orrery.js" defer></script>`.
  - `sse.go`: in the `fleet.Ship` case append `sseMsg{"ship-nav", orreryShipOf(p, set.Role)}`. In the `control.Setting` case append `sseMsg{"ship-nav", orreryShipOf(sh, p.Role)}`.

- [ ] **Step 4: Run the web tests, then the whole suite and lint**

Run: `go test ./internal/web/ && just test && just lint`
Expected: all PASS, no lint findings. Existing SSE tests that count the messages from a ship update may need their count bumped by one. Update those, and only those.

- [ ] **Step 5: Commit**

```bash
git add internal/web
git commit -m "Add The Orrery page data and the ship-nav live event"
```

---

### Task 2: Drawing The Orrery, a moon in the fake system, and the v1.2.0 release

**Files:**
- Create: `internal/web/static/orrery.js`
- Modify: `internal/web/static/app.js` (event bridge), `internal/web/static/theme.css` (map styles), `internal/fakest/world.go` (one orbiting waypoint), `CHANGELOG.md`, `README.md`

**Interfaces:**
- Consumes: the `#orrery-data` JSON and the element ids from Task 1. DOM events `stcc:ship-nav` (`detail` is an `orreryShip`) and `stcc:remove` (`detail` is `{id}`).
- Produces: nothing later tasks use.

- [ ] **Step 1: Event bridge in `app.js`.** Inside `listen`, add `on("ship-nav", (d) => document.dispatchEvent(new CustomEvent("stcc:ship-nav", { detail: d })))`, and have the existing `remove` path also dispatch `stcc:remove` with the same `{id}`. Update the header comment listing the events.

- [ ] **Step 2: Write `orrery.js`** (an IIFE, no globals, run on `DOMContentLoaded`, and nothing if `#orrery-data` is missing). Decisions:
  - **Coordinates:** world units go straight into the SVG `viewBox`, with y as given (not flipped). Fit sets the `viewBox` to the waypoint bounds plus 10% margin (at least 20 units), and runs on load.
  - **Constant on-screen size:** keep `k = viewBox.width / svg.clientWidth`. Radii, stroke widths and font sizes are multiplied by `k` and re-applied after each zoom.
  - **Waypoints:** anchors are circles at `(x, y)`. Satellites sit evenly on a ring of radius `14 * k` around their anchor. Colour and shape by type, via a CSS class `wp-<type lowercase>`. Labels show the symbol's suffix after the last `-`, and the full symbol goes in `<title>`.
  - **Ship position:** `posOf(ship, now)`. If the status is `IN_TRANSIT` and both origin and destination are drawn, `f = clamp((now - departure) / (arrival - departure), 0, 1)`. If `arrival <= departure`, `f = 1`. The position is the linear interpolation from origin to destination, with a dashed `<line>` from origin to destination. Otherwise the ship sits at its waypoint's drawn position (a satellite's ring position if the waypoint is a satellite). Ships sharing a point fan out on a ring of `8 * k`, in symbol order.
  - **Elsewhere:** a ship whose `system !== data.system`, or whose waypoint (or origin or destination in transit) isn't among the drawn waypoints, is not drawn. It is listed in `#orrery-elsewhere` as `<li><a href="/ships/SYM">SYM</a> at WAYPOINT</li>`. Hide the list when empty.
  - **Ships:** small triangles with class `ship role-<role lowercase>`, wrapped in `<a href="/ships/SYM">`, with `<title>` showing the symbol.
  - **Animation:** `requestAnimationFrame` while any drawn ship is `IN_TRANSIT` with `now < arrival` and `document.visibilityState === "visible"`. Otherwise it stops, and it restarts on a `ship-nav` event or `visibilitychange`.
  - **Live:** `stcc:ship-nav` replaces or inserts the ship by symbol and redraws ships and Elsewhere. `stcc:remove` with an id starting `ship-` deletes that ship.
  - **Pan and zoom:** a wheel zooms by `1.15^(-sign(deltaY))` around the cursor (`preventDefault`), limited to a viewBox width between 10 units and 4× the fitted width. Pointer drag pans (with `setPointerCapture`). The `#orrery-fit` button refits.
  - **Panel:** clicking a waypoint fills `#orrery-panel`, built with `textContent`/`createElement` and never `innerHTML` with data. It shows the symbol, type, traits, market line (`Prices <priceAge> old` with a link to `/markets#market-SYM`, or `Never priced`), probe, and the ships currently at that waypoint as links. Then it unhides the panel. A close button or Escape hides it. The panel's ship list refreshes on `ship-nav`.

- [ ] **Step 3: Styles in `theme.css`.** The SVG fills the content width at `height: 70vh`, on `--bg-dark`. Type classes: PLANET `--cyan`, GAS_GIANT `--orange`, MOON `--muted`, ORBITAL_STATION/FUEL_STATION `--purple`, ASTEROID/ENGINEERED_ASTEROID/ASTEROID_BASE `--yellow`, JUMP_GATE `--pink`, and the rest `--fg`. Role classes: TRADER `--green`, MINER `--yellow`, HAULER `--orange`, PROBE `--cyan`, CONTRACTOR `--purple`, NONE `--muted`. Route lines are dashed in `--muted`. The panel floats at the right of the map.

- [ ] **Step 4: A moon in the fake system.** In `internal/fakest/world.go` add `{"X1-TEST-H8", "MOON", -40, -60, nil}`, which orbits G7, so `just dev` shows a satellite. Run `just test`. If a test counts the fake's waypoints, bump that count and nothing else.

- [ ] **Step 5: Check it in the real app.** Run `just dev` (the fake API needs no token) and open `/map`. Check that:
  - G7 shows H8 on its ring;
  - a ship sent somewhere from its ship page glides along a dashed line and lands at the destination;
  - changing a ship's role recolours its marker without a reload;
  - wheel, drag and Fit work;
  - the waypoint panel lists the right ships and links;
  - there are no console errors.

  Use the `run` skill to drive and screenshot it if a browser is available. Otherwise, list the checks for JP to do by hand.

- [ ] **Step 6: Release notes.**
  - `CHANGELOG.md`: add a `## v1.2.0` section above v1.1.0, headed "The system map.", with bullets for The Orrery (live ships along routes, moons and stations on rings around their planet, the waypoint panel, pan/zoom/Fit, Elsewhere) and the `ship-nav` live event. Its "After v1.2" line reads: "Automation that leaves the starting system, and the galaxy map."
  - `README.md` "Pages": add a **The Orrery** (`/map`) line after The Bazaar, in the same style.

- [ ] **Step 7: Final checks and commit**

Run: `just test && just lint`
Expected: PASS, no findings.

```bash
git add internal/web internal/fakest CHANGELOG.md README.md
git commit -m "Draw The Orrery live and release v1.2.0"
```
