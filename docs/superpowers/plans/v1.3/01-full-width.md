# 01 Full width

Read `00-rules.md` first.

Goal: pages use the whole widescreen. At half screen they look as they do today.

All changes are in `internal/web/static/theme.css`.

1. In the `main { ... }` rule remove `max-width: 92rem;` and `margin: 0 auto;`. Keep the rest.
2. In `.cards` change `repeat(auto-fit, minmax(18rem, 1fr))` to `repeat(auto-fill, minmax(18rem, 1fr))`, so a few cards do not stretch across the screen.
3. Keep forms readable: add after the `input, select` rule:
   `.grid input:not([type="checkbox"]), .grid select { max-width: 32rem; }`
4. Do not change `.panel.narrow`, the header, or The Orrery.

Check: run `just dev`, open every nav page at about 1900px and 950px wide. No page scrolls sideways. Settings fields are not stretched across the screen.
