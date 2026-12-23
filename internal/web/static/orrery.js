// The Orrery: draws the home system map from #orrery-data as SVG.
// Plain ES2020, no globals, no build step.
//
// Reads the JSON embedded by map.html:
//   {system, waypoints: [{symbol, type, x, y, traits, market, priceAge, probe,
//     anchor, satellite}], ships: [{symbol, role, status, system, waypoint,
//     origin, destination, departure, arrival}]}
// Departure and arrival are Unix milliseconds (0 when zero).
//
// The server and app.js open #orrery-data and dispatch two DOM events on
// document: "stcc:ship-nav" (detail is one orreryShip) and "stcc:remove"
// (detail is {id}).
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

    const routeLayer = svgEl("g");
    routeLayer.setAttribute("class", "orrery__routes");
    const wpLayer = svgEl("g");
    wpLayer.setAttribute("class", "orrery__waypoints");
    const shipLayer = svgEl("g");
    shipLayer.setAttribute("class", "orrery__ships");
    svg.append(routeLayer, wpLayer, shipLayer);

    let vb = { x: 0, y: 0, w: 100, h: 100 };
    let fitWidth = 100;
    let selected = null;
    let raf = 0;
    let panned = false;
    let drag = null;

    const rectOf = () => svg.getBoundingClientRect();
    function k() {
      const r = rectOf();
      return vb.w / (r.width || svg.clientWidth || 800);
    }

    // ---- Waypoints -------------------------------------------------------

    function markerShape(type) {
      switch (type) {
        case "PLANET": {
          const c = svgEl("circle"); c.setAttribute("r", "5"); return c;
        }
        case "GAS_GIANT": {
          const c = svgEl("circle"); c.setAttribute("r", "7"); return c;
        }
        case "MOON": {
          const c = svgEl("circle"); c.setAttribute("r", "3.5"); return c;
        }
        case "ORBITAL_STATION":
        case "FUEL_STATION": {
          const r = svgEl("rect");
          r.setAttribute("x", "-4"); r.setAttribute("y", "-4");
          r.setAttribute("width", "8"); r.setAttribute("height", "8");
          return r;
        }
        case "ASTEROID":
        case "ENGINEERED_ASTEROID":
        case "ASTEROID_BASE": {
          const p = svgEl("polygon");
          p.setAttribute("points", "0,-4.5 4.5,0 0,4.5 -4.5,0");
          return p;
        }
        case "JUMP_GATE": {
          const c = svgEl("circle"); c.setAttribute("r", "4.5"); return c;
        }
        default: {
          const c = svgEl("circle"); c.setAttribute("r", "4"); return c;
        }
      }
    }

    const wpEls = new Map();
    for (const wp of [...waypoints].sort((a, b) => a.symbol.localeCompare(b.symbol))) {
      const g = svgEl("g");
      const sat = satInfo.has(wp.symbol);
      g.setAttribute("class", `wp wp-${String(wp.type || "").toLowerCase()}${sat ? " wp--satellite" : ""}`);
      const title = svgEl("title");
      title.textContent = wp.symbol;
      const dot = markerShape(wp.type);
      dot.setAttribute("class", "wp__dot");
      const label = svgEl("text");
      label.setAttribute("class", "wp__label");
      const dash = wp.symbol.lastIndexOf("-");
      label.textContent = dash >= 0 ? wp.symbol.slice(dash + 1) : wp.symbol;
      if (sat) {
        label.setAttribute("x", "6");
        label.setAttribute("y", "3");
        label.setAttribute("text-anchor", "start");
      } else {
        label.setAttribute("x", "0");
        label.setAttribute("y", "14");
        label.setAttribute("text-anchor", "middle");
      }
      g.append(title, dot, label);
      g.addEventListener("click", () => openPanel(wp.symbol));
      wpLayer.append(g);
      wpEls.set(wp.symbol, g);
    }

    function wpPositions(kk) {
      const pos = new Map();
      for (const wp of waypoints) {
        const s = satInfo.get(wp.symbol);
        if (s) {
          const anchor = wpBySymbol.get(s.anchor) || wp;
          const angle = -Math.PI / 2 + (2 * Math.PI * s.i) / s.n;
          pos.set(wp.symbol, {
            x: anchor.x + 14 * kk * Math.cos(angle),
            y: anchor.y + 14 * kk * Math.sin(angle),
          });
        } else {
          pos.set(wp.symbol, { x: wp.x, y: wp.y });
        }
      }
      return pos;
    }

    // ---- Ships -----------------------------------------------------------

    function isDrawn(sh) {
      if (sh.system !== system) return false;
      if (sh.status === "IN_TRANSIT") {
        return wpBySymbol.has(sh.origin) && wpBySymbol.has(sh.destination);
      }
      return wpBySymbol.has(sh.waypoint);
    }

    const shipEls = new Map();
    const routeEls = new Map();

    function shipEl(symbol) {
      let a = shipEls.get(symbol);
      if (a) return a;
      a = svgEl("a");
      a.setAttribute("href", "/ships/" + encodeURIComponent(symbol));
      const title = svgEl("title");
      title.textContent = symbol;
      const marker = svgEl("polygon");
      marker.setAttribute("class", "ship__marker");
      marker.setAttribute("points", "0,-6 4.5,5 -4.5,5");
      a.append(title, marker);
      shipLayer.append(a);
      shipEls.set(symbol, a);
      return a;
    }

    function shipLayout(now, pos, kk) {
      const entries = [...ships.values()].sort((a, b) => a.symbol.localeCompare(b.symbol));
      const drawn = [];
      for (const sh of entries) {
        if (!isDrawn(sh)) continue;
        if (sh.status === "IN_TRANSIT") {
          const o = pos.get(sh.origin), d = pos.get(sh.destination);
          let f = 1;
          if (sh.arrival > sh.departure) {
            f = clamp((now - sh.departure) / (sh.arrival - sh.departure), 0, 1);
          }
          drawn.push({ sh, x: o.x + (d.x - o.x) * f, y: o.y + (d.y - o.y) * f, moving: true, o, d });
        } else {
          const p = pos.get(sh.waypoint);
          drawn.push({ sh, x: p.x, y: p.y, moving: false });
        }
      }
      // Ships sharing a point fan out on a ring of 8 * k, in symbol order.
      const groups = new Map();
      for (const e of drawn) {
        const key = `${e.x.toFixed(3)},${e.y.toFixed(3)}`;
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key).push(e);
      }
      for (const list of groups.values()) {
        if (list.length < 2) continue;
        const r = 8 * kk;
        list.forEach((e, i) => {
          const angle = -Math.PI / 2 + (2 * Math.PI * i) / list.length;
          e.x += r * Math.cos(angle);
          e.y += r * Math.sin(angle);
        });
      }
      return drawn;
    }

    function renderShips(now, pos, kk) {
      const drawn = shipLayout(now, pos, kk);
      const active = new Set();
      const moving = new Set();
      for (const e of drawn) {
        const { sh } = e;
        active.add(sh.symbol);
        const a = shipEl(sh.symbol);
        const role = String(sh.role || "NONE").toLowerCase();
        const cls = "ship role-" + role;
        if (a.getAttribute("class") !== cls) a.setAttribute("class", cls);
        let angle = 0;
        if (e.moving) {
          const dx = e.d.x - e.o.x, dy = e.d.y - e.o.y;
          if (dx !== 0 || dy !== 0) angle = Math.atan2(dy, dx) * 180 / Math.PI + 90;
        }
        a.setAttribute("transform", `translate(${e.x} ${e.y}) scale(${kk}) rotate(${angle})`);
        if (e.moving) {
          moving.add(sh.symbol);
          let line = routeEls.get(sh.symbol);
          if (!line) {
            line = svgEl("line");
            line.setAttribute("class", "ship-route");
            line.setAttribute("aria-hidden", "true");
            routeLayer.append(line);
            routeEls.set(sh.symbol, line);
          }
          line.setAttribute("x1", e.o.x);
          line.setAttribute("y1", e.o.y);
          line.setAttribute("x2", e.d.x);
          line.setAttribute("y2", e.d.y);
          line.setAttribute("stroke-width", String(kk));
          line.setAttribute("stroke-dasharray", `${4 * kk} ${4 * kk}`);
        }
      }
      for (const [sym, a] of shipEls) {
        if (!active.has(sym)) { a.remove(); shipEls.delete(sym); }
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
      renderShips(now, wpPositions(kk), kk);
    }

    function layout() {
      const kk = k();
      const pos = wpPositions(kk);
      for (const [sym, g] of wpEls) {
        const p = pos.get(sym);
        g.setAttribute("transform", `translate(${p.x} ${p.y}) scale(${kk})`);
      }
      renderShips(Date.now(), pos, kk);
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
      selected = null;
      if (panel) { panel.hidden = true; panel.textContent = ""; }
    }

    function openPanel(symbol) {
      const wp = wpBySymbol.get(symbol);
      if (!wp || !panel) return;
      selected = symbol;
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

      if (wp.market) {
        const market = document.createElement("p");
        market.className = "orrery-panel__market";
        if (wp.priceAge) {
          const a = document.createElement("a");
          a.href = "/markets#market-" + encodeURIComponent(wp.symbol);
          a.textContent = "Prices " + wp.priceAge + " old";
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
      applyView();
    }, { passive: false });

    svg.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      panned = false;
      drag = {
        id: e.pointerId, x: e.clientX, y: e.clientY,
        x0: vb.x, y0: vb.y, moved: false,
      };
      try { svg.setPointerCapture(e.pointerId); } catch { /* not supported */ }
    });

    svg.addEventListener("pointermove", (e) => {
      if (!drag || drag.id !== e.pointerId) return;
      const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
      if (!drag.moved && Math.hypot(dx, dy) < 3) return;
      drag.moved = true;
      panned = true;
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
      drawShips(Date.now());
      schedule();
      refreshPanel();
    });

    document.addEventListener("stcc:remove", (ev) => {
      const id = ev.detail && typeof ev.detail.id === "string" ? ev.detail.id : "";
      if (!id.startsWith("ship-")) return;
      const sym = id.slice(5);
      ships.delete(sym);
      const a = shipEls.get(sym);
      if (a) { a.remove(); shipEls.delete(sym); }
      const line = routeEls.get(sym);
      if (line) { line.remove(); routeEls.delete(sym); }
      renderElsewhere();
      drawShips(Date.now());
      schedule();
      refreshPanel();
    });

    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") {
        drawShips(Date.now());
        schedule();
      }
    });

    window.addEventListener("resize", () => {
      layout();
      schedule();
    });

    renderElsewhere();
    fit();
    schedule();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
