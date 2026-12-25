# Rules for every v1.4 task

Read this first. Then do **only** the task you were given, and stop.

## Project
- Go server, `html/template`, htmx, live updates over SSE, SQLite with sqlc and goose. Plain JavaScript, no build step.
- API client: `internal/stapi/` (generated from `api/spec/reference/SpaceTraders.json`). Actions: `internal/actions/`. Game cache: `internal/world/`. Database: `internal/store/`. Pages: `internal/web/`. Fake game server: `internal/fakest/`.
- New page templates must be listed in `New()` in `internal/web/server.go`.
- All game calls go through the existing client and dispatcher. Never make your own HTTP client for the game.

## Branch and commits
- The branch for your task is in `README.md`. If it does not exist: `git switch -c <branch>` from an up to date `main`.
- One commit per task, message = the task title. Do not push or open a PR, except after the last task of a branch.
- Do not touch `internal/version/VERSION`.
- If `git status` shows changes you did not make, stop and report.

## Commands (NixOS, nothing installed globally)
- One package: `nix develop -c go test ./internal/web/`
- Everything: `nix develop -c go test ./...` and `nix develop -c golangci-lint run ./...`
- Regenerate code: `nix develop -c just generate`. Never edit `stapi.gen.go` or `internal/store/db/` by hand.
- Try it: `nix develop -c just dev` (fake on 8090, app on http://127.0.0.1:8080). Stop it when done.

## Do not
- Add any Go module or JavaScript library.
- Call the real game API with a token. Tests and `just dev` use the fake.
- Print, log or commit any token. Do not read `./data/`.
- Refactor anything the task does not name.
- Edit a test just to make it pass, or comment out a function.

## Done means
1. The task's "Check" section passes.
2. All tests and lint pass.
3. Committed. Reply with what changed and anything you could not do.

If the same error survives three tries, stop and report it. If a named thing is missing, search for it; if it is truly gone, stop and report.
