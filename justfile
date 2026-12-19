# Regenerate sqlc and oapi-codegen output (recipes filled in by later tasks).
generate:
    cd internal/store && sqlc generate
    go generate ./internal/stapi/...

test:
    go test ./...

lint:
    golangci-lint run ./...

run:
    go run ./cmd/stcc --auth-disabled --data-dir ./data

# Dev-only fake SpaceTraders API (prints the account token on startup).
fake:
    go run ./cmd/stcc-fake

# Run the fake API and stcc against it together.
dev:
    #!/usr/bin/env bash
    set -euo pipefail
    go run ./cmd/stcc-fake &
    fake=$!
    trap 'kill $fake 2>/dev/null || true' EXIT
    sleep 2
    go run ./cmd/stcc --api-base http://127.0.0.1:8090 --auth-disabled --data-dir ./data-dev
