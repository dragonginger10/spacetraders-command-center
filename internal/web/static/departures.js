// Live departures: one stream per open page, newest ship first.
(() => {
  const root = document.getElementById("departures");
  const rows = document.getElementById("departures-rows");
  const state = document.getElementById("departures-state");
  if (!root || !rows) return;
  const max = 200;
  const time = (v) => (v && !v.startsWith("0001") ? new Date(v).toLocaleTimeString() : "—");
  const src = new EventSource("/departures/stream?system=" + encodeURIComponent(root.dataset.system));
  src.addEventListener("ready", () => { state.textContent = "Watching " + root.dataset.system + "."; });
  const lost = () => { state.textContent = "Connection lost. Trying again shortly…"; };
  src.addEventListener("lost", lost);
  src.onerror = lost;
  src.addEventListener("departure", (e) => {
    const d = JSON.parse(e.data);
    const tr = document.createElement("tr");
    for (const v of [d.ship, d.origin, d.destination, time(d.departed), time(d.arrival)]) {
      tr.insertCell().textContent = v;
    }
    rows.querySelector(".empty")?.remove();
    rows.prepend(tr);
    while (rows.rows.length > max) rows.deleteRow(-1);
  });
  window.addEventListener("pagehide", () => src.close());
})();
