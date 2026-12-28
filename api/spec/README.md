# Vendored SpaceTraders API spec

Source: https://github.com/SpaceTradersAPI/api-docs
Commit: 45fbb04130aca3fa0bd9a634ab77b35fa6c468ab

Only `reference/` and `models/` are copied. `internal/stapi` is generated from `reference/SpaceTraders.json`.

Hand-added paths (not in the source spec above):

- `GET /my/account` — response schema leaves out the account's `token` field on purpose.
- `GET /my/agent/events`
- `GET /my/factions`
