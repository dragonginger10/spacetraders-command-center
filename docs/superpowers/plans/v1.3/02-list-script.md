# 02 Shared search, filter and sort script

Read `00-rules.md` first.

Goal: one script that later tasks use on cards and tables. It must keep working while live updates replace items.

1. Create `internal/web/static/lists.js` with exactly this:

```js
// Search, filter and sort for lists. No build step.
//
//   <section data-list="name">                 name keys the saved choices
//     <input type="search" data-list-search>
//     <select data-list-filter="role">         "" means all
//     <button type="button" data-list-chip="state" value="open" aria-pressed="true">
//     <select data-list-sort>                  option values "name", "-fuel"
//     <button type="button" data-list-sortkey="price">   column header
//     <div data-list-items data-list-default="name" data-list-require="state:open" data-list-limit="3">
//       <article data-item data-search="..." data-role="..." data-fuel="42">
//     </div>
//     <span data-list-shown></span> <span data-list-total></span> <p data-list-none hidden>
//   </section>
//
// Filter fields may hold several words ("ready open"). A leading "-" sorts
// high to low. Empty sort values go last.
"use strict";

(() => {
  const KEY = "stcc-list:";
  const words = (s) => (s || "").split(" ");

  function load(name) {
    try { return JSON.parse(localStorage.getItem(KEY + name)) || {}; } catch { return {}; }
  }
  function save(root) {
    const s = { filters: {}, chips: {}, sort: root.dataset.sort || "" };
    root.querySelectorAll("[data-list-filter]").forEach((el) => { s.filters[el.dataset.listFilter] = el.value; });
    root.querySelectorAll('[data-list-chip][aria-pressed="true"]').forEach((el) => { s.chips[el.dataset.listChip] = el.value; });
    try { localStorage.setItem(KEY + root.dataset.list, JSON.stringify(s)); } catch { /* storage off */ }
  }

  function compare(a, b, key) {
    const desc = key.startsWith("-");
    const k = desc ? key.slice(1) : key;
    const x = a.dataset[k] || "", y = b.dataset[k] || "";
    if (x === "" || y === "") return x === y ? 0 : x === "" ? 1 : -1;
    // localeCompare misorders negative numbers, so numbers are compared as numbers.
    const n = Number(x) - Number(y);
    const r = Number.isFinite(n) ? n : x.localeCompare(y, undefined, { numeric: true });
    return desc ? -r : r;
  }

  function apply(root) {
    const box = root.querySelector("[data-list-items]");
    if (!box) return;
    const items = [...box.querySelectorAll(":scope > [data-item]")];
    const search = root.querySelector("[data-list-search]");
    const text = search ? search.value.trim().toLowerCase() : "";
    const want = [];
    root.querySelectorAll("[data-list-filter]").forEach((el) => { if (el.value) want.push([el.dataset.listFilter, el.value]); });
    root.querySelectorAll('[data-list-chip][aria-pressed="true"]').forEach((el) => { if (el.value) want.push([el.dataset.listChip, el.value]); });
    if (box.dataset.listRequire) want.push(box.dataset.listRequire.split(":"));

    const key = root.dataset.sort || box.dataset.listDefault || "";
    const sorted = key ? [...items].sort((a, b) => compare(a, b, key)) : items;
    // Move nodes only when the order changed, so focus is not lost.
    if (sorted.some((el, i) => el !== items[i])) sorted.forEach((el) => box.appendChild(el));

    const limit = Number(box.dataset.listLimit) || Infinity;
    let total = 0, shown = 0;
    sorted.forEach((el) => {
      const ok = (!text || (el.dataset.search || "").toLowerCase().includes(text))
        && want.every(([f, v]) => words(el.dataset[f]).includes(v));
      if (ok) total++;
      const show = ok && shown < limit;
      if (show) shown++;
      el.hidden = !show;
    });
    root.querySelectorAll("[data-list-shown]").forEach((el) => { el.textContent = shown; });
    root.querySelectorAll("[data-list-total]").forEach((el) => { el.textContent = total; });
    root.querySelectorAll("[data-list-none]").forEach((el) => { el.hidden = items.length === 0 || total > 0; });
  }

  const all = () => document.querySelectorAll("[data-list]").forEach(apply);

  function init() {
    document.querySelectorAll("[data-list]").forEach((root) => {
      const s = load(root.dataset.list);
      root.dataset.sort = s.sort || "";
      root.querySelectorAll("[data-list-filter]").forEach((el) => {
        const v = s.filters && s.filters[el.dataset.listFilter];
        if (v !== undefined && [...el.options].some((o) => o.value === v)) el.value = v;
      });
      root.querySelectorAll("[data-list-chip]").forEach((el) => {
        const v = s.chips && s.chips[el.dataset.listChip];
        if (v !== undefined) el.setAttribute("aria-pressed", String(el.value === v));
      });
      const select = root.querySelector("[data-list-sort]");
      if (select && root.dataset.sort) select.value = root.dataset.sort;

      root.addEventListener("input", (ev) => {
        const el = ev.target;
        if (el.matches("[data-list-sort]")) root.dataset.sort = el.value;
        if (el.matches("[data-list-sort], [data-list-filter], [data-list-search]")) { save(root); apply(root); }
      });
      root.addEventListener("click", (ev) => {
        const chip = ev.target.closest("[data-list-chip]");
        if (chip) {
          root.querySelectorAll(`[data-list-chip="${chip.dataset.listChip}"]`)
            .forEach((el) => el.setAttribute("aria-pressed", String(el === chip)));
        }
        const head = ev.target.closest("[data-list-sortkey]");
        if (head) {
          const k = head.dataset.listSortkey;
          const box = root.querySelector("[data-list-items]");
          const current = root.dataset.sort || (box && box.dataset.listDefault);
          root.dataset.sort = current === k ? "-" + k : k;
        }
        if (chip || head) { save(root); apply(root); }
      });
    });
    all();
    // app.js sends this after a live update adds, swaps or removes an item.
    document.addEventListener("stcc:changed", all);
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
```

2. In `templates/layout.html` add `<script src="/static/lists.js" defer></script>` after the `app.js` line.
3. In `static/app.js`: add `function changed() { document.dispatchEvent(new CustomEvent("stcc:changed")); }` and call it at the end of `addToList`, `onSwap` (the path that replaces an element) and `onRemove`.
4. In `theme.css` add:

```css
/* Lists: the toolbar above a searchable list. */
[data-item][hidden] { display: none !important; }
.tools { display: flex; flex-wrap: wrap; gap: .6rem; align-items: center; }
.tools input[type="search"] { flex: 1 1 14rem; }
.chip { margin: 0; padding: .25rem .75rem; background: transparent; color: var(--muted); border: 1px solid var(--bg-hl); border-radius: 14px; font: inherit; }
.chip[aria-pressed="true"] { color: var(--green); border-color: var(--green); }
.sortkey { margin: 0; padding: 0; background: none; border: 0; color: inherit; font: inherit; cursor: pointer; }
```
Check how `button:hover` is styled and override it for `.chip` and `.sortkey` if it breaks them.

Check: `nix develop -c go test ./internal/web/`; a new test that `GET /static/lists.js` returns 200 (see `TestStaticServed`).
