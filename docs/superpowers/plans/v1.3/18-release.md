# 18 Release 1.3.0

Read `00-rules.md` first. All earlier tasks are done.

1. `internal/version/VERSION` → `1.3.0`. (This is the one task allowed to change it.)
2. `CHANGELOG.md`: add a `v1.3.0` section in the style of the others: full width pages, searchable Sanctum fleet, Pacts table, Bazaar table with good and route pages, Shipyards table with ship pages, price history kept until reset. Its "after" line: travel between systems and the galaxy map.
3. `README.md`: update the page descriptions to match what is built.
4. Run `nix develop -c go test ./...`, the linter, and `nix flake check -L`.
5. In `just dev`, open every page at 950px and 1900px. List anything that scrolls sideways or looks broken.

Do not tag, push or merge.
