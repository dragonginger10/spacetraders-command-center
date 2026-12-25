# 01 New endpoints in the client

Read `00-rules.md` first.

Goal: the generated client knows three endpoints our copy of the spec lacks. Do **not** replace the whole spec file, which would rename generated types.

The source is https://api.spacetraders.io/v2/documentation/json (public, no token needed).

1. In `api/spec/reference/SpaceTraders.json`, add these paths with inline response schemas. All use the `AgentToken` security scheme, written the way the other paths write it.

| Path | operationId | Query | Response |
| --- | --- | --- | --- |
| `GET /my/account` | `get-my-account` | none | `{data:{account:{id, email, createdAt}}}` |
| `GET /my/agent/events` | `get-my-agent-events` | none | `{data:[{id, type, message, createdAt, data}]}` |
| `GET /my/factions` | `get-my-factions` | `page`, `limit` | `{data:[{symbol, reputation}], meta}` |

   All are strings except `reputation` (integer) and `data` (object). Reuse the existing `Meta` model.
   **Leave the account's `token` field out of the schema on purpose.** It must never reach our code.
2. Note the hand-added paths in `api/spec/README.md`.
3. Run `nix develop -c just generate`.
4. In the fake (`internal/fakest/`), serve the three paths next to the other `/my/...` routes: an account, three events, two factions with reputation.

Check: a test in `internal/fakest/` calls all three through the generated client. `git diff --stat` shows no renamed types breaking other packages.
