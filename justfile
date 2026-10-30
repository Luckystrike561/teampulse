generate:
    go tool templ generate
    go tool sqlc generate
    go generate ./...

test:
    go test -race ./...

lint:
    golangci-lint run ./...

run *args:
    TEAMPULSE_GITHUB_TOKEN="${TEAMPULSE_GITHUB_TOKEN:-$(gh auth token)}" go run ./cmd/teampulse {{args}}
