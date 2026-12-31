generate:
    go tool templ generate
    go tool sqlc generate
    go generate ./...

test:
    go test -race ./...

e2e:
    go test -race -count=1 -run '^TestEndToEnd' ./cmd/teampulse

lint:
    golangci-lint run ./...

run *args:
    TEAMPULSE_GITHUB_TOKEN="${TEAMPULSE_GITHUB_TOKEN:-$(gh auth token)}" go run ./cmd/teampulse {{args}}
