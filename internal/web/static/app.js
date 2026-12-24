// Command Center client. Plain ES2020, no build step.
//
// Markup contract (server templates produce this; app.js only reads it):
//
//   <body data-nav="sanctum">            SSE opens only when data-nav is non-empty.
//   <span data-countdown="RFC3339">      text: "2d 4h 03m", "4h 03m", "4m 12s", "12s", "now"
//   <div class="bar bar--travel" style="--pct:0"
//        data-progress-start="RFC3339" data-progress-end="RFC3339">
//     <span class="bar__label"></span></div>      --pct from elapsed, label = time left
//   <div class="bar bar--cooldown" style="--pct:0"
//        data-cooldown-end="RFC3339" data-cooldown-total="<seconds>">
//     <span class="bar__label"></span></div>      same, for cooldowns
//   <p class="stat" data-credits="<int>">175,000</p>   Treasury counter
//   <p class="stat stat--rate" id="credits-per-hour">+60,000 / hr</p>
//   <div class="chart">
//     <div class="chart__ranges" role="group" aria-label="Chart range">
//       <button type="button" data-range="3600">1h</button>
//       <button type="button" data-range="86400" aria-pressed="true">24h</button>
//       <button type="button" data-range="all">All</button>
//     </div>
//     <div class="chart__plot" id="credit-chart"></div>
//   </div>
//   <script type="application/json" id="credit-series">[[unix, credits], ...]</script>
//   <script type="application/json" id="orrery-data">{system, waypoints, ships}</script>
//                                        The Orrery's data, read by orrery.js, not app.js.
//   <time class="chron__time" datetime="RFC3339">  text is rewritten to HH:MM:SS in browser
//                                        local time (server text is UTC, the no-JS fallback).
//   <ol id="chronicle-live">…</ol>       live log target; add data-filtered to pause it.
//                                        A direct child with class "empty" is removed
//                                        when the first live row arrives.
//   <div data-swap-list="ship|contract|market">  list container for cards and
//                                        rows. A swap whose id is not in the page (a new ship,
//                                        pact or market row, ids "ship-…", "contract-…"
//                                        or "mg-…") is appended here, and a direct
//                                        child with class "empty" is removed.
//
// The range button with aria-pressed="true" is the initial range (else All).
// window.stcc.chart(el, points) draws into el (finding range buttons in the
// closest .chart) and returns {append(t, credits), setRange(r)}.
//   <div id="pause-banner">              empty while running, a banner while paused. With "status-strip"
//                                        it is swapped in place on a pause event; an id
//                                        that is not in the page is dropped (only "ship-"
//                                        and "contract-" ids are appended).
//   <div id="cargo-SYMBOL">              a ship's hold; swapped with its card, never appended
//                                        (only "ship-" and "contract-" ids are).
//   <article id="ship-SYMBOL" data-nav-status="DOCKED" data-waypoint="X1-A-B">
//                                        a ship card. On the ship's own page (it has
//                                        "helm-SYMBOL"), a swap that changes either
//                                        attribute GETs /ships/SYMBOL/panels once; its
//                                        hx-swap-oob sections replace the panels.
//   <section id="helm-SYMBOL"> and "hold-", "deep-", "sight-", "shipwright-",
//                                        "pacts-" ids: ship page panels, replaced only
//                                        by htmx out-of-band swaps (action answers and
//                                        the panels refresh); SSE swaps only the Hold's
//                                        inner "cargo-SYMBOL".
//   <button data-ready-at="RFC3339" disabled>
//                                        a control a cooldown gates (also a select). Each
//                                        tick, once the time has passed, "disabled" and
//                                        data-ready-at are removed. No request is made.
//
// SSE events (GET /events): swap {id, html}, credits {credits, perHour, t},
// log {html, kind, ship}, ship-nav {symbol, role, status, system, waypoint,
// origin, destination, departure, arrival}, waypoint-nav {symbol, pricedAt,
// probe}, remove {id}, reset {}. reset
// reloads the page (a server reset made every page stale). remove deletes the
// element and, for a ship ("ship-X"), its hold "cargo-X"; a list left with no
// cards shows its empty state again. ship-nav is re-dispatched on document as
// the DOM event "stcc:ship-nav" (detail is the payload), waypoint-nav as
// "stcc:waypoint-nav" and remove as "stcc:remove" (detail is {id}), for
// static/orrery.js. On open after an error
// the page reloads, at most once a minute (sessionStorage guard); a CLOSED
// stream retries with backoff.
(() => {
  "use strict";
  const reduced = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  const num = (n) => Math.abs(Math.round(n)).toLocaleString("en-US");
  const commas = (n) => (n < 0 ? "-" : "") + num(n);

  function duration(sec) {
    if (!(sec > 0)) return "now";
    sec = Math.ceil(sec);
    const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600);
    const m = Math.floor(sec % 3600 / 60), s = sec % 60;
    const pad = (v) => String(v).padStart(2, "0");
    if (d > 0) return `${d}d ${h}h ${pad(m)}m`;
    if (h > 0) return `${h}h ${pad(m)}m`;
    if (m > 0) return `${m}m ${pad(s)}s`;
    return `${s}s`;
  }

  const ms = (v) => { const t = Date.parse(v); return Number.isNaN(t) ? null : t; };

  function setBar(el, pct, left) {
    el.style.setProperty("--pct", Math.max(0, Math.min(100, pct)).toFixed(2));
    const label = el.querySelector(".bar__label");
    if (label) label.textContent = duration(left);
  }

  // Queries the DOM each tick, so swapped-in elements are picked up.
  function tick() {
    const now = Date.now();
    document.querySelectorAll("[data-countdown]").forEach((el) => {
      const end = ms(el.dataset.countdown);
      if (end !== null) el.textContent = duration((end - now) / 1000);
    });
    document.querySelectorAll("[data-progress-end]").forEach((el) => {
      const start = ms(el.dataset.progressStart), end = ms(el.dataset.progressEnd);
      if (end === null) return;
      const span = start === null ? 0 : end - start;
      setBar(el, span > 0 ? (now - start) / span * 100 : 100, (end - now) / 1000);
    });
    document.querySelectorAll("[data-cooldown-end]").forEach((el) => {
      const end = ms(el.dataset.cooldownEnd), total = Number(el.dataset.cooldownTotal);
      if (end === null) return;
      const left = Math.max(0, (end - now) / 1000);
      setBar(el, total > 0 ? (total - left) / total * 100 : 100, left);
    });
    document.querySelectorAll("[data-ready-at]").forEach((el) => {
      const at = ms(el.dataset.readyAt);
      if (at === null || at > now) return;
      el.disabled = false;
      el.removeAttribute("data-ready-at");
    });
  }

  // Chronicle times are rendered in UTC by the server; show browser local time.
  function localTimes(root) {
    const pad = (v) => String(v).padStart(2, "0");
    root.querySelectorAll("time.chron__time[datetime]").forEach((el) => {
      const t = ms(el.getAttribute("datetime"));
      if (t === null) return;
      const d = new Date(t);
      el.textContent = pad(d.getHours()) + ":" + pad(d.getMinutes()) + ":" + pad(d.getSeconds());
    });
  }

  // Odometer: each digit is a 0-9 strip that slides to the new digit.
  function roll(el, from, to) {
    const text = commas(to);
    el.setAttribute("aria-label", text);
    if (reduced() || from === null) { el.textContent = text; return; }
    const old = commas(from), shift = old.length - text.length; // align from the right
    el.textContent = "";
    const strips = [];
    [...text].forEach((ch, i) => {
      if (ch < "0" || ch > "9") { el.append(ch); return; }
      const box = document.createElement("span"), strip = document.createElement("span");
      box.className = "odo";
      box.setAttribute("aria-hidden", "true");
      for (let d = 0; d <= 9; d++) {
        const c = document.createElement("span");
        c.textContent = String(d);
        strip.append(c);
      }
      const o = old[i + shift], prev = /[0-9]/.test(o || "") ? Number(o) : 0;
      strip.style.transform = `translateY(${-1.1 * prev}em)`;
      box.append(strip);
      el.append(box);
      strips.push([strip, Number(ch)]);
    });
    void el.offsetWidth; // commit start positions before sliding
    strips.forEach(([strip, d]) => { strip.style.transform = `translateY(${-1.1 * d}em)`; });
    clearTimeout(el._odo);
    el._odo = setTimeout(() => { el.textContent = text; }, 450);
  }

  function pulse(el, cls) {
    el.classList.remove("flash-up", "flash-down", "glitch");
    if (reduced()) return;
    void el.offsetWidth; // restart the animation
    el.classList.add(...cls);
    clearTimeout(el._pulse);
    el._pulse = setTimeout(() => el.classList.remove(...cls), 450);
  }

  let mainChart = null;

  function chart(el, points) {
    const css = getComputedStyle(document.documentElement);
    const color = (v) => css.getPropertyValue(v).trim();
    const data = [points.map((p) => p[0]), points.map((p) => p[1])];
    const box = el.closest(".chart") || el.parentElement;
    const buttons = box ? [...box.querySelectorAll("[data-range]")] : [];
    const pressed = buttons.find((b) => b.getAttribute("aria-pressed") === "true");
    let range = pressed ? pressed.dataset.range : "all";
    const font = `12px ${color("--mono")}`;
    const axis = { stroke: color("--muted"), font, grid: { stroke: "rgba(164,140,242,0.14)", width: 1 },
      ticks: { stroke: "rgba(164,140,242,0.25)", width: 1 } };
    const u = new window.uPlot({
      width: el.clientWidth || 600, height: 220, legend: { show: false },
      cursor: { drag: { x: false, y: false }, points: { size: 7, fill: color("--green") } },
      scales: { x: { time: true, range: (_, min, max) => {
        if (min == null || max == null) { const n = Date.now() / 1000; return [n - 3600, n]; }
        if (range !== "all") return [max - Number(range), max];
        return min === max ? [min - 3600, max] : [min, max];
      } } },
      axes: [axis, { ...axis, size: 86, values: (_, vals) => vals.map((v) => (v == null ? "" : commas(v))) }],
      series: [{}, { stroke: color("--green"), width: 2, fill: "rgba(55,244,153,0.12)", points: { show: false } }],
    }, data, el);
    const setRange = (r) => {
      range = String(r);
      buttons.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.range === range)));
      u.setData(data);
    };
    buttons.forEach((b) => b.addEventListener("click", () => setRange(b.dataset.range)));
    setRange(range);
    if (window.ResizeObserver) new ResizeObserver(() => u.setSize({ width: el.clientWidth, height: 220 })).observe(el);
    return {
      append(t, credits) { data[0].push(t); data[1].push(credits); u.setData(data); },
      setRange,
    };
  }

  // prices draws one good's buy and sell history: [[unix, buy, sell], …].
  function prices(el, points) {
    const css = getComputedStyle(document.documentElement);
    const color = (v) => css.getPropertyValue(v).trim();
    const font = `12px ${color("--mono")}`;
    const axis = { stroke: color("--muted"), font, grid: { stroke: "rgba(164,140,242,0.14)", width: 1 },
      ticks: { stroke: "rgba(164,140,242,0.25)", width: 1 } };
    const num = (_, v) => (v == null ? "—" : commas(v));
    const line = (label, c) => ({ label, stroke: color(c), width: 2, value: num, points: { show: points.length < 40 } });
    // A line the market does not have is left out, legend and all.
    const lines = [["Buy", 1, "--yellow"], ["Sell", 2, "--green"]].filter(([, i]) => points.some((p) => p[i] != null));
    // The x range comes from the data: uPlot stretches a lone reading over years.
    const first = points[0][0], last = points[points.length - 1][0];
    const span = first === last ? [first - 3600, last + 3600] : [first, last];
    const u = new window.uPlot({
      width: el.clientWidth || 600, height: 220,
      cursor: { drag: { x: false, y: false }, points: { size: 7 } },
      scales: { x: { time: true, range: () => span } },
      axes: [axis, { ...axis, size: 70, values: (_, vals) => vals.map((v) => num(null, v)) }],
      series: [{}, ...lines.map(([label, , c]) => line(label, c))],
    }, [0, ...lines.map(([, i]) => i)].map((i) => points.map((p) => p[i])), el);
    if (window.ResizeObserver) new ResizeObserver(() => u.setSize({ width: el.clientWidth, height: 220 })).observe(el);
  }

  // history draws a history panel's chart: {labels, colors, points} where each
  // point is [unix, v1, v2, …] and a value may be null.
  function history(el, data) {
    const points = Array.isArray(data && data.points) ? data.points : [];
    if (!points.length) { el.textContent = "No history yet."; return; }
    const css = getComputedStyle(document.documentElement);
    const color = (v) => css.getPropertyValue(v).trim();
    const font = `12px ${color("--mono")}`;
    const axis = { stroke: color("--muted"), font, grid: { stroke: "rgba(164,140,242,0.14)", width: 1 },
      ticks: { stroke: "rgba(164,140,242,0.25)", width: 1 } };
    const num = (_, v) => (v == null ? "—" : commas(v));
    const labels = Array.isArray(data.labels) ? data.labels : [];
    const colors = Array.isArray(data.colors) ? data.colors : [];
    const series = points.reduce((n, p) => Math.max(n, p.length - 1), Math.max(labels.length, colors.length));
    const lines = [];
    for (let j = 0; j < series; j++) {
      const i = j + 1;
      // A line with no readings is left out, legend and all.
      if (!points.some((p) => p[i] != null)) continue;
      lines.push({ index: i, style: { label: labels[j] || "", stroke: color(colors[j] || ""), width: 2, value: num, points: { show: points.length < 40 } } });
    }
    // The x range comes from the data: uPlot stretches a lone reading over years.
    const first = points[0][0], last = points[points.length - 1][0];
    const span = first === last ? [first - 3600, last + 3600] : [first, last];
    const u = new window.uPlot({
      width: el.clientWidth || 600, height: 220,
      cursor: { drag: { x: false, y: false }, points: { size: 7 } },
      scales: { x: { time: true, range: () => span } },
      axes: [axis, { ...axis, size: 70, values: (_, vals) => vals.map((v) => num(null, v)) }],
      series: [{}, ...lines.map((l) => l.style)],
    }, [points.map((p) => p[0]), ...lines.map((l) => points.map((p) => (p[l.index] == null ? null : p[l.index])))], el);
    if (window.ResizeObserver) new ResizeObserver(() => u.setSize({ width: el.clientWidth, height: 220 })).observe(el);
  }

  function onCredits(d) {
    const el = document.querySelector("[data-credits]");
    if (el && typeof d.credits === "number") {
      const from = Number(el.dataset.credits);
      if (from !== d.credits) {
        el.dataset.credits = String(d.credits);
        if (Number.isFinite(from)) {
          roll(el, from, d.credits);
          pulse(el, [d.credits > from ? "flash-up" : "flash-down", "glitch"]);
        } else roll(el, null, d.credits);
      }
    }
    const rate = document.getElementById("credits-per-hour");
    if (rate) {
      const p = d.perHour;
      rate.textContent = typeof p !== "number" ? "—" : `${p < 0 ? "−" : "+"}${num(p)} / hr`;
    }
    if (mainChart && typeof d.t === "number" && typeof d.credits === "number") mainChart.append(d.t, d.credits);
  }

  function changed() { document.dispatchEvent(new CustomEvent("stcc:changed")); }

  // A swap for an id not in the DOM (a new ship or contract) is appended to the
  // matching data-swap-list container, replacing its empty state.
  function addToList(d) {
    const id = typeof d.id === "string" ? d.id : "";
    const kind = id.startsWith("ship-") ? "ship" : id.startsWith("contract-") ? "contract" : id.startsWith("mg-") ? "market" : "";
    const list = kind && document.querySelector(`[data-swap-list="${kind}"]`);
    if (!list || typeof d.html !== "string") return;
    list.querySelectorAll(":scope > .empty").forEach((e) => e.remove());
    list.insertAdjacentHTML("beforeend", d.html);
    const fresh = document.getElementById(id);
    if (fresh && window.htmx) window.htmx.process(fresh);
    tick();
    changed();
  }

  // On a ship's own page (it has the Helm "helm-SYMBOL"), a card swap whose
  // nav status or waypoint changed (an arrival, say) refreshes that ship's
  // panels once: GET /ships/SYMBOL/panels answers with hx-swap-oob panels.
  function refreshPanels(old, fresh) {
    if (!fresh.id.startsWith("ship-") || !window.htmx) return;
    const sym = fresh.id.slice(5);
    if (!document.getElementById("helm-" + sym)) return;
    if (old.navStatus === fresh.dataset.navStatus && old.waypoint === fresh.dataset.waypoint) return;
    window.htmx.ajax("GET", "/ships/" + encodeURIComponent(sym) + "/panels", { target: "#action-result", swap: "none" });
  }

  function onSwap(d) {
    const el = d.id && document.getElementById(d.id);
    if (!el) {
      addToList(d);
      return;
    }
    const old = { navStatus: el.dataset.navStatus, waypoint: el.dataset.waypoint };
    el.outerHTML = d.html;
    const fresh = document.getElementById(d.id);
    if (fresh && window.htmx) window.htmx.process(fresh);
    if (fresh) refreshPanels(old, fresh);
    tick();
    changed();
  }

  // Empty states for a list emptied by a removal, by data-swap-list kind.
  const EMPTY = { ship: "No vessels answer.", contract: "No pacts are sealed." };

  function onRemove(d) {
    document.dispatchEvent(new CustomEvent("stcc:remove", { detail: d }));
    const id = typeof d.id === "string" ? d.id : "";
    const el = id && document.getElementById(id);
    if (id.startsWith("ship-")) {
      const hold = document.getElementById("cargo-" + id.slice(5));
      if (hold) hold.remove();
    }
    if (!el) return;
    const list = el.parentElement && el.parentElement.closest("[data-swap-list]");
    el.remove();
    if (list && !list.querySelector(":scope > [id]")) {
      const text = EMPTY[list.dataset.swapList] || "";
      if (list.tagName === "TBODY") {
        const tr = document.createElement("tr");
        tr.className = "empty";
        const td = document.createElement("td");
        td.colSpan = 9;
        td.textContent = text;
        tr.append(td);
        list.append(tr);
      } else {
        const p = document.createElement("p");
        p.className = "empty";
        p.textContent = text;
        list.append(p);
      }
    }
    changed();
  }

  function onLog(d) {
    const list = document.getElementById("chronicle-live");
    if (!list || list.hasAttribute("data-filtered")) return;
    list.querySelectorAll(":scope > .empty").forEach((e) => e.remove());
    list.insertAdjacentHTML("afterbegin", d.html);
    localTimes(list);
    tick();
  }

  // Reload at most once a minute across page loads, so a stream that keeps
  // opening and dropping cannot cause a reload loop.
  const RELOAD_KEY = "stcc-reloaded-at";
  function reloadOnce() {
    let last = 0;
    try { last = Number(sessionStorage.getItem(RELOAD_KEY)) || 0; } catch { /* storage off */ }
    if (Date.now() - last < 60000) return;
    try { sessionStorage.setItem(RELOAD_KEY, String(Date.now())); } catch { /* storage off */ }
    window.location.reload();
  }

  // retry: delay in ms before reconnecting if the browser gives up (CLOSED,
  // e.g. a 502 during a restart). Doubles per failed retry, up to 2 minutes.
  function listen(retry = 10000, broken = false) {
    if (!document.body.dataset.nav || !window.EventSource) return;
    const es = new EventSource("/events");
    let opened = false;
    const on = (name, fn) => es.addEventListener(name, (ev) => {
      let d;
      try { d = JSON.parse(ev.data); } catch { return; }
      if (d && typeof d === "object") fn(d);
    });
    on("swap", onSwap);
    on("credits", onCredits);
    on("log", onLog);
    on("remove", onRemove);
    on("ship-nav", (d) => document.dispatchEvent(new CustomEvent("stcc:ship-nav", { detail: d })));
    on("waypoint-nav", (d) => document.dispatchEvent(new CustomEvent("stcc:waypoint-nav", { detail: d })));
    // A server reset remade the universe: every page is stale.
    es.addEventListener("reset", () => window.location.reload());
    es.addEventListener("error", () => {
      broken = true;
      if (es.readyState === EventSource.CLOSED) {
        const wait = opened ? 10000 : retry;
        setTimeout(() => listen(Math.min(wait * 2, 120000), true), wait);
      }
    });
    es.addEventListener("open", () => {
      opened = true;
      if (broken) reloadOnce();
    });
  }

  function init() {
    const plot = document.getElementById("credit-chart");
    const series = document.getElementById("credit-series");
    if (plot && window.uPlot) {
      let points = [];
      try { points = series ? JSON.parse(series.textContent) : []; } catch { points = []; }
      mainChart = chart(plot, Array.isArray(points) ? points : []);
    }
    const priceEl = document.getElementById("price-chart");
    const priceData = document.getElementById("price-series");
    if (priceEl && priceData && window.uPlot) prices(priceEl, JSON.parse(priceData.textContent));
    document.querySelectorAll("[data-history]").forEach((el) => {
      if (!window.uPlot) return;
      const src = document.getElementById(el.dataset.history);
      let data = {};
      try { data = JSON.parse(src ? src.textContent : "{}"); } catch { data = {}; }
      history(el, data);
    });
    localTimes(document);
    document.body.addEventListener("htmx:afterSwap", (ev) => {
      localTimes(ev.detail && ev.detail.target instanceof Element ? ev.detail.target : document);
    });
    tick();
    setInterval(tick, 1000);
    listen();
  }

  window.stcc = { chart, duration };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
