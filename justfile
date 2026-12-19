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
