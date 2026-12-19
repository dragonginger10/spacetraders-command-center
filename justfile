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
    mkdir -p bin
    go build -o bin/stcc-fake ./cmd/stcc-fake
    go build -o bin/stcc ./cmd/stcc
    ./bin/stcc-fake &
    fake=$!
    trap 'kill $fake 2>/dev/null || true' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    for _ in $(seq 1 100); do
        curl -s -o /dev/null http://127.0.0.1:8090/ && break
        kill -0 $fake 2>/dev/null || { echo "fake API exited early" >&2; exit 1; }
        sleep 0.1
    done
    ./bin/stcc --api-base http://127.0.0.1:8090 --auth-disabled --data-dir ./data-dev
