// The galaxy map: every stored system and the jump links seen, on a canvas
// (there are thousands of systems, too many for SVG). No build step.
"use strict";

(() => {
  const STARS = {
    RED_STAR: "#ff7a6b", ORANGE_STAR: "#ff966c", BLUE_STAR: "#7ab8ff", YOUNG_STAR: "#ffe9a8",
    WHITE_DWARF: "#eef1ff", BLACK_HOLE: "#a48cf2", HYPERGIANT: "#f265b5", NEBULA: "#04d1f9",
    NEUTRON_STAR: "#37f499", UNSTABLE: "#f1fc79",
  };

  function init() {
    const canvas = document.getElementById("galaxy");
    if (!canvas) return;
    const data = JSON.parse(document.getElementById("galaxy-data").textContent);
    const panel = document.getElementById("galaxy-panel");
    const ctx = canvas.getContext("2d");
    const bySymbol = new Map(data.systems.map((s) => [s.s, s]));
    // scale is screen pixels per galaxy unit; (cx, cy) is at the middle.
    let cx = 0, cy = 0, scale = 1, minScale = 1e-3;
    let selected = "", drag = null, fitted = true, wanted = "";

    const size = () => ({ w: canvas.clientWidth, h: canvas.clientHeight });
    const toScreen = (s, { w, h }) => [(s.x - cx) * scale + w / 2, (s.y - cy) * scale + h / 2];

    function ring(s, box, radius, color) {
      const [x, y] = toScreen(s, box);
      ctx.strokeStyle = color;
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.arc(x, y, radius, 0, 2 * Math.PI);
      ctx.stroke();
    }

    function draw() {
      const box = size(), ratio = window.devicePixelRatio || 1;
      canvas.width = box.w * ratio;
      canvas.height = box.h * ratio;
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      ctx.strokeStyle = "#f265b5";
      ctx.lineWidth = 1;
      ctx.beginPath();
      for (const [a, b] of data.links) {
        const from = bySymbol.get(a), to = bySymbol.get(b);
        if (!from || !to) continue; // not loaded yet
        ctx.moveTo(...toScreen(from, box));
        ctx.lineTo(...toScreen(to, box));
      }
      ctx.stroke();
      const radius = Math.min(5, Math.max(1, scale * 12));
      const labels = scale / minScale > 12;
      ctx.font = "11px sans-serif";
      for (const s of data.systems) {
        const [x, y] = toScreen(s, box);
        if (x < -60 || y < -10 || x > box.w + 10 || y > box.h + 10) continue;
        ctx.fillStyle = STARS[s.t] || "#aab6ee";
        ctx.fillRect(x - radius / 2, y - radius / 2, radius, radius);
        if (labels) ctx.fillText(s.s, x + radius, y + 4);
      }
      const home = bySymbol.get(data.home);
      if (home) ring(home, box, radius + 5, "#37f499");
      if (bySymbol.has(selected)) ring(bySymbol.get(selected), box, radius + 8, "#ffffff");
    }

    function fit() {
      let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
      for (const s of data.systems) {
        minX = Math.min(minX, s.x); maxX = Math.max(maxX, s.x);
        minY = Math.min(minY, s.y); maxY = Math.max(maxY, s.y);
      }
      const { w, h } = size();
      cx = (minX + maxX) / 2;
      cy = (minY + maxY) / 2;
      scale = 0.9 * Math.min(w / Math.max(1, maxX - minX), h / Math.max(1, maxY - minY));
      minScale = scale;
      fitted = true;
      draw();
    }

    // zoom keeps the galaxy point under (px, py) where it is.
    function zoom(factor, px, py) {
      const { w, h } = size();
      const next = Math.min(Math.max(scale * factor, minScale / 4), 20);
      cx += (px - w / 2) * (1 / scale - 1 / next);
      cy += (py - h / 2) * (1 / scale - 1 / next);
      scale = next;
      fitted = false;
      draw();
    }

    function centre(s) {
      cx = s.x;
      cy = s.y;
      scale = Math.max(scale, minScale * 16);
      fitted = false;
      draw();
    }

    function close() {
      selected = wanted = "";
      panel.hidden = true;
      draw();
    }

    async function open(symbol) {
      selected = wanted = symbol;
      draw();
      let html;
      try {
        const res = await fetch("/galaxy/system/" + encodeURIComponent(symbol));
        html = res.ok ? await res.text() : "";
      } catch { html = ""; }
      if (wanted !== symbol) return; // another system was picked meanwhile
      // The panel is our own server's escaped template.
      panel.innerHTML = html || '<p class="note">Could not open that system.</p>';
      panel.hidden = false;
    }

    function at(px, py) {
      const box = size();
      let best = null, dist = 10;
      for (const s of data.systems) {
        const [x, y] = toScreen(s, box);
        const d = Math.hypot(x - px, y - py);
        if (d < dist) { best = s; dist = d; }
      }
      return best;
    }

    const point = (e) => {
      const r = canvas.getBoundingClientRect();
      return [e.clientX - r.left, e.clientY - r.top];
    };

    canvas.addEventListener("wheel", (e) => {
      e.preventDefault();
      if (e.deltaY) zoom(Math.pow(1.2, -Math.sign(e.deltaY)), ...point(e));
    }, { passive: false });

    canvas.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      canvas.setPointerCapture(e.pointerId);
      drag = { id: e.pointerId, x: e.clientX, y: e.clientY, cx, cy, moved: false };
    });
    canvas.addEventListener("pointermove", (e) => {
      if (!drag || drag.id !== e.pointerId) return;
      const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
      if (!drag.moved && Math.hypot(dx, dy) < 3) return;
      drag.moved = true;
      fitted = false;
      canvas.classList.add("dragging");
      cx = drag.cx - dx / scale;
      cy = drag.cy - dy / scale;
      draw();
    });
    canvas.addEventListener("pointerup", (e) => {
      if (!drag || drag.id !== e.pointerId) return;
      const moved = drag.moved;
      drag = null;
      canvas.classList.remove("dragging");
      if (moved) return;
      const s = at(...point(e));
      if (s) open(s.s); else close();
    });
    canvas.addEventListener("pointercancel", () => {
      drag = null;
      canvas.classList.remove("dragging");
    });

    panel.addEventListener("click", (e) => {
      if (e.target.closest(".orrery-panel__close")) { close(); return; }
      const link = e.target.closest("[data-system]");
      const s = link && bySymbol.get(link.dataset.system);
      if (s) { centre(s); open(s.s); }
    });
    document.addEventListener("keydown", (e) => { if (e.key === "Escape") close(); });

    const actions = {
      in: () => zoom(1.5, size().w / 2, size().h / 2),
      out: () => zoom(1 / 1.5, size().w / 2, size().h / 2),
      fit,
      home: () => { const s = bySymbol.get(data.home); if (s) { centre(s); open(s.s); } },
    };
    document.querySelectorAll("[data-galaxy]").forEach((b) => b.addEventListener("click", actions[b.dataset.galaxy]));

    window.addEventListener("resize", () => (fitted ? fit() : draw()));
    fit();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
