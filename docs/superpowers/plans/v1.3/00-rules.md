# Rules for every v1.3 task

Read this first. Then do **only** the task you were given, and stop.

## Project
- Go server, `html/template`, htmx, live updates over SSE, SQLite with sqlc and goose. Plain JavaScript (ES2020), no build step.
- Web code: `internal/web/` (handlers `*.go`, `templates/`, `static/`). Game cache: `internal/world/`. Database: `internal/store/` (`queries.sql`, `migrations/`; `db/` is generated).
- Every page's template name is listed in `New()` in `internal/web/server.go`. Add new pages there.
- Page data types live next to their handler. `templates/partials.html` holds fragments that are also sent live (`internal/web/sse.go`).

## Branch and commits
- Work on the branch `feat/v1.3`. If it does not exist: `git switch -c feat/v1.3` from an up to date `main` that contains these docs.
- One commit per task, message = the task title. Do not push. Do not open a PR. Do not touch `internal/version/VERSION` (task 18 does).
- If `git status` shows changes you did not make, stop and report.

## Commands (NixOS, nothing installed globally)
- Tests for one package: `nix develop -c go test ./internal/web/`
- All tests: `nix develop -c go test ./...`
- Lint: `nix develop -c golangci-lint run ./...`
- Regenerate database code after editing `queries.sql` or a migration: `nix develop -c sh -c 'cd internal/store && sqlc generate'`. Never edit `internal/store/db/` by hand.
- See it running: `nix develop -c just dev` (fake game server on 8090, app on http://127.0.0.1:8080, the fake prints the token to paste on the setup page). Stop it when done.

## Do not
- Add any Go module or JavaScript library.
- Call the real SpaceTraders API. Tests and `just dev` use the fake in `internal/fakest/`.
- Print, log or commit any token. Do not read `./data/`.
- Refactor anything the task does not name.
- Copy numbers or names from the mockups into code. They are made up. Mockups show layout only, and where a mockup and a task differ, the task wins.

## Style
- Follow the file you are editing. Comments say why, briefly.
- Numbers on pages go through `format.Commas` (template function `commas`).
- Missing values show as `—` (constant `dash`).

## Done means
1. The task's "Check" section passes.
2. `nix develop -c go test ./...` passes. If an old test asserts markup the task replaced, update that test to assert the same behaviour in the new markup. Do not delete behaviour tests.
3. Committed. Reply with: what changed, anything you could not do.

If the same error survives three tries, stop and report it instead of looping.
The code may have moved on since these prompts were written. If a named thing is missing, search for it; if it is truly gone, stop and report.
