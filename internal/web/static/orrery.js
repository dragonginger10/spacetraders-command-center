// The Orrery: draws the home system map from #orrery-data as SVG.
// Plain ES2020, no globals, no build step.
//
// Reads the JSON embedded by map.html:
//   {system, waypoints: [{symbol, type, x, y, traits, market, pricedAt, probe,
//     anchor, satellite, underConstruction, materials, constructionErr}],
//     ships: [{symbol, role, status, system, waypoint, origin, destination,
//     departure, arrival}]}
// Departure, arrival and pricedAt are Unix milliseconds (0 when zero).
//
// app.js dispatches three DOM events on document: "stcc:ship-nav" (detail is
// one ship), "stcc:waypoint-nav" (detail is {symbol, pricedAt, probe}) and
// "stcc:remove" (detail is {id}).
(() => {
  "use strict";
  const SVG_NS = "http://www.w3.org/2000/svg";
  const svgEl = (tag) => document.createElementNS(SVG_NS, tag);
  const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));

  function init() {
    const src = document.getElementById("orrery-data");
    const svg = document.getElementById("orrery");
    if (!src || !svg) return;
    let data;
    try { data = JSON.parse(src.textContent); } catch { return; }
    if (!data || typeof data !== "object") return;

    const panel = document.getElementById("orrery-panel");
    const elsewhere = document.getElementById("orrery-elsewhere");
    const fitBtn = document.getElementById("orrery-fit");
    const system = typeof data.system === "string" ? data.system : "";
    const waypoints = Array.isArray(data.waypoints) ? data.waypoints : [];
    const wpBySymbol = new Map();
    for (const wp of waypoints) wpBySymbol.set(wp.symbol, wp);

    // Group satellites by anchor, sorted by symbol, so ring positions are stable.
    const satellitesOf = new Map();
    for (const wp of [...waypoints].sort((a, b) => a.symbol.localeCompare(b.symbol))) {
      if (!wp.satellite || !wp.anchor || wp.anchor === wp.symbol) continue;
      if (!satellitesOf.has(wp.anchor)) satellitesOf.set(wp.anchor, []);
      satellitesOf.get(wp.anchor).push(wp);
    }
    const satInfo = new Map(); // symbol -> {anchor, i, n}
    for (const [anchor, list] of satellitesOf) {
      list.forEach((wp, i) => satInfo.set(wp.symbol, { anchor, i, n: list.length }));
    }

    const ships = new Map();
    for (const sh of Array.isArray(data.ships) ? data.ships : []) {
      if (sh && typeof sh.symbol === "string") ships.set(sh.symbol, sh);
    }

    const orbitLayer = svgEl("g");
    orbitLayer.setAttribute("class", "orrery__orbits");
    orbitLayer.setAttribute("aria-hidden", "true");
    const routeLayer = svgEl("g");
    routeLayer.setAttribute("class", "orrery__routes");
    const wpLayer = svgEl("g");
    wpLayer.setAttribute("class", "orrery__waypoints");
    const shipLayer = svgEl("g");
    shipLayer.setAttribute("class", "orrery__ships");
    svg.append(orbitLayer, routeLayer, wpLayer, shipLayer);

    let vb = { x: 0, y: 0, w: 100, h: 100 };
    let fitWidth = 100;
    let fitted = true; // the view is still the one Fit chose
    let boxW = 0; // the drawn width in pixels the view was last sized for
    let selected = null;
    let raf = 0;
    let panned = false;
    let drag = null;

    const rectOf = () => svg.getBoundingClientRect();
    function k() {
      const r = rectOf();
      return vb.w / (r.width || svg.clientWidth || 800);
    }

    // ---- Scale -----------------------------------------------------------
    //
    // Everything is sized in screen pixels, then grows gently as the view zooms
    // in. Satellites spread out much faster, so a crowded orbit opens up.

    const zoomLevel = () => Math.max(0.25, fitWidth / vb.w);
    const markScale = () => clamp(Math.pow(zoomLevel(), 0.3), 1, 1.8);
    const orbitPx = () => clamp(11 * Math.pow(zoomLevel(), 0.85), 11, 120);

    // ---- Waypoints -------------------------------------------------------

    const RADIUS = { PLANET: 7, GAS_GIANT: 9.5, MOON: 4.5, JUMP_GATE: 6.5 };
    const TYPE_NAME = {
      PLANET: "planet", GAS_GIANT: "gas giant", MOON: "moon",
      ORBITAL_STATION: "station", FUEL_STATION: "fuel", ASTEROID: "asteroid",
      ENGINEERED_ASTEROID: "engineered", ASTEROID_BASE: "base", JUMP_GATE: "jump gate",
    };
    const radiusOf = (type) => RADIUS[type] || 5;

    function markerShape(type) {
      const circle = (r) => { const c = svgEl("circle"); c.setAttribute("r", r); return c; };
      switch (type) {
        case "ORBITAL_STATION":
        case "FUEL_STATION": {
          const r = svgEl("rect");
          r.setAttribute("x", "-5"); r.setAttribute("y", "-5");
          r.setAttribute("width", "10"); r.setAttribute("height", "10");
          r.setAttribute("rx", "2");
          return r;
        }
        case "ASTEROID":
        case "ENGINEERED_ASTEROID":
        case "ASTEROID_BASE": {
          const p = svgEl("polygon");
          p.setAttribute("points", "-1,-5.5 4.5,-2.5 5,3 0,5 -5,2 -4,-3.5");
          return p;
        }
        default:
          return circle(radiusOf(type));
      }
    }

    // The star sits at the system's origin; planets and gas giants circle it.
    const star = svgEl("circle");
    star.setAttribute("class", "orrery__star");
    star.setAttribute("r", "6");
    const orbits = new Set();
    for (const wp of waypoints) {
      if (wp.type !== "PLANET" && wp.type !== "GAS_GIANT") continue;
      const r = Math.round(Math.hypot(wp.x, wp.y));
      if (!r || orbits.has(r)) continue;
      orbits.add(r);
      const c = svgEl("circle");
      c.setAttribute("class", "orrery__orbit");
      c.setAttribute("r", String(r));
      orbitLayer.append(c);
    }
    orbitLayer.append(star);
    const localOrbits = new Map(); // anchor symbol -> ring around it
    for (const anchor of satellitesOf.keys()) {
      const c = svgEl("circle");
      c.setAttribute("class", "orrery__orbit orrery__orbit--local");
      orbitLayer.append(c);
      localOrbits.set(anchor, c);
    }

    const wpEls = new Map(); // symbol -> {g, mark, label, name, sub}
    // Anchors are added last, so they stay clickable above their satellites.
    const drawOrder = [...waypoints].sort((a, b) =>
      (satInfo.has(b.symbol) - satInfo.has(a.symbol)) || a.symbol.localeCompare(b.symbol));
    for (const wp of drawOrder) {
      const g = svgEl("g");
      const sat = satInfo.has(wp.symbol);
      g.setAttribute("class", `wp wp-${String(wp.type || "").toLowerCase()}${sat ? " wp--satellite" : ""}`);
      const title = svgEl("title");
      title.textContent = wp.symbol;
      const mark = svgEl("g");
      const ring = svgEl("circle");
      ring.setAttribute("class", "wp__ring");
      ring.setAttribute("r", String(radiusOf(wp.type) + 5));
      const dot = markerShape(wp.type);
      dot.setAttribute("class", "wp__dot");
      mark.append(ring, dot);
      const label = svgEl("text");
      label.setAttribute("class", "wp__label");
      const name = svgEl("tspan");
      const sub = svgEl("tspan");
      sub.setAttribute("class", "wp__sub");
      label.append(name, sub);
      g.append(title, mark, label);
      g.addEventListener("click", () => openPanel(wp.symbol));
      wpLayer.append(g);
      wpEls.set(wp.symbol, { g, mark, label, name, sub });
    }

    function wpPositions(kk) {
      const pos = new Map();
      const orbit = orbitPx() * kk;
      for (const wp of waypoints) {
        const s = satInfo.get(wp.symbol);
        if (s) {
          const anchor = wpBySymbol.get(s.anchor) || wp;
          const angle = -Math.PI / 2 + (2 * Math.PI * s.i) / s.n;
          pos.set(wp.symbol, {
            x: anchor.x + orbit * Math.cos(angle),
            y: anchor.y + orbit * Math.sin(angle),
          });
        } else {
          pos.set(wp.symbol, { x: wp.x, y: wp.y });
        }
      }
      return pos;
    }

    // ---- Labels ----------------------------------------------------------
    //
    // Labels never overlap each other or a marker: each tries a few places
    // around its dot, most important first, and hides if none is free. A hidden
    // label still shows on hover. Boxes are in screen pixels.

    const overlaps = (a, b) => a.x0 < b.x1 && a.x1 > b.x0 && a.y0 < b.y1 && a.y1 > b.y0;
    const box = (x, y, rx, ry = rx) => ({ x0: x - rx, y0: y - ry, x1: x + rx, y1: y + ry });
    let taken = []; // boxes of markers and waypoint labels

    // placeAt returns where a w by h block fits beside the point (x, y), trying
    // each side in turn, or null.
    function placeAt(x, y, gap, w, h, sides, boxes) {
      for (const side of sides) {
        let b, anchor = "middle", dx = 0, top;
        if (side === "below") { b = box(x, y + gap + h / 2, w / 2, h / 2); top = gap; }
        else if (side === "above") { b = box(x, y - gap - h / 2, w / 2, h / 2); top = -gap - h; }
        else {
          const left = side === "left";
          b = box(x + (left ? -1 : 1) * (gap + w / 2), y, w / 2, h / 2);
          anchor = left ? "end" : "start";
          dx = left ? -gap : gap;
          top = -h / 2;
        }
        if (!boxes.some((o) => overlaps(b, o))) return { b, anchor, dx, top };
      }
      return null;
    }

    function rankOf(wp, occupied) {
      if (wp.symbol === selected) return 0;
      if (occupied.has(wp.symbol)) return 1;
      if (wp.type === "PLANET" || wp.type === "GAS_GIANT") return 2;
      if (wp.type === "JUMP_GATE") return 3;
      if (wp.type === "ASTEROID") return satInfo.has(wp.symbol) ? 6 : 7;
      return wp.market ? 4 : 5;
    }

    function placeLabels(pos, kk, drawn) {
      const m = markScale(), z = zoomLevel(), orbit = orbitPx();
      const at = (p) => ({ x: p.x / kk, y: p.y / kk });
      const occupied = new Set();
      for (const sh of ships.values()) if (sh.status !== "IN_TRANSIT") occupied.add(sh.waypoint);
      // While the whole system is in view, satellites fold into their anchor's
      // "+N", unless a ship is there or one is selected.
      const tucked = (wp) => orbit < 18 && satInfo.has(wp.symbol) &&
        !occupied.has(wp.symbol) && wp.symbol !== selected;
      taken = [];
      for (const wp of waypoints) {
        wpEls.get(wp.symbol).g.classList.toggle("wp--tucked", tucked(wp));
        if (tucked(wp)) continue;
        const p = at(pos.get(wp.symbol));
        taken.push(box(p.x, p.y, radiusOf(wp.type) * m));
      }
      for (const e of drawn) {
        if (e.parked) taken.push(box(e.x / kk, e.y / kk, 7 * m));
      }
      const order = [...waypoints].sort((a, b) =>
        (rankOf(a, occupied) - rankOf(b, occupied)) || a.symbol.localeCompare(b.symbol));
      for (const wp of order) {
        const el = wpEls.get(wp.symbol);
        const sat = satInfo.get(wp.symbol);
        const count = (satellitesOf.get(wp.symbol) || []).length;
        const size = (sat ? 11.5 : 13) * Math.min(m, 1.25);
        const closed = orbit < 30; // satellites too tight to name
        const dash = wp.symbol.lastIndexOf("-");
        let text = dash >= 0 ? wp.symbol.slice(dash + 1) : wp.symbol;
        if (count && closed) text += " +" + count;
        const notes = [];
        if (sat ? orbit >= 75 : z >= 2.5) {
          notes.push(TYPE_NAME[wp.type] || String(wp.type || "").toLowerCase());
          if (wp.market) notes.push("market");
          if (Array.isArray(wp.traits) && wp.traits.includes("SHIPYARD")) notes.push("shipyard");
        }
        let note = notes.join(" · ");
        const subSize = size * 0.8;
        // The font is monospace: a character is 0.6 of the font size wide.
        const p = at(pos.get(wp.symbol));
        let sides = ["below", "right", "left", "above"];
        if (sat) {
          // Name a satellite on the side facing away from its anchor.
          const angle = -Math.PI / 2 + (2 * Math.PI * sat.i) / sat.n;
          const c = Math.cos(angle), s = Math.sin(angle);
          const out = Math.abs(c) > 0.5 ? (c > 0 ? "right" : "left") : (s > 0 ? "below" : "above");
          sides = [out, ...sides.filter((v) => v !== out)];
        }
        const gap = radiusOf(wp.type) * m + 3;
        const fit = (extra) => placeAt(p.x, p.y, gap,
          0.6 * Math.max(text.length * size, extra.length * subSize) + 4,
          size * 1.15 + (extra ? subSize * 1.2 : 0), sides, taken);
        let spot = null;
        if (!tucked(wp) && !(sat && closed && wp.symbol !== selected)) {
          spot = fit(note);
          // Where the notes do not fit, the name alone may.
          if (!spot && note) { note = ""; spot = fit(note); }
        }
        el.label.classList.toggle("wp__label--hidden", !spot && wp.symbol !== selected);
        if (spot) taken.push(spot.b);
        else {
          spot = { anchor: "middle", dx: 0, top: gap };
        }
        el.name.textContent = text;
        el.sub.textContent = note;
        el.label.setAttribute("text-anchor", spot.anchor);
        el.label.setAttribute("font-size", String(size));
        el.name.setAttribute("x", String(spot.dx));
        el.name.setAttribute("y", String(spot.top + size * 0.9));
        el.sub.setAttribute("x", String(spot.dx));
        el.sub.setAttribute("y", String(spot.top + size * 0.9 + subSize * 1.2));
        el.sub.setAttribute("font-size", String(subSize));
      }
    }

    // ---- Ships -----------------------------------------------------------

    function isDrawn(sh) {
      if (sh.system !== system) return false;
      if (sh.status === "IN_TRANSIT") {
        return wpBySymbol.has(sh.origin) && wpBySymbol.has(sh.destination);
      }
      return wpBySymbol.has(sh.waypoint);
    }

    const shipEls = new Map(); // symbol -> {a, marker, label}
    const routeEls = new Map();

    function shipEl(symbol) {
      let el = shipEls.get(symbol);
      if (el) return el;
      const a = svgEl("a");
      a.setAttribute("href", "/ships/" + encodeURIComponent(symbol));
      const title = svgEl("title");
      title.textContent = symbol;
      const marker = svgEl("polygon");
      marker.setAttribute("class", "ship__marker");
      marker.setAttribute("points", "0,-8 6,7 0,3.5 -6,7");
      const label = svgEl("text");
      label.setAttribute("class", "ship__label");
      a.append(title, marker, label);
      shipLayer.append(a);
      el = { a, marker, label };
      shipEls.set(symbol, el);
      return el;
    }

    // Offsets, in screen pixels, for n ships parked at a waypoint. They sit beside
    // its dot, never on it, so the dot stays clickable.
    function parkedOffsets(symbol, n) {
      const m = markScale();
      const wp = wpBySymbol.get(symbol);
      const near = radiusOf(wp && wp.type) * m + 9 * m;
      const s = satInfo.get(symbol);
      if (s) {
        // On the side facing away from the anchor, spread over at most 150 degrees.
        const out = -Math.PI / 2 + (2 * Math.PI * s.i) / s.n;
        const arc = (150 * Math.PI) / 180;
        const step = Math.min(arc / Math.max(1, n - 1), (60 * Math.PI) / 180);
        const r = Math.max(near, (13 * m) / step);
        return Array.from({ length: n }, (_, i) => {
          const angle = out + (i - (n - 1) / 2) * step;
          return { x: r * Math.cos(angle), y: r * Math.sin(angle) };
        });
      }
      // From the upper left, clear of satellites: outside a tight orbit, inside a
      // wide one while there is room.
      let r = Math.max(near, (13 * m * n) / (2 * Math.PI));
      const orbit = orbitPx();
      if (satellitesOf.has(symbol) && r > orbit - 12 * m) r = Math.max(r, orbit + 13 * m);
      return Array.from({ length: n }, (_, i) => {
        const angle = -0.75 * Math.PI + (2 * Math.PI * i) / Math.max(n, 4);
        return { x: r * Math.cos(angle), y: r * Math.sin(angle) };
      });
    }

    function shipLayout(now, pos, kk) {
      const entries = [...ships.values()].sort((a, b) => a.symbol.localeCompare(b.symbol));
      const drawn = [];
      const parked = new Map(); // waypoint symbol -> entries
      const park = (wp, e) => {
        if (!parked.has(wp)) parked.set(wp, []);
        parked.get(wp).push(e);
        drawn.push(e);
      };
      for (const sh of entries) {
        if (!isDrawn(sh)) continue;
        if (sh.status === "IN_TRANSIT") {
          const o = pos.get(sh.origin), d = pos.get(sh.destination);
          let f = 1;
          if (sh.arrival > sh.departure) {
            f = clamp((now - sh.departure) / (sh.arrival - sh.departure), 0, 1);
          }
          const e = { sh, x: o.x + (d.x - o.x) * f, y: o.y + (d.y - o.y) * f, moving: true, o, d };
          // Past its arrival it is parked at the destination until its next update.
          if (f >= 1) park(sh.destination, e); else drawn.push(e);
        } else {
          const p = pos.get(sh.waypoint);
          park(sh.waypoint, { sh, x: p.x, y: p.y, moving: false });
        }
      }
      for (const [wp, list] of parked) {
        const off = parkedOffsets(wp, list.length);
        list.forEach((e, i) => { e.x += off[i].x * kk; e.y += off[i].y * kk; e.parked = true; });
      }
      // Ships flying at the same point fan out on a ring of 11 * k, in symbol order.
      const groups = new Map();
      for (const e of drawn) {
        if (e.parked) continue;
        const key = `${e.x.toFixed(3)},${e.y.toFixed(3)}`;
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key).push(e);
      }
      for (const list of groups.values()) {
        if (list.length < 2) continue;
        const r = 11 * kk;
        list.forEach((e, i) => {
          const angle = -Math.PI / 2 + (2 * Math.PI * i) / list.length;
          e.x += r * Math.cos(angle);
          e.y += r * Math.sin(angle);
        });
      }
      return drawn;
    }

    // etaText is the time left to arrival, as short as ageText.
    function etaText(ms) {
      const s = Math.max(0, Math.ceil(ms / 1000));
      if (s < 60) return s + "s";
      if (s < 3600) return Math.ceil(s / 60) + "m";
      return (s / 3600).toFixed(1) + "h";
    }

    function renderShips(now, drawn, kk) {
      const m = markScale();
      const active = new Set();
      const moving = new Set();
      const boxes = taken.slice();
      const size = 11.5 * Math.min(m, 1.25);
      for (const e of drawn) {
        const { sh } = e;
        active.add(sh.symbol);
        const el = shipEl(sh.symbol);
        const role = String(sh.role || "NONE").toLowerCase();
        const flying = e.moving && !e.parked;
        const cls = "ship role-" + role + (flying ? " ship--moving" : "");
        if (el.a.getAttribute("class") !== cls) el.a.setAttribute("class", cls);
        let angle = 0;
        if (e.moving) {
          const dx = e.d.x - e.o.x, dy = e.d.y - e.o.y;
          if (dx !== 0 || dy !== 0) angle = Math.atan2(dy, dx) * 180 / Math.PI + 90;
        }
        el.a.setAttribute("transform", `translate(${e.x} ${e.y}) scale(${kk})`);
        el.marker.setAttribute("transform", `rotate(${angle}) scale(${m})`);

        const dash = sh.symbol.lastIndexOf("-");
        let text = dash >= 0 ? sh.symbol.slice(dash + 1) : sh.symbol;
        if (flying) text += " · " + etaText(sh.arrival - now);
        const x = e.x / kk, y = e.y / kk;
        let spot = placeAt(x, y, 8 * m, 0.6 * size * text.length + 4, size * 1.15,
          ["right", "left", "above", "below"], boxes);
        if (spot) boxes.push(spot.b);
        // A ship in flight is always named; a parked one only where it fits.
        const show = !!spot || flying;
        if (!spot) spot = { anchor: "start", dx: 8 * m, top: -size * 0.6 };
        if (el.label.textContent !== text) el.label.textContent = text;
        el.label.classList.toggle("ship__label--hidden", !show);
        el.label.setAttribute("font-size", String(size));
        el.label.setAttribute("text-anchor", spot.anchor);
        el.label.setAttribute("x", String(spot.dx));
        el.label.setAttribute("y", String(spot.top + size * 0.9));

        if (e.moving) {
          moving.add(sh.symbol);
          let line = routeEls.get(sh.symbol);
          if (!line) {
            line = svgEl("line");
            line.setAttribute("aria-hidden", "true");
            routeLayer.append(line);
            routeEls.set(sh.symbol, line);
          }
          line.setAttribute("class", "ship-route role-" + role);
          line.setAttribute("x1", e.o.x);
          line.setAttribute("y1", e.o.y);
          line.setAttribute("x2", e.d.x);
          line.setAttribute("y2", e.d.y);
        }
      }
      for (const [sym, el] of shipEls) {
        if (!active.has(sym)) { el.a.remove(); shipEls.delete(sym); }
      }
      for (const [sym, line] of routeEls) {
        if (!moving.has(sym)) { line.remove(); routeEls.delete(sym); }
      }
    }

    function renderElsewhere() {
      if (!elsewhere) return;
      const away = [...ships.values()]
        .filter((sh) => !isDrawn(sh))
        .sort((a, b) => a.symbol.localeCompare(b.symbol));
      elsewhere.textContent = "";
      for (const sh of away) {
        const li = document.createElement("li");
        const a = document.createElement("a");
        a.href = "/ships/" + encodeURIComponent(sh.symbol);
        a.textContent = sh.symbol;
        const at = sh.waypoint || sh.destination || sh.origin || "";
        li.append(a, document.createTextNode(" at " + at));
        elsewhere.append(li);
      }
      elsewhere.hidden = away.length === 0;
    }

    function drawShips(now) {
      const kk = k();
      renderShips(now, shipLayout(now, wpPositions(kk), kk), kk);
    }

    function layout() {
      const kk = k();
      const m = markScale();
      const orbit = orbitPx();
      const pos = wpPositions(kk);
      const now = Date.now();
      const drawn = shipLayout(now, pos, kk);
      star.setAttribute("r", String(6 * m * kk));
      for (const [anchor, c] of localOrbits) {
        const a = wpBySymbol.get(anchor);
        if (!a) continue;
        c.setAttribute("cx", a.x);
        c.setAttribute("cy", a.y);
        c.setAttribute("r", String(orbit * kk));
        c.style.display = orbit < 18 ? "none" : "";
      }
      for (const [sym, el] of wpEls) {
        const p = pos.get(sym);
        el.g.setAttribute("transform", `translate(${p.x} ${p.y}) scale(${kk})`);
        el.g.classList.toggle("wp--selected", sym === selected);
        el.mark.setAttribute("transform", `scale(${m})`);
      }
      placeLabels(pos, kk, drawn);
      renderShips(now, drawn, kk);
    }

    // ---- Animation -------------------------------------------------------

    function hasMoving(now) {
      for (const sh of ships.values()) {
        if (sh.status === "IN_TRANSIT" && isDrawn(sh) && sh.arrival > now) return true;
      }
      return false;
    }

    function schedule() {
      if (raf || document.visibilityState !== "visible") return;
      if (!hasMoving(Date.now())) return;
      raf = requestAnimationFrame(frame);
    }

    function frame() {
      raf = 0;
      if (document.visibilityState !== "visible") return;
      const now = Date.now();
      drawShips(now);
      if (hasMoving(now)) raf = requestAnimationFrame(frame);
    }

    // ---- Panel -----------------------------------------------------------

    function hidePanel() {
      const had = selected;
      selected = null;
      if (panel) { panel.hidden = true; panel.textContent = ""; }
      if (had) layout();
    }

    // ageText is a short age as on The Bazaar: seconds, then minutes, then hours.
    function ageText(ms) {
      const s = Math.max(0, Math.floor((Date.now() - ms) / 1000));
      if (s < 60) return s + "s";
      if (s < 3600) return Math.floor(s / 60) + "m";
      return Math.floor(s / 3600) + "h";
    }

    // tickAge keeps the open panel's price age counting.
    function tickAge() {
      const wp = selected && wpBySymbol.get(selected);
      const a = panel && panel.querySelector(".orrery-panel__market a");
      if (!wp || !a) return;
      const text = "Prices " + ageText(wp.pricedAt) + " old";
      if (a.textContent !== text) a.textContent = text;
    }

    function openPanel(symbol) {
      const wp = wpBySymbol.get(symbol);
      if (!wp || !panel) return;
      const changed = selected !== symbol;
      selected = symbol;
      if (changed) layout();
      panel.textContent = "";

      const close = document.createElement("button");
      close.type = "button";
      close.className = "orrery-panel__close";
      close.setAttribute("aria-label", "Close");
      close.textContent = "×";
      close.addEventListener("click", hidePanel);
      panel.append(close);

      const title = document.createElement("h2");
      title.textContent = wp.symbol;
      panel.append(title);

      const type = document.createElement("p");
      type.className = "orrery-panel__type";
      type.textContent = wp.type;
      panel.append(type);

      if (Array.isArray(wp.traits) && wp.traits.length) {
        const traits = document.createElement("p");
        traits.className = "orrery-panel__traits";
        traits.textContent = wp.traits.join(", ");
        panel.append(traits);
      }

      if (wp.underConstruction) {
        const construction = document.createElement("p");
        construction.className = "orrery-panel__construction";
        construction.textContent = "Under construction";
        panel.append(construction);
        if (wp.constructionErr) {
          const err = document.createElement("p");
          err.className = "error";
          err.textContent = wp.constructionErr;
          panel.append(err);
        } else if (Array.isArray(wp.materials) && wp.materials.length) {
          const list = document.createElement("ul");
          list.className = "orrery-panel__materials";
          for (const m of wp.materials) {
            const li = document.createElement("li");
            const name = document.createElement("span");
            name.className = "orrery-panel__material";
            name.textContent = m.symbol;
            const count = document.createElement("span");
            count.className = "orrery-panel__count";
            count.textContent = m.fulfilled + " / " + m.required;
            li.append(name, count);
            list.append(li);
          }
          panel.append(list);
        }
      }

      if (wp.market) {
        const market = document.createElement("p");
        market.className = "orrery-panel__market";
        if (wp.pricedAt) {
          const a = document.createElement("a");
          a.href = "/markets#market-" + encodeURIComponent(wp.symbol);
          a.textContent = "Prices " + ageText(wp.pricedAt) + " old";
          market.append(a);
        } else {
          market.textContent = "Never priced";
        }
        panel.append(market);
      }

      if (wp.probe) {
        const probe = document.createElement("p");
        probe.className = "orrery-panel__probe";
        probe.textContent = "Probe: " + wp.probe;
        panel.append(probe);
      }

      const heading = document.createElement("h3");
      heading.textContent = "Ships here";
      panel.append(heading);
      const here = [...ships.values()]
        .filter((sh) => sh.status !== "IN_TRANSIT" && sh.waypoint === wp.symbol)
        .sort((a, b) => a.symbol.localeCompare(b.symbol));
      if (!here.length) {
        const none = document.createElement("p");
        none.className = "note";
        none.textContent = "No ships here.";
        panel.append(none);
      } else {
        const ul = document.createElement("ul");
        ul.className = "orrery-panel__ships";
        for (const sh of here) {
          const li = document.createElement("li");
          const a = document.createElement("a");
          a.href = "/ships/" + encodeURIComponent(sh.symbol);
          a.textContent = sh.symbol;
          li.append(a);
          ul.append(li);
        }
        panel.append(ul);
      }
      panel.hidden = false;
    }

    // ---- Pan, zoom and Fit -----------------------------------------------

    function applyView() {
      svg.setAttribute("viewBox", `${vb.x} ${vb.y} ${vb.w} ${vb.h}`);
      layout();
    }

    function fit() {
      if (!waypoints.length) return;
      let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
      for (const wp of waypoints) {
        minX = Math.min(minX, wp.x); maxX = Math.max(maxX, wp.x);
        minY = Math.min(minY, wp.y); maxY = Math.max(maxY, wp.y);
      }
      const spanX = Math.max(1, maxX - minX), spanY = Math.max(1, maxY - minY);
      const margin = Math.max(20, 0.1 * Math.max(spanX, spanY));
      let w = spanX + 2 * margin, h = spanY + 2 * margin;
      const r = rectOf();
      const aspect = r.width > 0 && r.height > 0 ? r.height / r.width : h / w;
      if (w / h < 1 / aspect) w = h / aspect; else h = w * aspect;
      const cx = (minX + maxX) / 2, cy = (minY + maxY) / 2;
      vb = { x: cx - w / 2, y: cy - h / 2, w, h };
      fitWidth = w;
      fitted = true;
      boxW = r.width;
      applyView();
    }

    // The map's box changed size. An untouched view refits; one the user panned or
    // zoomed keeps its centre and scale.
    function onResize() {
      const r = rectOf();
      if (!r.width || !r.height) return;
      if (fitted || !boxW) { fit(); return; }
      const w = vb.w * (r.width / boxW), h = w * (r.height / r.width);
      vb = { x: vb.x + (vb.w - w) / 2, y: vb.y + (vb.h - h) / 2, w, h };
      fitWidth *= r.width / boxW;
      boxW = r.width;
      drag = null;
      svg.classList.remove("dragging");
      applyView();
    }

    svg.addEventListener("wheel", (e) => {
      e.preventDefault();
      const r = rectOf();
      if (!r.width || !r.height) return;
      const step = -Math.sign(e.deltaY);
      if (!step) return;
      const factor = Math.pow(1.15, step);
      const maxW = Math.max(10, fitWidth * 4);
      const newW = clamp(vb.w / factor, 10, maxW);
      const ratio = newW / vb.w;
      const newH = vb.h * ratio;
      const wx = vb.x + ((e.clientX - r.left) / r.width) * vb.w;
      const wy = vb.y + ((e.clientY - r.top) / r.height) * vb.h;
      const fx = (wx - vb.x) / vb.w, fy = (wy - vb.y) / vb.h;
      vb = { x: wx - fx * newW, y: wy - fy * newH, w: newW, h: newH };
      fitted = false;
      applyView();
    }, { passive: false });

    svg.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      panned = false;
      drag = {
        id: e.pointerId, x: e.clientX, y: e.clientY,
        x0: vb.x, y0: vb.y, moved: false,
      };
    });
    // Dragging from a ship link pans; it must not start a link drag.
    svg.addEventListener("dragstart", (e) => e.preventDefault());

    svg.addEventListener("pointermove", (e) => {
      if (!drag || drag.id !== e.pointerId) return;
      if (!(e.buttons & 1)) { endDrag(e); return; } // released outside the map
      const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
      if (!drag.moved && Math.hypot(dx, dy) < 3) return;
      if (!drag.moved) {
        // Capture only once it is a drag: a captured press sends its click to the
        // svg, so waypoints and ship links would never get theirs.
        try { svg.setPointerCapture(e.pointerId); } catch { /* not supported */ }
        drag.moved = true;
      }
      panned = true;
      fitted = false;
      svg.classList.add("dragging");
      const r = rectOf();
      if (!r.width || !r.height) return;
      vb.x = drag.x0 - (dx * vb.w) / r.width;
      vb.y = drag.y0 - (dy * vb.h) / r.height;
      svg.setAttribute("viewBox", `${vb.x} ${vb.y} ${vb.w} ${vb.h}`);
    });

    function endDrag(e) {
      if (!drag || drag.id !== e.pointerId) return;
      try { svg.releasePointerCapture(e.pointerId); } catch { /* not supported */ }
      drag = null;
      svg.classList.remove("dragging");
    }
    svg.addEventListener("pointerup", endDrag);
    svg.addEventListener("pointercancel", endDrag);

    // A drag that started on a waypoint or ship link must not open or follow it.
    svg.addEventListener("click", (e) => {
      if (!panned) return;
      panned = false;
      e.preventDefault();
      e.stopPropagation();
    }, true);

    if (fitBtn) fitBtn.addEventListener("click", fit);

    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape") hidePanel();
    });

    // ---- Live updates ----------------------------------------------------

    function refreshPanel() {
      if (selected && panel && !panel.hidden) openPanel(selected);
    }

    document.addEventListener("stcc:ship-nav", (ev) => {
      const d = ev.detail;
      if (!d || typeof d !== "object" || typeof d.symbol !== "string") return;
      ships.set(d.symbol, d);
      renderElsewhere();
      layout();
      schedule();
      refreshPanel();
    });

    document.addEventListener("stcc:waypoint-nav", (ev) => {
      const d = ev.detail;
      const wp = d && wpBySymbol.get(d.symbol);
      if (!wp) return;
      wp.pricedAt = d.pricedAt;
      wp.probe = d.probe;
      if (selected === wp.symbol) refreshPanel();
    });

    document.addEventListener("stcc:remove", (ev) => {
      const id = ev.detail && typeof ev.detail.id === "string" ? ev.detail.id : "";
      if (!id.startsWith("ship-")) return;
      const sym = id.slice(5);
      ships.delete(sym);
      const el = shipEls.get(sym);
      if (el) { el.a.remove(); shipEls.delete(sym); }
      const line = routeEls.get(sym);
      if (line) { line.remove(); routeEls.delete(sym); }
      renderElsewhere();
      layout();
      schedule();
      refreshPanel();
    });

    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") {
        drawShips(Date.now());
        schedule();
      }
    });

    new ResizeObserver(onResize).observe(svg);
    setInterval(tickAge, 1000);

    renderElsewhere();
    fit();
    schedule();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
